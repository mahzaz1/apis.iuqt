# FCM Notification System Plan (WhatsApp-style aggregation)

**Status: implemented** in the Go API (see also `docs/FCM_FLUTTER_REQUIREMENTS.md`).

## Prior state (before this work)

- Each offline/tray `new_message` triggered `notify.Async` → one FCM send immediately.
- No durable queue, no debounce, no per-conversation aggregation.
- Android `new_message` is data-only; notification-path types use `Tag`/`ThreadID` collapse only.
- Ticks: FCM never marks delivered (must keep).
- Calls/friends/groups/session use immediate Async (must keep for calls).

## Goals

1. Aggregate chat pushes by `(recipient, conversation)` with debounce.
2. Durable pending jobs in MongoDB; multi-replica safe via lease.
3. Reconcile: skip/cancel if viewing, unread=0, or conversation cleared.
4. Collapse keys for FCM where supported; document Flutter local notif replacement.
5. Immediate path unchanged for time-sensitive events (calls, session, friends, group membership).
6. Preserve tick/receipt/WebSocket contracts.

## Architecture

```
message saved
  → WS fan-out (unchanged)
  → if push needed for recipient:
       EnqueuePendingChat(user, conversation, latestMsg, meta)
         upsert Mongo push_notify_pending
         next_run_at = now + debounce (extend on update)

worker (per API process)
  → claim due jobs (findOneAndUpdate lease)
  → refresh unread from Mongo (source of truth)
  → if unread==0 OR hub says viewing this chat → cancel
  → else SendToUsers aggregated payload + collapse_key
  → mark sent | schedule retry with backoff+jitter
  → permanent token errors cleaned by existing FirebasePush

non-chat events
  → notify.Async immediate (no aggregation)
```

## MongoDB collection: `push_notify_pending`

| Field | Purpose |
|-------|---------|
| user_id | recipient |
| conversation_id | chat key |
| kind | `chat_message` |
| latest_message_id | for client navigation |
| preview, sender_name, group_name, message_type | summary |
| status | `pending` / `leased` / `sent` / `cancelled` / `failed` |
| attempt | retry count |
| next_run_at | debounce / backoff |
| lease_owner, lease_until | multi-instance claim |
| created_at, updated_at | ops |
| last_error | debug (no message body secrets beyond short preview already used in push) |

Indexes:

- unique partial: `(user_id, conversation_id, kind)` where status in pending|leased  
  (or upsert by key always for active row)
- `next_run_at` + status for worker poll
- TTL optional on terminal rows (sent/cancelled/failed) after 7d

## Debounce / aggregation

- Env `PUSH_CHAT_DEBOUNCE` default `2s`.
- Each new message for same user+conversation updates latest_* and sets `next_run_at = max(now+debounce, existing)` or always `now+debounce` from last update (sliding window).
- Sliding window: every enqueue sets `next_run_at = now + debounce` so a burst waits until quiet.

## Platform payloads

| Platform | Chat aggregated send |
|----------|----------------------|
| Android | data-only high priority + `AndroidConfig.CollapseKey=chat:{conv}` + data includes unread, title, body |
| iOS | notification+data + `ThreadID=chat:{conv}` + apns-collapse-id header if supported |

## Reconnect / read / visibility

- **MarkRead** (HTTP/WS): cancel pending job for that user+conversation; emit `notification.clear`.
- **Worker pre-send**: if `Hub.ShouldPushMessage(user, conv)==false` (local **or Redis viewing**) → cancel + `notification.clear`.
- **Unread==0** at send time → cancel + `notification.clear` (covers other-device read).
- **client.visibility**: mirrors viewing into Redis (`iuqt:presence:viewing:*`) with presence TTL/heartbeat; cancels pending job; emits `notification.clear`.
- No automatic cancel of all jobs on WS connect (user may still need tray for other chats).

## Cross-replica viewing

- Redis `ViewingTracker` on the existing presence service (same TTL as connection presence).
- `ShouldPushMessage` checks local hub **and** Redis so every API instance suppresses tray push when any device is viewing that chat.
- Redis down ⇒ fall back to local-only (may over-notify; never invents viewing).

## Multi-device

- Unchanged: `SendToUsers` fans out to all valid android/ios tokens.
- Invalid tokens deleted by existing FCM sender.
- Read/open on device A:
  - cancels pending Mongo jobs
  - publishes WS `notification.clear` locally + via Redis pub/sub (`iuqt:realtime:fanout`) to other API instances
- The server **cannot** clear OS notifications; Flutter must cancel local notifications on `notification.clear` / read sync.

## Ticks

- No change: delivery/read only via existing ACK APIs.
- Aggregated FCM success ≠ delivered.

## Config

- `PUSH_CHAT_DEBOUNCE` (default 2s)
- `PUSH_NOTIFY_WORKER_INTERVAL` (default 500ms)
- `PUSH_NOTIFY_MAX_ATTEMPTS` (default 8)
- `OPS_HEALTH_TOKEN` — enables `GET /api/v1/ops/push-notify-health` (header `X-Ops-Token`)
- Existing FCM_* / APP_ENV required rules stay.

## Observability

- Structured `push_queue_*` logs (no message body / credentials).
- In-process counters: created, aggregated, sent, skipped, retries, permanent fails, claim/store errors, latency.
- Ops health JSON: backlog, status counts, latency averages (no previews).

## Failure / recovery

- Mongo enqueue/claim failures increment metrics; jobs not invented; pending jobs survive API restart.
- Expired leases reclaimed after worker crash.
- FCM total failure → retry with backoff until max attempts → `failed`.
- Redis disconnect ⇒ local viewing + local WS only; durable queue unaffected.

## Tests

- Aggregate 100 msgs / 20 convs → 20 jobs
- Sliding debounce updates latest message
- Cancel on read / viewing / unread 0
- Lease exclusivity + crash reclaim
- Retry backoff + Mongo failure recovery
- Redis cross-replica viewing
- Fanout pub/sub
- Calls still immediate (not enqueued)
- Tick path untouched

## Cross-replica WebSocket delivery

- `Hub.SendToUser` / `SendMessageNewToUser` publish via `realtime.Fanout` (Redis Pub/Sub).
- Origin instance delivers locally once; remote instances skip `origin_instance`.
- `message.new` carries `message_id` for per-connection dedupe on every replica.
- FCM gating uses `ShouldPushMessage` (local + Redis viewing), **not** local `deliveredCount == 0`.
- Online on another instance + viewing → WS only, no FCM.
- Offline or not viewing → existing durable aggregation still applies.
- Redis down → local WS only; may over-notify via FCM until Redis recovers.

## Out of scope / honesty

- Real-device FCM QA
- Perfect iOS collapse (APNs limits; Flutter docs)
- Cross-region multi-primary without Mongo
- Durable ordered event log (Redis Pub/Sub can miss while an instance is disconnected; history sync recovers)
- NATS JetStream (configured in env docs, not wired in `cmd/api` yet)
