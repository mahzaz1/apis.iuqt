# Flutter — FCM & Message Delivery Integration (Authoritative)

**Audience:** Flutter developers implementing Firebase Cloud Messaging and WhatsApp-style ticks against the live IUQT Go API.  
**Source of truth:** Current Go implementation under `apis.iuqt/` (cross-checked against code). Older guides remain useful; **if they conflict with this file or the code, follow the code / this file.**  
**Production API:** `https://iuqt.novainpk.com`  
**WebSocket:** `wss://iuqt.novainpk.com/api/v1/chat/ws`

---

## 0. Mental model (read first)

```
PRIMARY realtime channel     = WebSocket (while process alive)
OFFLINE / tray channel       = FCM (aggregated for chat; immediate for calls/friends/…)
SOURCE OF TRUTH for content  = Mongo via REST history + WS message.new
SOURCE OF TRUTH for ticks    = message status + WS message.delivered / message.read
```

| Tick (sender UI) | Server meaning | What sets it |
|------------------|----------------|--------------|
| **Single grey ✓** | Message stored (`status=sent`) | Send succeeded (`message.sent` / history) |
| **Double grey ✓✓** | Recipient **device** confirmed receipt (`status=delivered`) | Authenticated **delivery ACK only** |
| **Double blue ✓✓** | Recipient **opened/viewed** chat (`status=read`) | Authenticated **read ACK only** |

### Non‑negotiable rules

1. **FCM accept, FCM display, or OS tray show must NEVER upgrade ticks by itself.**  
   Server comments and senders enforce: successful FCM send **never** marks delivered.
2. **Flutter must still delivery‑ACK** when the device has the message (from WS, FCM `message_id`, or history sync) so the **sender** can get ✓✓ grey.
3. **Read ACK only when the user is actually viewing that chat** — never on notification receive alone.
4. **Same `message_id` may arrive via WS + FCM + history** — one local row; ACK once; never downgrade status (`read` > `delivered` > `sent`).
5. **JPush is gone.** There is no JPush SDK, no `/api/v1/jpush/callback`, and no server-side JPush delivery confirmation. Push is **FCM only**.

---

## 1. What changed when JPush was removed

| Before (historical) | Now (current code) |
|---------------------|--------------------|
| JPush + optional FCM fallback | **FCM only** (`FirebasePush`) |
| JPush 送达 / callback could affect delivery UX | **Removed** (`jpush.go`, callback handlers, delivery confirm via JPush) |
| One FCM per offline message (older path) | Durable **aggregation** per `(user, conversation)` in Mongo `push_notify_pending` |
| Local-only WS on multi-instance | Redis Pub/Sub fan-out (`realtime.Fanout`) for user-targeted WS events |

Flutter must register **FCM device tokens** (`POST /api/v1/devices`) and implement delivery/read ACKs. Do not integrate JPush for IUQT.

---

## 2. Auth, base URLs, WebSocket connect

| Item | Value |
|------|--------|
| REST base | `https://iuqt.novainpk.com` |
| REST auth | `Authorization: Bearer <access_token>` on all chat/device routes below |
| WS path | `GET /api/v1/chat/ws` |
| WS auth | `Authorization: Bearer <access_token>` **or** `?token=<access_token>` |

On successful upgrade the server sends `connection.ready`:

```json
{
  "type": "connection.ready",
  "data": {
    "connection_id": "<uuid>",
    "user_id": "<hex ObjectId>",
    "server_time": "<RFC3339Nano>",
    "sync": {
      "history_path": "/api/v1/chat/conversations/{conversation_id}/messages",
      "conversations_path": "/api/v1/chat/conversations",
      "delivered_path": "/api/v1/chat/conversations/{conversation_id}/delivered",
      "read_path": "/api/v1/chat/conversations/{conversation_id}/read",
      "use_cursor": true,
      "dedupe_by": "message_id"
    }
  }
}
```

**Mandatory after every connect / reconnect / cold start:**

1. Handle `connection.ready`.
2. Send `client.visibility` for current lifecycle (see §6).
3. `GET /api/v1/chat/conversations` — refresh inbox `unread_count`.
4. For each conversation that needs catch-up:  
   `GET …/messages?cursor={last}&direction=after&limit=…`
5. Dedupe by message id (`id` on live events; `message_id` on history items — see §10).
6. **Delivery ACK** all newly received incoming messages still at `sent` (from your perspective as recipient).
7. If a chat is **on screen**, also **mark read**.
8. Clear local notifications for conversations with `unread_count == 0` (covers missed `notification.clear` while killed).

Redis Pub/Sub fan-out is **best-effort**, not a durable log. History sync is always required after reconnect.

---

## 3. Device registration (required for any FCM)

### Register / refresh

```http
POST /api/v1/devices
Authorization: Bearer <access_token>
Content-Type: application/json

{
  "device_id": "<stable-uuid-you-persist-on-device>",
  "token": "<FCM_REGISTRATION_TOKEN>",
  "platform": "android"
}
```

| Field | Rules (from `devices/service`) |
|-------|--------------------------------|
| `device_id` | Required; reuse across launches (upsert) |
| `token` | Required; re-register on FCM token refresh |
| `platform` | Exactly `android` or `ios` (anything else → 400) |

**200 response** (shape):

```json
{
  "id": "<mongo id>",
  "device_id": "…",
  "platform": "android",
  "token": "…",
  "created_at": "…",
  "updated_at": "…"
}
```

### List (debug)

```http
GET /api/v1/devices
→ { "items": [ … DeviceResponse … ] }
```

### Logout

```http
DELETE /api/v1/devices/{device_id}
→ { "status": "ok" }
```

Backend **skips** FCM to tokens whose stored platform is empty or not `android`/`ios`. Invalid FCM tokens are deleted server-side after send errors.

---

## 4. Android notification channels (create before receive)

| Channel ID (exact) | Used for `data.type` |
|--------------------|----------------------|
| `iuqt_messages` | `new_message` |
| `iuqt_calls` | `incoming_call`, `call_cancelled`, `call_ended`, `call_missed` |
| `iuqt_social` | `friend_request`, `friend_accepted`, `group_added`, `group_removed`, `session_replaced` |

These IDs are constants in `internal/modules/live/notify/firebase_push.go`.

---

## 5. FCM payload contract (from `FirebasePush`)

All FCM messages carry **string** data extras via `payloadToData` + `title` / `body` / `android_channel_id`. Chat adds `ack_required=true`.

### 5.1 Push `type` values

| `data.type` | Timing | Notes |
|-------------|--------|--------|
| `new_message` | **Aggregated** (~2s debounce) | Chat only |
| `incoming_call` | Immediate | Never queued behind chat |
| `call_cancelled` | Immediate | |
| `call_ended` | Immediate | |
| `call_missed` | Immediate | |
| `friend_request` | Immediate | |
| `friend_accepted` | Immediate | |
| `group_added` | Immediate | |
| `group_removed` | Immediate | |
| `session_replaced` | Immediate | Force re-login / clear session |

### 5.2 Chat aggregation (backend)

When `ShouldPushMessage` is true for a recipient:

1. Message is already in Mongo; WS `message.new` is fan-out when possible.
2. Server upserts one durable job in `push_notify_pending` keyed by `(user_id, conversation_id, kind=chat_message)`.
3. Sliding debounce (`PUSH_CHAT_DEBOUNCE`, default **2s**) waits for the burst to settle.
4. Worker sends **one** FCM with the **latest** message snapshot + Mongo `unread_count`.
5. Opening/reading that conversation cancels pending jobs for **that chat only**.
6. Worker skips send if viewing that chat or `unread_count <= 0` (and may emit `notification.clear`).

Example: 100 messages across 20 conversations ⇒ up to **20** FCM sends.

**Important for Flutter:** Aggregated FCM includes **only the latest** `message_id`. Other messages in the burst are **not** listed in the push. After FCM or cold start you must **sync history** and delivery‑ACK **all** still-`sent` incoming messages — not only the id in the push.

### 5.3 `new_message` — Android (data-only)

Backend sends **no** FCM `notification` block for `platform=android` + `type=new_message`.  
Config: high priority, TTL 24h, `CollapseKey=chat:{conversation_id}`.

Flutter **must** show a **local** notification from data (so `onBackgroundMessage` can run while killed/background).

Data keys present when non-empty (all strings):

| Key | Meaning |
|-----|---------|
| `type` | `new_message` |
| `conversation_id` | Chat to open |
| `message_id` | **Latest** message id (navigation + minimum ACK target) |
| `message_type` | e.g. `text`, `image`, `video`, `audio`, `document`, `contact` |
| `preview` | Short preview text |
| `sender_id` | Sender user id |
| `sender_name` | Display name / username |
| `group_name` | Set for group chats when available |
| `unread_count` | Conversation unread from Mongo at send time (omitted if ≤ 0) |
| `user_id` | Recipient user id (informational) |
| `title` | Local notification title (computed server-side) |
| `body` | Local notification body; may append `(N)` when unread > 1 |
| `android_channel_id` | `iuqt_messages` |
| `ack_required` | `"true"` |

### 5.4 `new_message` — iOS (alert + data)

Backend sets `Notification` + APNs alert so the tray can show when killed.

- Headers: `apns-priority=10`, `apns-push-type=alert`, `apns-collapse-id=chat:{conversation_id}` (truncated to 64 chars)
- APS: `thread-id` = same collapse tag, `content-available`, `mutable-content`, `category=NEW_MESSAGE`, sound default, badge `1`

Flutter must still delivery‑ACK ASAP (Notification Service Extension and/or open/cold-start/history sync). **Showing the APNs alert does not mark delivered.**

### 5.5 Other types (calls / social / session)

`notification` + data on both platforms. Collapse tags:

- Calls: `call:{call_id}`
- Friend request: `friend:{request_id}` when present
- Else: the `type` string

Call channel: `iuqt_calls`. Social/session: `iuqt_social`.

### 5.6 Local notification grouping (Flutter responsibility)

| Key | Value | Use |
|-----|-------|-----|
| Collapse / tag | `chat:{conversation_id}` | One tray entry per conversation |
| Local notif id/tag | Prefer stable id from `conversation_id` | Replace on update |
| Navigation | `conversation_id` + `message_id` | Open chat / scroll |

Android `CollapseKey` only collapses **undelivered** FCM messages at Google’s servers. Once you showed a local notification, **you** must replace by tag.  
The API **cannot** clear OS notifications. It only:

- stops further FCM for that chat (cancel pending job), and  
- sends WS `notification.clear` to connected devices.

---

## 6. Visibility (`client.visibility`) — required for correct FCM gating

### Client → server (WebSocket)

```json
{
  "type": "client.visibility",
  "data": {
    "app_state": "foreground",
    "conversation_id": "<ObjectId hex of open chat>"
  }
}
```

| Field | Behavior (from `SetVisibility`) |
|-------|----------------------------------|
| `app_state` | `"foreground"` or `"background"`; empty keeps previous; unknown ignored |
| `conversation_id` | Sets active chat when non-empty |
| `clear_conversation` | `true` clears active chat even if `conversation_id` empty |

Clear chat only:

```json
{ "type": "client.visibility", "data": { "clear_conversation": true } }
```

### When to send

| Moment | Payload |
|--------|---------|
| After WS connect | Current lifecycle + open chat if any |
| App foreground | `app_state=foreground` + current chat |
| App background / minimize | `app_state=background` |
| Open a chat screen | `foreground` + that `conversation_id` |
| Leave chat (inbox / other chat) | Update `conversation_id` **or** `clear_conversation: true` |

### Server effects

1. Local hub + Redis viewing (`ViewingTracker`) — other API replicas can suppress tray push.
2. Opening a conversation (`conversation_id` set, not clearing) → cancel pending FCM job for that chat + emit `notification.clear` with `reason=opened`.

### Critical: 30‑second freshness

A connection suppresses FCM for a conversation only if:

- `app_state` is **not** `background`, and  
- `lastVisibilityAt` is within **`visibilityFreshFor = 30s`**, and  
- `activeConversationID` equals that conversation.

**Flutter must re-send `client.visibility` at least every ~25–30 seconds while a chat stays open** (and on every lifecycle/route change). Stale/zombie sockets after force-kill intentionally **do not** block tray push forever.

### Gating summary (`Hub.ShouldPushMessage`)

| Recipient state | WS `message.new` | Aggregated FCM |
|-----------------|------------------|----------------|
| Viewing **this** chat (fresh local or Redis) | Yes (if connected) | **No** |
| Online, inbox / other chat / background | Yes if connected | **Yes** |
| Offline / no socket | No | **Yes** (if tokens registered) |
| Redis down | Local WS only | May **over-notify** (local viewing only) |

---

## 7. WhatsApp-style ticks — exact API contract

### 7.1 Status values (Mongo / JSON)

From `internal/modules/chat/model/message.go`:

- `sent` → single grey  
- `delivered` → double grey  
- `read` → double blue  

Never downgrade locally when merging history / events.

### 7.2 Sender path (User A)

Prefer WebSocket send:

```json
{ "type": "message.send", "data": { "conversation_id": "…", "content": "…" } }
```

Media variants: `message.send_image` | `message.send_video` | `message.send_audio` | `message.send_document` with `media_id` (+ optional `duration_seconds` for audio, `reply_to_message_id`).

HTTP alternatives exist (`POST …/messages`, `POST …/messages/media`) and also fan out the same events.

| Event | Meaning | Tick |
|-------|---------|------|
| `message.sent` | Saved; body is `MessageResponse`, usually `status=sent` | ✓ |
| `message.delivered` | `{ conversation_id, message_id, delivered_at, user_id? }` | That id → ✓✓ grey |
| `message.read` | `{ conversation_id, message_ids[], read_at, unread_count, user_id? }` | Those ids → ✓✓ blue |

Apply only to messages **you** sent. Idempotent.

### 7.3 Delivery ACK (User B — recipient)

**When (required):**

| Situation | Action |
|-----------|--------|
| Live `message.new` | Delivery ACK that message (even if unread / chat not open) |
| Android FCM `new_message` in background/killed | ACK `message_id` from data **and** later sync history to ACK the rest of the burst |
| Cold start / notification tap | Sync conversation → ACK all still-`sent` incoming |
| Reconnect | Same after `direction=after` sync |

**HTTP:**

```http
POST /api/v1/chat/conversations/{conversation_id}/delivered
Authorization: Bearer …
Content-Type: application/json

{ "message_ids": ["id1", "id2"] }
```

Constraints: `message_ids` required, max **100** unique ObjectIds, must exist and belong to this conversation; caller must be a valid recipient.

**200 response** (`DeliveredBatchReceipt`):

```json
{
  "conversation_id": "…",
  "message_ids": ["id1"],
  "delivered_at": "…",
  "user_id": "<recipient>"
}
```

`message_ids` lists only messages that **transitioned** `sent → delivered`. Empty list = already delivered (OK).

**WebSocket equivalent:**

```json
{
  "type": "message.ack_delivered",
  "data": {
    "conversation_id": "…",
    "message_ids": ["id1", "id2"]
  }
}
```

Server then notifies **senders** with `message.delivered` (one event per newly transitioned message). The ACK’ing client does **not** get a dedicated WS success envelope for the ACK itself (HTTP response is the confirmation for REST).

### 7.4 Read ACK (double blue)

Only when messages are **visible on screen** in that conversation.

**HTTP:**

```http
POST /api/v1/chat/conversations/{conversation_id}/read
{ "message_ids": ["id1", "id2"] }
```

**WS:**

```json
{
  "type": "message.read",
  "data": {
    "conversation_id": "…",
    "message_ids": ["id1", "id2"]
  }
}
```

**200 / WS fan-out data** (`ReadReceipt` public fields):

```json
{
  "conversation_id": "…",
  "message_ids": ["…"],
  "read_at": "…",
  "unread_count": 0,
  "user_id": "<reader>"
}
```

Server also: cancels pending FCM for that conversation; emits `notification.clear` with `reason=read`.

**Do not** mark read because:

- a notification appeared,  
- FCM was received,  
- user tapped notification but you only opened the inbox (delivery ACK only until the chat screen is open).

### 7.5 Private vs group ticks

| Chat type | How status is stored / shown to sender |
|-----------|----------------------------------------|
| **Private 1:1** | Status on the message document (`sent` → `delivered` → `read`) |
| **Group** | Per-member receipts; **outgoing** status aggregated: `delivered` / `read` only when **all** remaining member receipts reach that level; otherwise stays `sent` |

Flutter should still render ticks from `status` on history / live events; do not invent per-member tick UI unless product requires it (backend aggregate is what history returns for senders).

### 7.6 Sender reconnect recovery (receipt-status)

If the sender missed `message.delivered` / `message.read` while offline:

```http
POST /api/v1/chat/conversations/{conversation_id}/receipt-status
Authorization: Bearer …
Content-Type: application/json

{ "message_ids": ["…"] }
```

**200:**

```json
{
  "conversation_id": "…",
  "items": [
    {
      "message_id": "…",
      "status": "sent|delivered|read",
      "delivered_at": "…",
      "read_at": "…"
    }
  ]
}
```

Only **outgoing** messages (you are sender) are returned. Group items may omit timestamps and use aggregated `status`. Merge into local store **without downgrading**.

---

## 8. WebSocket `notification.clear` (multi-device tray sync)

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

| Field | Notes |
|-------|--------|
| `conversation_id` | Always present when emitted |
| `reason` | `read`, `opened`, `unread_zero`, `viewing` (from queue skip / open / mark-read paths) |
| `unread_count` | Included only when ≥ 0 (e.g. after read / unread_zero). Omitted for `opened` / some viewing clears (`unreadCount=-1` in hub) |

**Flutter (every connected device):**

```dart
void onNotificationClear(Map data) {
  final cid = data['conversation_id'] as String?;
  if (cid == null) return;
  cancelLocalNotificationForConversation(cid); // tag chat:$cid only
}
```

If device was killed and missed WS: on resume, clear local notifs where inbox `unread_count == 0`.

---

## 9. Receiving live messages (`message.new`)

Envelope `data` is `MessageNewPayload` (note field names):

| Field | Notes |
|-------|--------|
| `id` | Message ObjectId hex (**not** `message_id`) |
| `conversation_id`, `sender_id`, `receiver_id?`, `message_type`, `content`, … | Same family as `MessageResponse` |
| `status` | Usually `sent` for the recipient until they ACK |
| `unread_count` | Recipient’s conversation unread |
| `cursor` | Opaque watermark for history `?cursor=` |

Per-connection dedupe: hub/client skip duplicate `message.new` for the same `id` (ring buffer ~256). Still dedupe against history locally.

**Flutter on `message.new`:**

1. Upsert local DB by `id`.
2. Update inbox preview / unread.
3. **Delivery ACK** that id (HTTP or `message.ack_delivered`).
4. If **this** chat is on screen → mark **read** for visible messages; do **not** show a tray notification.
5. If another screen → optional in-app banner; keep correct `client.visibility`.

---

## 10. History sync (authoritative catch-up)

```http
GET /api/v1/chat/conversations/{conversation_id}/messages?cursor={opaque}&direction=after|before|latest&limit={n}
```

| `direction` | Use |
|-------------|-----|
| `after` (default for sync) | Messages at/after cursor ascending — **reconnect catch-up**. Empty cursor = from beginning |
| `before` | Older page |
| `latest` | Alias: before + empty cursor (initial chat open) |

History items use **`message_id`** (not `id`). Live `message.new` / `message.sent` use **`id`**. Treat them as the same identifier when deduping.

Each item includes `status`, optional `delivered_at` / `read_at`, and `cursor` for the next page.

Inbox:

```http
GET /api/v1/chat/conversations
→ { "items": [ { "conversation_id", "unread_count", "last_message", … } ], "limit", "offset", "total" }
```

---

## 11. Android / iOS implementation matrix

### Android

| App state | How message arrives | Flutter must |
|-----------|---------------------|--------------|
| Foreground, viewing chat | WS `message.new` (no FCM expected) | Insert; delivery ACK; mark read; no local notif |
| Foreground, other screen | WS ± later aggregated FCM data | Insert; delivery ACK; optional in-app banner; if FCM arrives, replace local notif by tag **or** ignore tray if you already showed in-app |
| Background | Data-only FCM (+ WS if socket alive) | `firebaseMessagingBackgroundHandler`: delivery ACK `message_id`; show/replace local notif `tag=chat:{cid}`; channel `iuqt_messages` |
| Killed | Data-only FCM | Same background handler; on launch sync history → ACK remaining `sent` messages |
| Notification tap | Intent extras from your local notif | Navigate to `conversation_id`; sync; ACK; mark read only after chat UI visible |

```dart
@pragma('vm:entry-point')
Future<void> firebaseMessagingBackgroundHandler(RemoteMessage message) async {
  final data = message.data;
  if (data['type'] != 'new_message') {
    // Handle calls/friends/session separately (system may already show alert for those).
    return;
  }
  final cid = data['conversation_id'];
  final mid = data['message_id'];
  if (cid == null || mid == null) return;

  await ackDelivered(cid, [mid]); // grey ticks for THIS latest id
  await showOrReplaceLocalNotification(
    tag: 'chat:$cid',
    title: data['title'] ?? '',
    body: data['body'] ?? '',
    channelId: data['android_channel_id'] ?? 'iuqt_messages',
    payload: data,
  );
  // Full burst ACK happens on next sync (aggregated push only carries latest message_id).
}
```

### iOS

| App state | How message arrives | Flutter must |
|-----------|---------------------|--------------|
| Foreground, viewing chat | WS | Same as Android |
| Background / killed | APNs alert + data | Tray may show without Dart; **ACK via NSE and/or cold start sync** |
| Notification open | UserNotification response | Sync → delivery ACK → open chat → read |

Do **not** treat APNs delivery as tick upgrade. Prefer a Notification Service Extension that calls `POST …/delivered` with the `message_id` from extras when possible; always reconcile with history on launch.

---

## 12. End-to-end lifecycle (one private message)

```
A sends (WS message.send or HTTP POST …/messages)
  → Mongo insert status=sent
  → A receives message.sent                        → A UI: ✓
  → B receives message.new (WS fan-out / Redis)    → B inserts locally
  → if B not viewing this chat:
       enqueue push_notify_pending (debounce)
       → FCM new_message (latest snapshot)
  → B delivery ACK (WS or HTTP)                    → Mongo status=delivered
  → A receives message.delivered                   → A UI: ✓✓ grey
  → B opens chat + mark read                       → Mongo status=read
       cancel pending FCM; notification.clear
  → A receives message.read                        → A UI: ✓✓ blue
```

FCM success on the server is **not** a step that changes `status`.

---

## 13. Scenario checklists

### Scenario A — Both online, B viewing that chat

1. B sends frequent `client.visibility` (`foreground` + `conversation_id`).  
2. A sends → B gets `message.new` only (no tray).  
3. B delivery ACK + mark read.  
4. A: ✓ → ✓✓ grey → ✓✓ blue.  

### Scenario B — B in inbox / other chat (app open)

1. Visibility: foreground, wrong/empty conversation.  
2. Expect WS `message.new` **and** aggregated FCM (data-only on Android).  
3. Dedupe by id; one delivery ACK; optional banner; replace local notif by tag if shown.  

### Scenario C — B minimized, net on

1. Send `app_state=background`.  
2. Expect tray FCM; ACK from background handler (Android) or NSE/open (iOS).  
3. On resume: visibility + sync + ACK gaps + clear notifs if unread=0.  

### Scenario D — B killed, net on

1. Aggregated FCM while dead.  
2. Android background isolate: local notif + ACK latest id.  
3. Cold start / tap: full history sync → ACK all remaining `sent` → read only if chat opened.  

### Scenario E — Offline then reconnect

1. No FCM while offline without connectivity.  
2. On reconnect: `connection.ready` → sync `direction=after` → delivery ACK → read if viewing.  
3. Sender may call `receipt-status` to repair missed tick events.  

### Scenario F — Multi-device (B1 phone, B2 tablet)

1. Each device registers its own FCM token.  
2. FCM fans out to all android/ios tokens.  
3. First successful delivery ACK upgrades sender ticks (idempotent).  
4. Read/open on B1 → `notification.clear` to B2 (via Redis fan-out if needed); B2 cancels local notif.  

### Scenario G — Burst of 50 messages in one chat while B offline

1. One pending job; one FCM with latest `message_id` + `unread_count`.  
2. Flutter shows **one** local notification (replace by tag).  
3. Sync history → ACK **all** new incoming ids still `sent`.  

---

## 14. Recommended Flutter module layout

```
FcmService
  ├─ request permission / get token / onTokenRefresh → POST /devices
  ├─ foreground handler
  ├─ background handler (Android entry-point)
  └─ local notifications (channels + chat:{cid} tags)

ChatSocket
  ├─ connect with Bearer or ?token=
  ├─ connection.ready → SyncService
  ├─ client.visibility (lifecycle + 25–30s heartbeat while in chat)
  ├─ message.* / notification.clear handlers
  └─ reconnect backoff

SyncService
  ├─ GET conversations
  ├─ GET messages?direction=after&cursor=
  ├─ ackDelivered / markRead
  └─ receipt-status for outgoing repair

TickStore
  └─ merge by message id; never downgrade sent < delivered < read
```

### Notification open (pseudocode)

```dart
Future<void> onNotificationOpen(Map extras) async {
  if (extras['type'] != 'new_message') return;
  final cid = extras['conversation_id']!;
  await ensureAuthAndSocket();
  await socket.sendVisibility(appState: 'foreground', conversationId: cid);
  final synced = await syncConversationAfter(cid); // direction=after
  await ackDelivered(cid, synced.incomingStillSentIds);
  await navigateToChat(cid);
  await markRead(cid, visibleIncomingIds);
}
```

---

## 15. REST quick reference (verified routes)

| Method | Path | Body / query |
|--------|------|----------------|
| POST | `/api/v1/devices` | `{ device_id, token, platform }` |
| GET | `/api/v1/devices` | — |
| DELETE | `/api/v1/devices/{device_id}` | — |
| GET | `/api/v1/chat/conversations` | inbox (`unread_count` per item) |
| GET | `/api/v1/chat/conversations/{id}/messages` | `cursor`, `direction=after\|before\|latest`, `limit` |
| POST | `/api/v1/chat/conversations/{id}/messages` | send text |
| POST | `/api/v1/chat/conversations/{id}/messages/media` | send media |
| POST | `/api/v1/chat/conversations/{id}/delivered` | `{ message_ids }` |
| POST | `/api/v1/chat/conversations/{id}/read` | `{ message_ids }` |
| POST | `/api/v1/chat/conversations/{id}/receipt-status` | `{ message_ids }` (sender recovery) |
| GET | `/api/v1/chat/ws` | WebSocket upgrade |
| GET | `/api/v1/ops/push-notify-health` | Header `X-Ops-Token` (ops only; not for app) |

---

## 16. WebSocket event catalog (ticks / push related)

### Client → server

| `type` | `data` |
|--------|--------|
| `message.send` (+ image/video/audio/document) | `conversation_id`, content / `media_id`, … |
| `message.ack_delivered` | `conversation_id`, `message_ids[]` |
| `message.read` | `conversation_id`, `message_ids[]` |
| `client.visibility` | `app_state?`, `conversation_id?`, `clear_conversation?` |

### Server → client

| `type` | Flutter action |
|--------|----------------|
| `connection.ready` | Start catch-up using `sync` paths |
| `message.sent` | Sender: single tick |
| `message.new` | Insert by `id`; delivery ACK; maybe read |
| `message.delivered` | Sender: double grey for `message_id` |
| `message.read` | Sender: double blue for `message_ids` |
| `notification.clear` | Cancel local notif for `conversation_id` |
| `session.replaced` | Disconnect; force login; unregister device |
| `error` | `{ code, message }` |

Other chat/call/friend events exist in `protocol.go` but are outside the tick/FCM core; handle as already implemented in the app.

---

## 17. Duplicate & multi-device rules

1. Dedupe key: message ObjectId (`id` / `message_id`).  
2. WS may deliver `message.new` once per connection; FCM may still fire for tray — one local row.  
3. Repeated delivery/read ACK is safe (server no-ops).  
4. Multi-device: register each token; clear tray via `notification.clear`; sync unread on resume.  
5. On `session_replaced` (WS and/or FCM): clear tokens, disconnect, force login.

---

## 18. Testing checklist (physical devices)

| # | Test | Expect |
|---|------|--------|
| 1 | Both online, B in chat + visibility heartbeat | Instant WS; no tray; A ✓→✓✓→blue |
| 2 | B inbox, A sends | WS + FCM; one UI row; ACK once |
| 3 | B background Android | Data-only FCM → local notif + ACK → A ✓✓ |
| 4 | B killed Android | Same; cold start sync ACKs rest of burst |
| 5 | B killed iOS | APNs tray; ACK via NSE/open/sync; A ✓✓ after ACK |
| 6 | Tap notification | Opens correct chat; ACK; read only after open |
| 7 | 20 chats × many msgs while B offline | ≤20 FCMs; one notif per chat tag |
| 8 | Read on device A | Device B cancels local notif on `notification.clear` |
| 9 | Stop visibility heartbeat >30s while “in chat” | FCM may appear (stale viewing) — confirms freshness |
| 10 | Logout | `DELETE /devices/{id}`; no further pushes for that token |
| 11 | Sender missed receipts | `receipt-status` repairs ticks without downgrade |
| 12 | Group: one member ACKs | Sender may stay ✓ until **all** members delivered/read |

---

## 19. Do / Don’t

### DO

- Register FCM with exact `platform` `android`/`ios`.  
- Create the three Android channels before receiving.  
- Heartbeat `client.visibility` while a chat is open (≤30s).  
- On reconnect: sync → delivery ACK → read if visible.  
- Show/replace **one** local notification per `conversation_id`.  
- Handle `notification.clear` on every device.  
- Upgrade ticks only from server status / `message.sent|delivered|read` / history / `receipt-status`.

### DON’T

- Use JPush or invent undocumented push providers.  
- Treat FCM accept/display as delivered or read for ticks.  
- Mark read from notification receive alone.  
- Skip history sync after reconnect (fan-out is not durable).  
- Create a new notification id per message in a burst.  
- Assume Android and iOS FCM payloads are identical (`new_message` is data-only on Android only).  
- Downgrade tick status when merging.

---

## 20. Unclear / missing contracts (do not invent)

Documented gaps where the backend does **not** fully specify Flutter-only behavior:

1. **Burst ACK completeness:** Aggregated FCM carries only the **latest** `message_id`. There is no push field listing all pending ids — Flutter must sync history to ACK the rest.  
2. **iOS NSE:** Backend sets `mutable-content` / `content-available` but does not ship an NSE. How you ACK while the app is killed on iOS is a client engineering choice (NSE vs open/sync only).  
3. **Visibility heartbeat interval:** Server enforces **30s freshness**; it does not define a mandatory client timer — use ≤30s while viewing.  
4. **WS ACK response:** `message.ack_delivered` does not echo a success event to the ACK’ing socket; rely on HTTP response when using REST, or infer from lack of `error` + eventual sender-side events.  
5. **Exact local notification APIs** (Flutter packages, Android 13+ permission UX, APNs entitlement setup) are outside this backend contract.  
6. **Badge number on iOS:** APS badge is hard-coded to `1` on alert pushes — not total unread. Use inbox/`unread_count` APIs for real badges if required.

If product needs a new field or event, change the Go API first — do not invent client-only protocols.

---

## 21. Scope of this document

This file is the **sole** Flutter FCM + message-delivery / ticks integration guide for the IUQT API. Older overlapping FCM/push/ticks Markdown guides have been removed.

Server deploy notes (if needed by ops, not Flutter coding) live in `docs/SERVER_DEPLOY_GUIDE.md`.

---

## 22. Copy-paste constants

```dart
const kApiBase = 'https://iuqt.novainpk.com';
const kWsPath = '/api/v1/chat/ws';

const kChannelMessages = 'iuqt_messages';
const kChannelCalls = 'iuqt_calls';
const kChannelSocial = 'iuqt_social';

const kPushNewMessage = 'new_message';
const kPushIncomingCall = 'incoming_call';
const kPushSessionReplaced = 'session_replaced';

const kWsConnectionReady = 'connection.ready';
const kWsMessageSend = 'message.send';
const kWsMessageSent = 'message.sent';
const kWsMessageNew = 'message.new';
const kWsMessageDelivered = 'message.delivered';
const kWsMessageAckDelivered = 'message.ack_delivered';
const kWsMessageRead = 'message.read';
const kWsClientVisibility = 'client.visibility';
const kWsNotificationClear = 'notification.clear';
const kWsSessionReplaced = 'session.replaced';

const kStatusSent = 'sent';
const kStatusDelivered = 'delivered';
const kStatusRead = 'read';

/// Re-send client.visibility at least this often while a chat stays open.
const kVisibilityHeartbeat = Duration(seconds: 25);
```

---

**Implementation order:** (1) devices + channels, (2) WS + visibility heartbeat, (3) ticks via sent/delivered/read, (4) sync + delivery ACK, (5) FCM foreground/background/killed, (6) `notification.clear` + multi-device, (7) scenario QA table above.

*Generated from the current Go API implementation. Accuracy over brevity; do not invent endpoints or fields beyond this contract.*
