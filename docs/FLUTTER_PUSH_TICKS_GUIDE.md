# IUQT Flutter — Push Notifications, Message Ticks & Events (Complete Implementation Guide)

**Audience:** Flutter developers and AI coding agents implementing the mobile client.  
**Scope:** How the **IUQT API expects** the Flutter app to behave for chat delivery ticks, WebSocket events, and offline sync.  
**Backend base URL:** `https://iuqt.novainpk.com`  
**Do not invent parallel protocols.** Follow these contracts exactly.

---

## 0. Mental model (read this first)

```
┌─────────────────────────────────────────────────────────────────┐
│  TICKS (sender UI)                                              │
│  ✓        = server saved the message (status=sent)              │
│  ✓✓ grey  = recipient DEVICE confirmed receipt (delivered)      │
│  ✓✓ blue  = recipient OPENED the chat and marked read           │
└─────────────────────────────────────────────────────────────────┘

┌─────────────────────────────────────────────────────────────────┐
│  HOW GREY TICKS GET SET (idempotent)                            │
│  Flutter delivery ACK (live message.new / sync / cold start)    │
│  NEVER: “WS enqueued message.new” alone                         │
└─────────────────────────────────────────────────────────────────┘

┌─────────────────────────────────────────────────────────────────┐
│  PRIMARY CHANNEL                                                │
│  WebSocket = realtime chat + receipts while app process alive   │
│  Grey ticks require authenticated delivery ACK from recipient   │
└─────────────────────────────────────────────────────────────────┘
```

**Critical rule for Cursor / implementers:**  
Push notification showing on the phone is **not** the same as Flutter marking something locally. The **sender’s ticks** update only when the **server** emits `message.delivered` / `message.read` (or the sender refreshes history that already has those statuses). Flutter on the **recipient** device must still **ACK delivery** and **mark read** when required so the server can notify the sender.

---

## 1. Credentials & base URLs

| Item | Value / rule |
|------|----------------|
| API | `https://iuqt.novainpk.com` |
| WebSocket | `wss://iuqt.novainpk.com/api/v1/chat/ws` (JWT as used by existing auth) |
| Auth | `Authorization: Bearer <access_token>` on all REST below |

---

## 2. Tick rendering rules (sender bubble)

| Local / server `status` | UI |
|-------------------------|-----|
| sending / optimistic | clock or single pending indicator (optional) |
| `sent` | **Single grey tick** |
| `delivered` | **Double grey ticks** |
| `read` | **Double blue ticks** |

Sources of truth for status:

1. Your own send response / `message.sent` → `sent`
2. Incoming `message.delivered` (for your message ids) → upgrade to `delivered` (never downgrade)
3. Incoming `message.read` (for your message ids) → upgrade to `read` (never downgrade)
4. History fetch may already contain final status — merge by `message_id`, never downgrade

**Never downgrade:** `read` → `delivered` → `sent` is forbidden.

---

## 3. App lifecycle states Flutter must report

The server decides whether to send a **tray push** after WebSocket delivery using your visibility reports.

### Event: `client.visibility` (client → server, WebSocket)

```json
{
  "type": "client.visibility",
  "data": {
    "app_state": "foreground",
    "conversation_id": "OBJECT_ID_OF_OPEN_CHAT"
  }
}
```

| When | Payload |
|------|---------|
| App enters foreground | `"app_state":"foreground"` |
| User opens a chat screen | `"app_state":"foreground"`, `"conversation_id":"<that chat id>"` |
| User leaves chat (back to inbox / other chat) | update `conversation_id` to new chat, **or** `"clear_conversation": true` |
| App minimized / backgrounded | `"app_state":"background"` |
| App resumes | `"app_state":"foreground"` + current chat id if any |

Clear chat without changing app state:

```json
{
  "type": "client.visibility",
  "data": {
    "clear_conversation": true
  }
}
```

### Why this matters

| Your report | Server tray push after WS? |
|-------------|----------------------------|
| Foreground + viewing **this** conversation | **No** push |
| Foreground + viewing **another** conversation | **Yes** push |
| Foreground + no conversation reported (inbox) | **Yes** push |
| Background / minimized | **Yes** push |
| No WebSocket (killed) | Push via offline path |
| Stale visibility (zombie socket after kill) | **Yes** push |

**Implement visibility early** (right after WS connect + on every lifecycle / route change).

---

## 4. Device registration (required for any tray push)

### After login + device push token available

```http
POST /api/v1/devices
Authorization: Bearer …
Content-Type: application/json

{
  "device_id": "<stable-uuid-you-persist>",
  "token": "<DEVICE_PUSH_TOKEN>",
  "platform": "android"
}
```

`platform` must be `android` or `ios`.  
Reuse the same `device_id` across launches (upsert). Re-register when the push token changes.

### Logout

```http
DELETE /api/v1/devices/{device_id}
```

### List (debug)

```http
GET /api/v1/devices
```

---

## 5. WebSocket: connection & sync

### On connect you receive `connection.ready`

```json
{
  "type": "connection.ready",
  "data": {
    "connection_id": "…",
    "user_id": "…",
    "server_time": "…",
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

### Mandatory reconnect / cold-start sequence

1. Connect WebSocket (auth).
2. Handle `connection.ready`.
3. Send `client.visibility` for current lifecycle.
4. `GET /api/v1/chat/conversations` — refresh inbox.
5. For each conversation with pending catch-up (or all recent):  
   `GET /api/v1/chat/conversations/{id}/messages?cursor={lastCursor}&direction=after&limit=…`
6. Dedupe by `message_id` / `id` against live `message.new`.
7. **Delivery ACK** all incoming messages that are still `sent` from your perspective as recipient (see §7).
8. If user is **currently viewing** a chat, also **mark read** (see §8).

---

## 6. Sending messages (you are User A)

Prefer WebSocket:

```json
{ "type": "message.send", "data": { "conversation_id": "…", "content": "…" } }
```

Media variants: `message.send_image` | `send_video` | `send_audio` | `send_document` with `media_id`.

### Events you handle as sender

| Event | Meaning | Tick UI |
|-------|---------|---------|
| `message.sent` | Server saved; includes message body + `status` usually `sent` | **Single grey** |
| `message.delivered` | `{ conversation_id, message_id, delivered_at, user_id? }` | That message → **double grey** |
| `message.read` | `{ conversation_id, message_ids[], read_at, … }` | Those ids → **double blue** |

Apply updates only to messages **you sent**. Idempotent.

---

## 7. Delivery acknowledgement (you are User B — recipient)

You must ACK when your device **has the message content** and the server might not yet know (especially after kill / offline).

### When to ACK (required)

| Situation | Action |
|-----------|--------|
| Cold start after kill | After history sync, ACK all newly fetched messages where you are recipient and status is still `sent` (or you had not acked) |
| Reconnect after offline | Same after `direction=after` sync |
| Opened from notification | Sync that `conversation_id`, then ACK those message ids |
| Live `message.new` while app open | **Required for grey ticks** while in-chat. Server does **not** mark delivered on WS enqueue alone. |

### HTTP

```http
POST /api/v1/chat/conversations/{conversation_id}/delivered
Authorization: Bearer …
Content-Type: application/json

{ "message_ids": ["id1", "id2"] }
```

Response `200`:

```json
{
  "conversation_id": "…",
  "message_ids": ["id1"],
  "delivered_at": "…",
  "user_id": "…"
}
```

Only IDs that transitioned `sent → delivered` are returned. Empty list = already delivered (OK).

### WebSocket equivalent

```json
{
  "type": "message.ack_delivered",
  "data": {
    "conversation_id": "…",
    "message_ids": ["id1", "id2"]
  }
}
```

Server then notifies **senders** with `message.delivered`.

### What NOT to do

- Do **not** ACK only because a notification was shown if you have not synced message bodies yet (prefer: sync → then ACK).
- Do **not** skip ACK after kill/offline — grey ticks on the sender require your delivery ACK.

---

## 8. Read receipts (double blue)

Only when the user **actually opens / views** the conversation (messages on screen).

### When to mark read

- User opens chat screen and messages are visible.
- User scrolls to new messages in an open chat.
- **Not** when notification appears.
- **Not** when app is killed and only OS shows a banner.
- **Not** when user taps notification but you only show inbox without opening that chat (then only delivery ACK, not read).

### HTTP

```http
POST /api/v1/chat/conversations/{conversation_id}/read
Authorization: Bearer …

{ "message_ids": ["id1", "id2"] }
```

### WebSocket

```json
{
  "type": "message.read",
  "data": {
    "conversation_id": "…",
    "message_ids": ["id1", "id2"]
  }
}
```

You will also receive `message.read` (including echo). Update UI; idempotent.

---

## 9. Receiving live messages (`message.new`)

While WebSocket is connected:

1. Insert/update message in local DB (dedupe by id).
2. Update inbox preview / unread.
3. If **this conversation is open on screen**:
   - Optionally ACK delivered (safe).
   - Mark **read** for visible messages.
   - Do **not** show a local system notification.
4. If **another screen** / inbox:
   - Update badge.
   - Optional in-app banner.
   - **Dedupe** by `message_id` so you don’t double-alert if the same message arrives twice.
5. Keep sending correct `client.visibility`.

---

## 10. Notification open path

When the user opens the app from a notification (or cold-starts after being killed):

1. Ensure auth + WebSocket.
2. Sync the relevant `conversation_id`.
3. **Delivery ACK** for received message ids.
4. If the chat screen is open → **mark read**.
5. Never mark read from notification receive alone.

---

## 11. Six scenarios — exact Flutter checklist

### Scenario 1 — App OPEN + Internet ON (user in that chat)

| Step | Flutter |
|------|---------|
| Visibility | `foreground` + that `conversation_id` |
| Receive | Via `message.new` only (no tray expected) |
| As recipient | Mark **read** when messages visible |
| As sender | `message.sent` → ✓ ; `message.delivered` → ✓✓ grey ; `message.read` → ✓✓ blue |
| Push | Do not show local duplicate notifications for this chat |

### Scenario 2 — App OPEN + Internet OFF

| Step | Flutter |
|------|---------|
| Offline | Queue outgoing sends locally if you support; show pending |
| Incoming | Nothing until net returns |
| On reconnect | WS connect → sync history → **delivery ACK** → if chat open → **read** |
| Sender ticks | Stay ✓ until your device ACKs / server confirms |

### Scenario 3 — App MINIMIZED + Internet ON

| Step | Flutter |
|------|---------|
| On minimize | Send `client.visibility` `{ "app_state":"background" }` |
| Expect | System tray push **and/or** WS if socket still alive |
| Ticks for A | Grey via your delivery ACK (not via WS enqueue alone) |
| On resume | `foreground` + current chat; sync; ACK any gaps; read if chat open |
| Dedupe | Same `message_id` from WS + push → one UI update |

### Scenario 4 — App MINIMIZED + Internet OFF

| Step | Flutter |
|------|---------|
| | Same as offline; on net restore → Scenario 2 reconnect path |
| Minimize visibility | Still send `background` when possible |

### Scenario 5 — App KILLED + Internet ON

| Step | Flutter |
|------|---------|
| While dead | App process is not running |
| Server | Does **not** set ✓✓ grey until recipient ACKs after reopen/sync |
| On cold start / noti tap | Login session → WS → visibility → sync conversation(s) → **delivery ACK** → if user lands in chat → **read** |
| Register device | Optional `POST /devices` for future push providers |

### Scenario 6 — App KILLED + Internet OFF

| Step | Flutter |
|------|---------|
| While dead+offline | No notification |
| Sender | Single ✓ |
| When user opens later with net | Full sync → **delivery ACK** → ✓✓ on A ; open chat → **read** → blue |

---

## 12. Recommended Flutter architecture

```
AppLifecycle / RouteObserver
  └─ emit client.visibility

DevicesApi (optional)
  └─ register / unregister device tokens

ChatSocket
  └─ connect, send, handle envelopes, reconnect backoff

SyncService
  └─ on connection.ready / resume / noti open
      └─ conversations + messages?cursor=&direction=after
      └─ DeliveryApi.ack(conversationId, messageIds)
      └─ if chat visible → ReadApi.mark(...)

TickStore / MessageRepository
  └─ merge statuses; never downgrade
```

### Pseudocode — cold start from notification

```dart
Future<void> onNotificationOpen(Map extras) async {
  final type = extras['type'];
  if (type == 'new_message') {
    final cid = extras['conversation_id']!;
    final mid = extras['message_id'];
    await ensureAuthAndSocket();
    await socket.sendVisibility(foreground: true, conversationId: cid);
    await syncConversation(cid); // direction=after from cursor
    await ackDelivered(cid, messageIdsFromSyncAnd(mid));
    navigateToChat(cid);
    // after messages rendered:
    await markRead(cid, visibleIncomingIds);
  }
}
```

### Pseudocode — lifecycle

```dart
void onAppPaused() {
  socket.sendVisibility(appState: 'background');
}

void onAppResumed() {
  socket.sendVisibility(
    appState: 'foreground',
    conversationId: currentChatId, // or clear
  );
  syncAllPending();
}
```

---

## 13. REST quick reference

| Method | Path | Body / notes |
|--------|------|----------------|
| POST | `/api/v1/devices` | `{ device_id, token, platform }` |
| GET | `/api/v1/devices` | list |
| DELETE | `/api/v1/devices/{device_id}` | logout |
| GET | `/api/v1/chat/conversations` | inbox |
| GET | `/api/v1/chat/conversations/{id}/messages` | `cursor`, `direction=after\|before\|latest` |
| POST | `/api/v1/chat/conversations/{id}/delivered` | `{ message_ids: [] }` |
| POST | `/api/v1/chat/conversations/{id}/read` | `{ message_ids: [] }` |

---

## 14. WebSocket event catalog (chat ticks focus)

### Client → server

| type | data |
|------|------|
| `message.send` (+ media variants) | conversation_id, content / media_id, … |
| `message.ack_delivered` | conversation_id, message_ids[] |
| `message.read` | conversation_id, message_ids[] |
| `client.visibility` | app_state, conversation_id?, clear_conversation? |

### Server → client

| type | data | Flutter action |
|------|------|----------------|
| `connection.ready` | sync paths | start catch-up |
| `message.sent` | message | sender: single tick |
| `message.new` | message + unread + cursor | insert; maybe read |
| `message.delivered` | conversation_id, message_id, delivered_at, user_id? | sender: double grey |
| `message.read` | conversation_id, message_ids, read_at, unread_count | sender: double blue |
| errors | code, message | show / retry |

---

## 15. Idempotency & multi-device

- Same `message_id` may arrive via history + `message.new` + push tap → **one** local row.
- Delivery ACK and read may be repeated → server no-ops safely.
- User may have multiple devices: first confirmation sets grey for sender; all devices should still sync.
- On `session_replaced` push/event: clear tokens, disconnect, force login.

---

## 16. Testing checklist (physical device)

| # | Test | Expect |
|---|------|--------|
| 1 | Both online, B in chat | Instant message; A: ✓ then ✓✓ then blue on read; no tray |
| 2 | B airplane mode, A sends | A: single ✓; B later sync → ACK → A ✓✓ |
| 3 | B minimize + visibility background, A sends | Tray; A ✓✓ when delivered; resume dedupe |
| 4 | B kill + net on, A sends | A single ✓ until B opens+ACK → ✓✓ |
| 5 | B kill + net off, A sends | No tray; A single ✓; later sync+ACK |
| 6 | Tap notification | Opens correct chat; ACK; read only after open |
| 7 | Group chat | Same tick rules per your membership receipts |
| 8 | Logout | DELETE device; no more pushes for that user on phone |

---

## 17. Do / Don’t summary for Cursor agents

### DO

- Send `client.visibility` on every lifecycle and chat route change.
- On every reconnect/cold start: sync with cursor → **delivered ACK** → **read** if chat visible.
- Upgrade ticks only via `message.sent` / `delivered` / `read` (or history status); never downgrade.
- Dedupe push vs socket by `message_id`.
- Prefer WS for sending messages.

### DON’T

- Mark read on notification receive alone.
- Assume push-accept = delivered for sender ticks.
- Skip delivery ACK after kill/offline sync.
- Show tray notifications while user is viewing that same chat.
- Invent new tick statuses or undocumented events.

---

## 18. Copy-paste constants

```dart
const kApiBase = 'https://iuqt.novainpk.com';

const kWsMessageSent = 'message.sent';
const kWsMessageNew = 'message.new';
const kWsMessageDelivered = 'message.delivered';
const kWsMessageAckDelivered = 'message.ack_delivered';
const kWsMessageRead = 'message.read';
const kWsClientVisibility = 'client.visibility';
const kWsConnectionReady = 'connection.ready';
```

---

**End of guide.** Implement in this order: (1) visibility, (2) socket + ticks, (3) sync + delivered ACK, (4) read, (5) notification open path, (6) scenario QA table above.
