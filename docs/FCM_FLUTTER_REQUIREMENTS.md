# Flutter FCM integration requirements (API is ready)

This document is the handoff contract for the Flutter developer.  
The Go API implements FCM send, **durable chat notification aggregation**, device registration, and delivery/read ACK APIs.  
**FCM accept/send never sets double grey ticks.** Only authenticated delivery ACK does.

---

## What the Go API guarantees vs what Flutter must implement

| Concern | Backend (guaranteed) | Flutter (required) |
|---------|----------------------|--------------------|
| Aggregate many offline messages per chat | Yes — one pending job per `(user, conversation)`, debounce (~2s) | Show/replace **one local notification per conversation** |
| Unread count in push | Mongo unread at send time (`unread_count`) | Do not invent counts; use payload or refresh inbox APIs |
| Collapse / replace | Android `CollapseKey` + data; iOS `apns-collapse-id` + `thread-id` | Android: local notif `tag=chat:{conversation_id}`; iOS: same thread / replace |
| Clear when chat opened/read | Cancels **pending** jobs; Redis viewing; WS `notification.clear` to all devices | Dismiss local notification for that conversation only |
| Multi-device tokens | Fans out to all `android`/`ios` tokens; drops invalid | Register/refresh/logout tokens per device |
| Multi-device tray sync | `notification.clear` via local WS + Redis pub/sub | Cancel local notif by `conversation_id`; also clear on resume if unread=0 |
| Delivery ticks | Only `/delivered` or WS `message.ack_delivered` | ACK when message is received (WS or FCM), even if unread |
| Calls / friends / groups / session | **Immediate** FCM (not debounced) | Handle separately; do not delay calls behind chat aggregation |
| Deduping | Same `message_id` may arrive via WS and FCM | One local row; ACK once |

**Platform-dependent (not identical):** FCM collapse behaviour differs on Android vs iOS; killed-app data-only handling on Android vs APNs alert on iOS. Backend sends correct payloads; tray UX still depends on OS + your local notification code.

---

## Base URLs / auth

- REST: same API host as today  
- WebSocket: `/api/v1/chat/ws`  
- Auth: `Authorization: Bearer <access_token>` on REST  

---

## 1. Device registration (required)

```http
POST /api/v1/devices
Content-Type: application/json

{
  "device_id": "<stable-uuid-you-persist>",
  "token": "<FCM_DEVICE_TOKEN>",
  "platform": "android"
}
```

Rules:

- `platform` must be exactly `android` or `ios` (API rejects anything else).
- Reuse the same `device_id` across launches (upsert).
- Re-register on FCM token refresh.
- Logout: `DELETE /api/v1/devices/{device_id}`
- Debug: `GET /api/v1/devices`

Backend **skips** push to tokens whose stored platform is empty or not `android`/`ios`.

---

## 2. Android notification channels (create before receive)

| Channel ID | Used for |
|------------|----------|
| `iuqt_messages` | `new_message` |
| `iuqt_calls` | call events |
| `iuqt_social` | friends / groups / session |

---

## 3. Push event types the API sends

| `data.type` | When | Timing |
|-------------|------|--------|
| `new_message` | Chat message when recipient should get tray push | **Aggregated** (debounce) |
| `friend_request` | Incoming friend request | Immediate |
| `friend_accepted` | Your request was accepted | Immediate |
| `group_added` | You were added to a group | Immediate |
| `group_removed` | You were removed from a group | Immediate |
| `incoming_call` | Incoming voice/video call | Immediate (never delayed by chat queue) |
| `call_cancelled` | Call cancelled | Immediate |
| `call_ended` | Call ended | Immediate |
| `call_missed` | Missed call | Immediate |
| `session_replaced` | Logged in elsewhere | Immediate |

### Chat aggregation behaviour (backend)

When a user is offline (or connected but not viewing the chat) and receives many messages:

1. Messages are stored in Mongo and delivered over WebSocket when possible.
2. Chat pushes are **not** one FCM per message. They upsert a durable job in `push_notify_pending` keyed by `(user_id, conversation_id)`.
3. A short sliding debounce (`PUSH_CHAT_DEBOUNCE`, default `2s`) waits for the burst to settle.
4. The worker sends **one** FCM per conversation with the **latest** message snapshot + Mongo `unread_count`.
5. Opening/reading that conversation cancels the pending job (other chats untouched).
6. If unread becomes 0 or the user is viewing the chat on this API instance, the job is skipped.

Example: 100 messages across 20 conversations ⇒ up to **20** FCM sends (not 100).

### `new_message` payload shape (Android)

Backend sends **data-only** high-priority FCM (no `notification` block) so `onBackgroundMessage` can run while killed/background.

Also sets Android `CollapseKey=chat:{conversation_id}` so FCM can replace an undelivered prior message for that chat while still queued.

Data keys (strings):

- `type=new_message`
- `conversation_id`, `message_id`, `message_type`, `preview`
- `sender_id`, `sender_name`, `group_name?`
- `unread_count` (conversation unread from Mongo at send time; omit/empty if unknown)
- `title`, `body` (for local notification UI; body may include `(N)` when unread > 1)
- `android_channel_id=iuqt_messages`
- `ack_required=true`
- `user_id` (recipient id; informational)

Flutter **must** show a **local** notification from this data and ACK delivery for `message_id` immediately.

### `new_message` payload shape (iOS)

Notification + data (APNs alert) so the tray shows when killed. Headers include `apns-collapse-id=chat:{conversation_id}`; APS `thread-id` matches. ACK ASAP via NSE / open / history sync.

### Other types

Notification + data (system tray). Same string extras via `data` / notification extras. Calls use channel `iuqt_calls` and collapse tag `call:{call_id}`.

---

## 4. Notification grouping / replacement (Flutter)

### Identifiers

| Key | Value | Use |
|-----|-------|-----|
| Group / collapse | `chat:{conversation_id}` | One tray entry per conversation |
| Local notification id/tag | Prefer stable hash of `conversation_id` or the tag string | Replace on update |
| Navigation | `conversation_id` + `message_id` | Open chat / scroll to latest |

### Android

1. Create channel `iuqt_messages`.
2. On each `new_message` data message, show/update a **local** notification with:
   - `tag` / id derived from `conversation_id` (same tag ⇒ replaces previous for that chat).
   - title/body from data (`title`, `body`).
   - optional number badge from `unread_count`.
3. Do **not** create a new notification id per message.
4. On notification tap: navigate to `conversation_id`; sync history; ACK any still-`sent` messages.
5. When the user opens that conversation in-app: **cancel** the local notification for that tag only.
6. Different conversations keep different tags so they stay distinguishable.

### iOS

1. Rely on APNs alert + `thread-id` / collapse id from backend.
2. Prefer replacing/updating the same thread for a conversation when using local notifications.
3. Clear delivered notifications for that conversation when the chat is opened (UNUserNotificationCenter remove by thread/id).
4. Background ACK typically needs a Notification Service Extension; otherwise ACK on open/cold start/sync.

### Clearing rules

| Event | Flutter | Backend |
|-------|---------|---------|
| Open conversation / `client.visibility` with `conversation_id` | Dismiss that chat’s local notif | Cancels pending job; Redis viewing; WS `notification.clear` (`reason=opened`) to all devices |
| Mark read (HTTP/WS) | Dismiss that chat’s local notif | Cancels pending job; WS `notification.clear` (`reason=read`, includes `unread_count`) |
| Read / open on another device | **Must** handle `notification.clear` and dismiss by `conversation_id` tag | Fan-out via Redis pub/sub to other API instances’ sockets |
| Worker sees unread=0 / viewing | Dismiss on `notification.clear` (`reason=unread_zero` / `viewing`) | Skips FCM send |
| Other conversations | Leave alone | Leave alone |

**Important:** The API cannot remove notifications already shown by Android/iOS. Only your app can cancel local notifications. The backend guarantees: stop further FCM for that chat, and tell connected devices via `notification.clear`.

### WebSocket `notification.clear` (multi-device sync)

```json
{
  "type": "notification.clear",
  "data": {
    "conversation_id": "<id>",
    "reason": "read | opened | unread_zero | viewing",
    "unread_count": 0
  }
}
```

Flutter handler (all platforms):

```dart
void onNotificationClear(Map data) {
  final cid = data['conversation_id'] as String?;
  if (cid == null) return;
  // Cancel local notification with tag/id = chat:$cid only.
  cancelLocalNotificationForConversation(cid);
}
```

Also clear on resume if conversation list shows `unread_count == 0` for that chat (covers killed app / missed WS).

---

## 5. WhatsApp-style ticks (API contract)

| Tick | API meaning | Flutter must |
|------|-------------|--------------|
| Single grey ✓ | Message stored (`status=sent`) | Show from `message.sent` / history |
| Double grey ✓✓ | Device ACK only | Call delivered ACK (see below) |
| Double blue ✓✓ | Read ACK only | Call read only when chat is viewed |

**Never** treat “FCM received / shown” as delivered **or** read by itself for tick upgrades beyond what you explicitly ACK.  
**Do** treat FCM/WS receive as reason to **delivery-ACK** (even if user does not open the chat).

FCM send success on the server **never** marks delivered.

### Delivery ACK

```http
POST /api/v1/chat/conversations/{conversation_id}/delivered
{ "message_ids": ["…"] }
```

or WebSocket:

```json
{ "type": "message.ack_delivered", "data": { "conversation_id": "…", "message_ids": ["…"] } }
```

Server then notifies sender with `message.delivered` (idempotent).

### Read ACK

```http
POST /api/v1/chat/conversations/{conversation_id}/read
{ "message_ids": ["…"] }
```

or WebSocket `message.read`.

### Android killed / background (required for grey ticks without opening chat)

```dart
@pragma('vm:entry-point')
Future<void> firebaseMessagingBackgroundHandler(RemoteMessage message) async {
  final data = message.data;
  if (data['type'] != 'new_message') return;
  final cid = data['conversation_id'];
  final mid = data['message_id'];
  if (cid == nil || mid == null) return;
  await ackDelivered(cid, [mid]); // sets sender ✓✓ grey
  // show/replace local notification:
  // tag = 'chat:$cid', title/body/unread_count from data, channel iuqt_messages
}
```

Also ACK on:

- Foreground FCM / WS `message.new`
- Cold start / notification open (after sync)
- Reconnect: sync history → ACK all newly received still-`sent` messages

### Visibility

Send WS `client.visibility` with `app_state` + open `conversation_id` so the API can suppress tray push while the user is already viewing that chat and cancel pending jobs for that conversation.

### Deduping

Same `message_id` may arrive via WS and FCM — one local row; ACK once.

### Multi-device

- Each device registers its own FCM token.
- A message may notify every device; the device that receives it should ACK delivery.
- Reading/opening a chat on device A:
  - cancels pending server FCM jobs for that conversation
  - emits `notification.clear` to **all connected devices** of the same user (including other API replicas via Redis fan-out)
- Device B **must** cancel its local notification on `notification.clear` (do not assume the OS clears other devices).
- If device B was killed and misses WS: on next launch/resume, sync conversation list and clear local notifs where `unread_count == 0`.

### Visibility (required for cross-replica suppression)

Send WS `client.visibility` with `app_state` + open `conversation_id`. The API stores viewing in Redis so **every** API instance suppresses tray push for that chat while any device is viewing it.

---

## 6. Reconnect and synchronization

1. On WebSocket reconnect, use existing history / conversation list APIs to sync missing messages. Multi-instance APIs deliver live events over Redis Pub/Sub, but Pub/Sub is best-effort — **history sync remains mandatory** after reconnect or missed events.
2. Pending FCM jobs are reconciled server-side (Redis viewing / read / unread=0).
3. Do not rely on FCM as the source of truth for message content — Mongo via REST/WS is authoritative.
4. After reconnect, dismiss local notifications for conversations the user has already read (`unread_count == 0` or received `notification.clear`).
5. Deduplicate `message.new` by `message_id` (same id may arrive once via WS; retries/reconnects must not create duplicate rows).

---

## 7. Ops / staging checklist (backend)

```bash
APP_ENV=staging   # or production — FCM required by default
FCM_PROJECT_ID=iuqt-chat
FCM_CREDENTIALS_FILE=/absolute/path/to/service-account.json
PUSH_CHAT_DEBOUNCE=2s
PUSH_NOTIFY_WORKER_INTERVAL=500ms
PUSH_NOTIFY_MAX_ATTEMPTS=8
OPS_HEALTH_TOKEN=<long-random-secret>   # optional but recommended
```

Boot must show:

- `push: FCM ready provider=fcm … (APP_ENV=… fcm_required=true)`
- `push queue: debounce=… poll=… max_attempts=… worker=…`
- `realtime fanout: redis pub/sub enabled…` when Redis is up
- `ops: push-notify-health enabled…` when `OPS_HEALTH_TOKEN` is set

Queue health (no message content):

```http
GET /api/v1/ops/push-notify-health
X-Ops-Token: <OPS_HEALTH_TOKEN>
```

Missing/invalid credentials with FCM required ⇒ process exits (no silent LoggingPush).

Mongo collection: `push_notify_pending` (unique per user+conversation+kind; TTL on terminal rows).

---

## 8. Multi-instance backend behaviour (guaranteed)

| Situation | Backend behaviour |
|-----------|-------------------|
| User B WS on instance B, message processed on A | `message.new` fan-out over Redis → B’s socket |
| B viewing that chat on B | No FCM; WS still delivered |
| B online, not viewing | WS + aggregated FCM (tray) |
| B offline | Aggregated FCM only |
| Same instance A→A | Single local delivery (no duplicate via self-subscribe) |
| Redis temporarily down | Local WS only; FCM may over-notify; history sync recovers gaps |

## 9. Platform limitations (honest)

- **Android CollapseKey** only collapses undelivered messages at FCM; once shown as a local notification, Flutter must replace by tag.
- **iOS collapse** is best-effort (`apns-collapse-id` ≤ 64 bytes); notification centre behaviour varies by OS version.
- **OS tray clear** is always a client responsibility; backend only signals via `notification.clear`.
- **Redis Pub/Sub** is not a durable log — brief subscriber gaps require client history sync.
- **Real-device FCM QA** is outside this backend document — verify on physical Android/iOS builds.
