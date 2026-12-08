# IUQT Calling API (LiveKit) — Flutter Guide

Human-readable reference for **every calling API** Flutter needs: private voice/video, group calls, mid-call invite (WhatsApp-style conference), mute/camera signaling, history, and WebSocket events.

**Base URL (production):** `https://iuqt.novainpk.com`  
**Base URL (local):** `http://127.0.0.1:8080`  
**Auth:** `Authorization: Bearer <access_token>` on all user call APIs  
**Chat WebSocket:** `wss://iuqt.novainpk.com/api/v1/chat/ws` (or `ws://127.0.0.1:8080/...`) — same Bearer or `?token=`

Related design notes: `docs/LIVEKIT_CALLING_PLAN.md`  
Postman: folder **Calls** in `postman.json`

---

## Contents

1. [Concepts Flutter must know](#1-concepts-flutter-must-know)
2. [Which API creates the LiveKit room?](#2-which-api-creates-the-livekit-room) ← **start here if confused**
3. [Shared response shapes](#3-shared-response-shapes)
4. [HTTP APIs (complete list)](#4-http-apis-complete-list)
5. [WebSocket call events](#5-websocket-call-events)
6. [FCM push (devices)](#6-fcm-push-devices)
7. [Caller vs Attendee playbook (API + sockets)](#7-caller-vs-attendee-playbook-api--sockets) ← **Flutter must follow this**
8. [Client checklist](#8-client-checklist)

---

## Flutter FAQ (read first)

| Question | Answer |
|----------|--------|
| Which API creates the LiveKit room? | **`POST /api/v1/calls`** (private) or **`POST /api/v1/calls/group`** (group). |
| Is there a separate “create room” API? | **No.** Room creation is **inside** those start-call APIs. Flutter never creates rooms. |
| Does Accept / Join create a room? | **No.** They only mint a token for the **already existing** room. |
| Does Flutter pick `room_name`? | **No.** Use exactly `response.livekit.room_name` (and `url` + `token`) from the API. |
| Mid-call invite new room? | **No.** Same room; invitee joins with `POST .../join`. |
| Where is caller + attendee + sockets written together? | **[§7 Caller vs Attendee playbook](#7-caller-vs-attendee-playbook-api--sockets)** — each step: API send/get + who gets which WS event. |

---

## 1. Concepts Flutter must know

| Concept | Values / meaning |
|--------|-------------------|
| Call `type` | `private` (1:1) · `group` (group chat call or mid-call conference) |
| Call `status` | `ringing` · `active` · `ended` |
| `media_mode` | `voice` · `video` |
| `call_scope` | `local` · `international` (classification only — **not blocked**) |
| Participant `status` | `ringing` · `joined` · `declined` · `left` · `missed` · `busy` |
| Participant `role` | `caller` / `callee` (private) · `host` / `member` (group) |
| LiveKit | Media plane only. **Backend creates the room** on start call; Flutter only `Room.connect(url, token)`. See [§2](#2-which-api-creates-the-livekit-room). |
| Who rings on group start | **All other active members**. Starter is already `joined` — **starter does not ring**. |
| Mid-call add (private) | Call stays **`private`** while invitee rings. Becomes **`group`** only when invitee **joins**. Decline/miss keeps original private call alive. |
| Leave vs end | **Private:** either party uses **end**. **Group with 3+ joined:** use **leave** (others continue). **Group with 2 joined:** leave **ends the whole call**. Creator/admin can **end** for everyone. |

**Rules**

- Private call: callee must be a **friend**.
- Group call: actor and invitees must be **active members** of that group conversation.
- Only **joined** participants get LiveKit tokens.
- On WS `connection.ready`, always call `GET /api/v1/calls/active` to restore UI.

---

## 2. Which API creates the LiveKit room?

### Short answer

**Backend creates the LiveKit room when you start a call.** Flutter does **not** call LiveKit Admin APIs and does **not** invent room names.

| Call type | API that **creates** the room | Room name pattern (server-generated) |
|-----------|-------------------------------|--------------------------------------|
| Private 1:1 | `POST /api/v1/calls` | `call_<call_id>` |
| Group | `POST /api/v1/calls/group` | `gcall_<call_id>` |

That is the **only** place rooms are created for normal app flows.

### What Flutter must do (step by step)

```
1. User taps Call / Video / Group call
2. Flutter calls ONE start API:
     - Private → POST /api/v1/calls
     - Group   → POST /api/v1/calls/group
3. Backend (on success 201):
     a. Creates call document in DB
     b. Creates LiveKit room (server-side CreateRoom)
     c. Mints a LiveKit JWT for the starter (already "joined")
     d. Returns { call, livekit: { url, token, room_name } }
4. Flutter connects LiveKit Flutter SDK:
     Room.connect(livekit.url, livekit.token)
     // room_name is already encoded in the token; do not create a room yourself
5. Callee / invitees later call Accept or Join → they get THEIR token for the SAME room
```

### What does **not** create a room

| API | What it does with LiveKit |
|-----|---------------------------|
| `POST /calls/{id}/accept` | Mints token → join **existing** private room |
| `POST /calls/{id}/join` | Mints token → join **existing** group / mid-call room |
| `POST /calls/{id}/participants` | Rings more people; **keeps same room** |
| `POST /calls/{id}/token` | Re-mints token for reconnect / media refresh |
| `POST /calls/{id}/media-mode` | Updates mode; may return refreshed token for **same** room |
| `GET /calls/active` | Returns existing `livekit` if you are already joined |
| `POST /livekit/webhook` | **Server only** — LiveKit → backend cleanup. Flutter never calls this. |

### Connect snippet (Flutter mental model)

```dart
// After POST /api/v1/calls  OR  POST /api/v1/calls/group  (201)
// OR after accept / join / token (200) when livekit is present

final livekit = response['livekit'];
if (livekit == null) {
  // e.g. busy private start — no media session
  return;
}

final room = Room();
await room.connect(
  livekit['url'] as String,    // e.g. wss://livekit.example.com
  livekit['token'] as String,  // JWT scoped to this room + your user id
);
// Optional: livekit['room_name'] is for UI/debug; token already targets that room
```

### Private vs group — who creates, who joins

**Private**

```
Caller:  POST /api/v1/calls          ← CREATES room + caller token
Callee:  POST /api/v1/calls/{id}/accept  ← joins SAME room (new token)
```

**Group**

```
Starter: POST /api/v1/calls/group    ← CREATES room + starter token (starter does not ring)
Others:  POST /api/v1/calls/{id}/join    ← join SAME room
```

**Mid-call invite (private → conference)**

```
A↔B already in room from POST /calls
A: POST /calls/{id}/participants { user_ids: [C] }  ← NO new room
C: POST /calls/{id}/join                            ← same room_name; on first accept call type → group
```

### If start returns error

- **502** / LiveKit unavailable → room was **not** created (or was rolled back). Do not connect. Retry start later.
- **200** private with `ended_reason: "busy"` → **no** `livekit` object. Do not connect.

---

## 3. Shared response shapes

### 3.1 `Call` object

```json
{
  "id": "674e00000000000000000001",
  "type": "private",
  "media_mode": "voice",
  "call_scope": "local",
  "status": "ringing",
  "ended_reason": "completed",
  "conversation_id": null,
  "created_by": "674a00000000000000000001",
  "participants": [
    {
      "user_id": "674a00000000000000000001",
      "role": "caller",
      "status": "joined",
      "home_country": "PK",
      "livekit_identity": "674a00000000000000000001",
      "username": "alice",
      "display_name": "Alice",
      "profile_image": "/api/v1/media/public/...",
      "invited_at": "2026-12-07T10:00:00Z",
      "joined_at": "2026-12-07T10:00:00Z",
      "left_at": null
    }
  ],
  "countries": ["PK"],
  "livekit_room_name": "call_...",
  "ringing_expires_at": "2026-12-07T10:00:45Z",
  "answered_at": null,
  "ended_at": null,
  "duration_seconds": null,
  "created_at": "2026-12-07T10:00:00Z",
  "updated_at": "2026-12-07T10:00:00Z"
}
```

`ended_reason` when ended: `declined` · `cancelled` · `missed` · `busy` · `completed` · `failed` · `disconnected`

### 3.2 `livekit` object (connect media)

Returned after **start / accept / join / token / active(joined)**.  
Flutter’s only media job: `Room.connect(url, token)`. Do not create rooms with LiveKit Admin SDK.

```json
{
  "url": "wss://your-livekit-host",
  "token": "<jwt>",
  "room_name": "call_..."
}
```

- `url` + `token` → pass to LiveKit Flutter SDK  
- `room_name` → already bound inside the JWT; useful for logs/UI only

### 3.3 `CallActionResponse` (most action endpoints)

```json
{
  "call": { "...": "Call object" },
  "livekit": { "url": "...", "token": "...", "room_name": "..." }
}
```

`livekit` is omitted when the actor is not joining media (e.g. busy-ended private start).

### 3.4 Error shape

```json
{ "error": "human readable message" }
```

Common statuses: `400` invalid · `401` unauthorized · `403` forbidden / not friends / not member · `404` not found · `409` conflict / busy · `502` LiveKit unavailable · `500` server error

---

## 4. HTTP APIs (complete list)

---

### API 1 — Start private call (1:1) — **CREATES LiveKit room**

**Endpoint:** `POST /api/v1/calls`  
**Auth:** Bearer  
**Room:** Backend creates LiveKit room `call_<call_id>` on success. This is the create-room step for private calls.

**Payload**

```json
{
  "callee_id": "<user ObjectId>",
  "media_mode": "voice",
  "client_request_id": "optional-uuid-for-idempotency"
}
```

- `media_mode`: `"voice"` or `"video"`
- `client_request_id`: optional; same caller + id returns the same call (retry-safe)

**Response**

- **201** when LiveKit room created:

```json
{
  "call": { "type": "private", "status": "ringing", "livekit_room_name": "call_...", "...": "..." },
  "livekit": { "url": "wss://...", "token": "<jwt>", "room_name": "call_..." }
}
```

- **200** if callee is busy (call stored as ended/`busy`, **no** room / **no** `livekit`):

```json
{
  "call": { "status": "ended", "ended_reason": "busy", "...": "..." }
}
```

**How it behaves**

1. Caller must be friends with callee; cannot call self.
2. Backend creates DB call + **creates LiveKit room** + mints caller token.
3. Caller becomes participant `caller` / `joined`; callee `callee` / `ringing`.
4. Call status = `ringing`.
5. Caller gets LiveKit credentials immediately → Flutter `Room.connect(url, token)`.
6. Callee gets WS `call.incoming` + FCM `incoming_call` (if devices registered).
7. Caller gets WS `call.ringing`.
8. If callee busy → no room for media; call ends with `busy`; caller gets `call.busy`.

**Flutter:** After 201, connect LiveKit with returned `livekit` and show outgoing UI. Do **not** call any other create-room API. Listen for accept/decline/miss/cancel.

---

### API 2 — Start group call — **CREATES LiveKit room**

**Endpoint:** `POST /api/v1/calls/group`  
**Auth:** Bearer  
**Room:** Backend creates LiveKit room `gcall_<call_id>` on success. This is the create-room step for group calls.

**Payload**

```json
{
  "conversation_id": "<group conversation ObjectId>",
  "media_mode": "video",
  "invitee_ids": [],
  "client_request_id": "optional-uuid"
}
```

- Empty / omitted `invitee_ids` → **all other active group members** (broadcast)
- Non-empty → **only those members ring** (must be active members; must not include yourself). Unselected members are not participants and do not get `call.incoming`.

**Response — 201**

```json
{
  "call": {
    "type": "group",
    "status": "active",
    "conversation_id": "...",
    "livekit_room_name": "gcall_...",
    "participants": [
      { "role": "host", "status": "joined", "...": "..." },
      { "role": "member", "status": "ringing", "...": "..." }
    ]
  },
  "livekit": { "url": "wss://...", "token": "<jwt>", "room_name": "gcall_..." }
}
```

**How it behaves**

1. You must be an active member of the group.
2. Backend creates DB call + **creates LiveKit room** + mints starter token.
3. **You (starter) are joined immediately** — you do **not** ring.
4. Invitees ring (`call.incoming` + push). Busy invitees are marked `busy` (no ring).
5. Call status starts as **`active`** (host already in).
6. Invitees must **`POST .../join`** (not accept) — they join this **same** room.

**Flutter:** Connect LiveKit as host with returned `livekit`. Show “ringing others” in participant roster. Do not show incoming banner to yourself.

---

### API 3 — Get active call (restore after reconnect)

**Endpoint:** `GET /api/v1/calls/active`  
**Auth:** Bearer  
**Payload:** none

**Response — 200**

No active call:

```json
{ "call": null, "livekit": null }
```

Ringing invite (you are ringing):

```json
{
  "call": { "status": "ringing|active", "participants": ["... your status ringing ..."] },
  "livekit": null
}
```

Already joined:

```json
{
  "call": { "...": "..." },
  "livekit": { "url": "...", "token": "...", "room_name": "..." }
}
```

**How it behaves**

- Returns your current ringing/active call if any.
- LiveKit credentials only if **your** participant status is `joined`.
- Call this on every WS `connection.ready` and app resume.

---

### API 4 — Get call by id

**Endpoint:** `GET /api/v1/calls/{call_id}`  
**Auth:** Bearer  
**Payload:** none

**Response — 200:** full `Call` object (not wrapped)

**How it behaves**

- Only participants of that call can read it.
- Use to refresh roster / statuses.

---

### API 5 — Call history

**Endpoint:** `GET /api/v1/calls/history?filter=&limit=&offset=`  
**Auth:** Bearer  
**Payload:** none (query params)

| Query | Meaning |
|-------|---------|
| `filter` | optional: `missed` · `incoming` · `outgoing` · `group` · empty = all |
| `limit` | page size (default server-side) |
| `offset` | pagination offset |

**Response — 200**

```json
{
  "items": [ { "...Call..." } ],
  "limit": 20,
  "offset": 0,
  "total": 42
}
```

**How it behaves**

- Lists calls you participated in, newest first (server order).
- Use for Calls tab UI.

---

### API 6 — Accept private call — **does NOT create room** (joins existing)

**Endpoint:** `POST /api/v1/calls/{call_id}/accept`  
**Auth:** Bearer  
**Payload:** none (empty body)  
**Room:** Uses the room already created by `POST /api/v1/calls`. Returns a new token for that `room_name`.

**Response — 200:** `CallActionResponse` with `livekit`

**How it behaves**

1. Only for **`type=private`** while call `status=ringing`.
2. Only the **callee** can accept.
3. Call → `active`; callee → `joined`.
4. Emits `call.accepted` + `call.started`.
5. Returns LiveKit token — connect immediately.

**Flutter:** Use for classic 1:1 incoming. For mid-call invites / group, use **Join** instead.

---

### API 7 — Join group / mid-call invite — **does NOT create room** (joins existing)

**Endpoint:** `POST /api/v1/calls/{call_id}/join`  
**Auth:** Bearer  
**Payload:** none  
**Room:** Same room created earlier by `POST /calls/group` or by the original private `POST /calls`. No new CreateRoom.

**Response — 200:** `CallActionResponse` with `livekit`

**How it behaves**

1. Use when:
   - Group call invite (`type=group`), or
   - Mid-call invite on an **active private** call (`mid_call_invite: true` on incoming event).
2. Your status must be `ringing` (or `busy` in some edge paths); already `joined` remints token.
3. You become `joined` and get a token for the **existing** `room_name`.
4. **If call was private and active:** first mid-call join **converts `type` → `group`** (same LiveKit room). Emits `call.participant_joined` (+ `call.updated` with `converted: true`).
5. One person’s decline/join does not end the call for others (group / active private mid-invite).

**Flutter:** Incoming banner: if `type == group` OR `mid_call_invite == true` OR `status == active` → call **Join**, else **Accept**. Then `Room.connect(livekit.url, livekit.token)`.

---

### API 8 — Add participants (mid-call invite)

**Endpoint:** `POST /api/v1/calls/{call_id}/participants`  
**Auth:** Bearer

**Payload**

```json
{
  "user_ids": ["<friendOrMemberObjectId>", "..."]
}
```

**Response — 200:** updated `Call` object (not wrapped in `{ call, livekit }`)

**How it behaves**

1. Call must be **`active`**. Actor must be **joined**.
2. **Private active call:** invitees added as `ringing`; call stays **`private`** until someone joins (`pending_conference`).
3. **Group with conversation:** invitees must be active group members.
4. **Ad-hoc conference (no conversation):** invitees must be **friends**.
5. Busy invitees → status `busy` (no incoming).
6. Emits `call.updated`, `call.participant_invited` to joined peers; `call.incoming` + push to ringable invitees.
7. Idempotent if already `joined`/`ringing`.

**Flutter:** Only show “Add person” when you are joined on an active call. After invite, refresh roster from WS/`call` in events.

---

### API 9 — Decline

**Endpoint:** `POST /api/v1/calls/{call_id}/decline`  
**Auth:** Bearer  
**Payload:** none

**Response — 200:** updated `Call`

**How it behaves**

| Situation | Result |
|-----------|--------|
| Private call still **`ringing`** (classic 1:1) | Whole call **ends** (`ended_reason=declined`). Emits `call.declined` + `call.ended`. |
| Group invite, or mid-call invite on **active** private | Only you → `declined`. Call stays up for others. Emits `call.participant_declined` (includes full `call`). |

**Flutter:** Clear incoming UI. If you were in an active call UI as someone else, update roster from event.

---

### API 10 — Cancel (starter)

**Endpoint:** `POST /api/v1/calls/{call_id}/cancel`  
**Auth:** Bearer  
**Payload:** none

**Response — 200:** ended `Call`

**How it behaves**

1. Only **`created_by`** (starter).
2. Private: only while `ringing`.
3. Group: only if no other member has joined yet (else use **end**).
4. Ends call (`cancelled`); emits `call.cancelled` + `call.ended`.

**Flutter:** Outgoing private cancel button while ringing.

---

### API 11 — Leave (group / conference)

**Endpoint:** `POST /api/v1/calls/{call_id}/leave`  
**Auth:** Bearer  
**Payload:** none

**Response — 200:** updated or ended `Call`

**How it behaves**

1. Only **`type=group`**. You must be `joined`. (Private uses **end**.)
2. You → `left`; removed from LiveKit room.
3. **If ≥ 2 joined remain:** call stays `active`. Emits `call.participant_left` (+ `call`).
4. **If leaving would leave 0 or 1 joined:** **whole call ends** for everyone (`completed`). Emits left + `call.ended`. Ringing invitees become `missed`.

**Flutter UX**

- Joined count **> 2:** show **Leave** (and optional **End for all** for host).
- Joined count **≤ 2:** show **End** → call leave (ends both sides).

---

### API 12 — End call

**Endpoint:** `POST /api/v1/calls/{call_id}/end`  
**Auth:** Bearer  
**Payload:** none

**Response — 200:** ended `Call`

**How it behaves**

1. Call must be **`active`** (not ringing — use cancel/decline while ringing).
2. **Private:** either joined party can end → ends for both.
3. **Group:** starter, or group conversation **admin**, can end for all.
4. Joined → `left`; ringing → `missed`. Emits `call.ended`.

**Flutter:** Private hang-up; group “End for all”.

---

### API 13 — Refresh LiveKit token

**Endpoint:** `POST /api/v1/calls/{call_id}/token`  
**Auth:** Bearer  
**Payload:** none

**Response — 200:** `CallActionResponse` with new `livekit`

**How it behaves**

- You must be **joined** on a live call.
- Remints JWT; emits `call.participant_reconnected` to others.
- Use after network drop / app resume / after voice→video upgrade when peers need new publish rights.

---

### API 14 — Change media mode (voice ↔ video)

**Endpoint:** `POST /api/v1/calls/{call_id}/media-mode`  
**Auth:** Bearer

**Payload**

```json
{ "media_mode": "video" }
```

**Response — 200:** `CallActionResponse` (often with refreshed `livekit`)

**How it behaves**

1. Active call; joined actor.
2. Updates call `media_mode`.
3. Emits `call.media_mode_changed` with `refresh_token: true`.
4. **Peers should remint token** (`POST .../token`) before publishing camera.

**Flutter:** Turning camera on from a voice call → call this first, then enable camera with new token/room session.

---

### API 15 — Signal mute / camera UI state

**Endpoint:** `POST /api/v1/calls/{call_id}/signal`  
**Auth:** Bearer

**Payload** (send either or both)

```json
{
  "muted": true,
  "camera_on": false
}
```

**Response — 200**

```json
{ "status": "ok" }
```

**How it behaves**

1. Only **joined** participants.
2. Does **not** mute LiveKit tracks server-side — you mute locally in SDK, then signal for UI sync.
3. Emits `call.mute_changed` / `call.camera_changed` to **other** participants:

```json
{ "call_id": "...", "user_id": "...", "muted": true }
```

```json
{ "call_id": "...", "user_id": "...", "camera_on": false }
```

**Flutter:** Keep a map `userId → muted` for the People roster (WhatsApp-style).

---

### API 16 — LiveKit webhook (server only — not for Flutter)

**Endpoint:** `POST /api/v1/livekit/webhook`  
**Auth:** LiveKit signature (no user JWT)

**How it behaves**

- Configured in LiveKit Cloud → your public HTTPS URL.
- Handles disconnect / room finished for cleanup.
- Flutter does **not** call this.

---

## 5. WebSocket call events

Connect chat WS with access token. Envelope:

```json
{ "type": "<event>", "data": { } }
```

### Events Flutter should handle

| Event | When | Typical data |
|-------|------|----------------|
| `call.incoming` | You are being rung | `call_id`, `type`, `status`, `mid_call_invite`, `media_mode`, `call_scope`, `conversation_id?`, `ringing_expires_at`, `caller{user_id,username,display_name,profile_image}` |
| `call.ringing` | Outgoing private is ringing | `call_id`, `status`, `type`, `media_mode` |
| `call.accepted` | Private callee accepted | call summary / payload |
| `call.started` | Call became active / group started | call summary |
| `call.declined` | Classic private decline (ends call) | call summary |
| `call.cancelled` | Starter cancelled | call summary |
| `call.busy` | Callee busy | call summary |
| `call.missed` | Ring timeout | call summary |
| `call.ended` | Terminal — clear call UI | call summary |
| `call.updated` | Roster/type changed | `call`, `converted?`, `pending_conference?` |
| `call.participant_invited` | Someone added mid-call | `call`, `invited_by`, `invitee_user_ids` |
| `call.participant_joined` | Invitee joined | `call`, `user_id`, `converted?` |
| `call.participant_declined` | Invitee declined (call continues) | `call`, `user_id` |
| `call.participant_left` | Member left | `call`, `user_id` |
| `call.participant_disconnected` | LiveKit disconnect notify | `call_id`, `user_id` |
| `call.participant_reconnected` | Token refresh | `call_id`, `user_id` |
| `call.mute_changed` | Peer mute UI | `call_id`, `user_id`, `muted` |
| `call.camera_changed` | Peer camera UI | `call_id`, `user_id`, `camera_on` |
| `call.media_mode_changed` | Voice/video switch | `call_id`, `media_mode`, `user_id`, `refresh_token` |

**Incoming mid-call invite extras**

```json
{
  "type": "call.incoming",
  "data": {
    "call_id": "...",
    "type": "private",
    "status": "active",
    "mid_call_invite": true,
    "media_mode": "voice",
    "caller": { "...": "..." }
  }
}
```

→ Flutter must **Join**, not Accept.

---

## 6. FCM push (devices)

Register devices so missed/incoming calls notify when app is backgrounded:

| Method | Path | Body |
|--------|------|------|
| POST | `/api/v1/devices` | `{ "device_id", "token", "platform": "ios\|android" }` |
| GET | `/api/v1/devices` | — |
| DELETE | `/api/v1/devices/{device_id}` | — |

Push data (high priority, data-only) types include: `incoming_call`, `call_ended`, `call_missed`, `call_cancelled`, etc. Fields typically include `call_id`, `media_mode`, `call_type`, `caller_id`, `caller_name`, `conversation_id?`, `ringing_expires_at`.

---

## 7. Caller vs Attendee playbook (API + sockets)

Read this section like a script. Every step shows:

1. **Who** acts (Caller / Attendee)
2. **API** they call (method + path + body)
3. **HTTP response** they get
4. **Socket** the **other side** receives

Both sides must already have: logged-in `access_token` + connected chat WebSocket `wss://…/api/v1/chat/ws`.

WS envelope always looks like:

```json
{ "type": "call.incoming", "data": { } }
```

---

### 7.1 Private call — Accept flow (A calls B, B answers)

#### Step 1 — CALLER starts call (creates LiveKit room)

| | Caller (A) | Attendee (B) |
|--|------------|--------------|
| **Action** | User taps Call / Video | Waiting |
| **API** | `POST /api/v1/calls` | — |
| **Send** | `{ "callee_id": "<B_user_id>", "media_mode": "voice" }` (`video` also OK) | — |
| **HTTP get** | `201` → `{ "call": {...}, "livekit": { "url", "token", "room_name" } }` | — |
| **Flutter does** | `Room.connect(livekit.url, livekit.token)` + show outgoing UI | — |
| **Socket gets** | `call.ringing` (confirmation to A) | **`call.incoming`** (+ FCM `incoming_call` if background) |

**`call.incoming` data B must use**

```json
{
  "call_id": "...",
  "type": "private",
  "status": "ringing",
  "media_mode": "voice",
  "mid_call_invite": false,
  "ringing_expires_at": "...",
  "caller": {
    "user_id": "...",
    "username": "...",
    "display_name": "...",
    "profile_image": "..."
  }
}
```

B shows incoming call UI from this socket (not from HTTP).

#### Step 2 — ATTENDEE accepts

| | Attendee (B) | Caller (A) |
|--|--------------|------------|
| **Action** | User taps Accept | Waiting / ringing UI |
| **API** | `POST /api/v1/calls/{call_id}/accept` | — |
| **Send** | empty body | — |
| **HTTP get** | `200` → `{ "call": {...}, "livekit": { "url", "token", "room_name" } }` | — |
| **Flutter does** | `Room.connect(url, token)` (same room as A) | stay connected |
| **Socket gets** | (same events; ignore or refresh UI) | **`call.accepted`** then **`call.started`** |

A on `call.accepted` / `call.started` → switch outgoing UI to connected / in-call UI.

#### Step 3 — Either side ends

| | Actor (A or B) | Other side |
|--|----------------|------------|
| **API** | `POST /api/v1/calls/{call_id}/end` | — |
| **Send** | empty | — |
| **HTTP get** | `200` → updated `call` (ended) | — |
| **Socket gets** | `call.ended` | **`call.ended`** |

Both clear call UI on `call.ended`.

---

### 7.2 Private call — Decline / Cancel / Busy / Missed

#### B declines while ringing

| | Attendee (B) | Caller (A) |
|--|--------------|------------|
| **API** | `POST /api/v1/calls/{call_id}/decline` | — |
| **Send** | empty | — |
| **HTTP get** | `200` → ended call | — |
| **Socket** | `call.declined` + `call.ended` | **`call.declined`** + **`call.ended`** |

Whole private call ends.

#### A cancels while ringing

| | Caller (A) | Attendee (B) |
|--|------------|--------------|
| **API** | `POST /api/v1/calls/{call_id}/cancel` | — |
| **Send** | empty | — |
| **HTTP get** | `200` → ended call | — |
| **Socket** | `call.cancelled` + `call.ended` | **`call.cancelled`** + **`call.ended`** |

#### B is busy when A starts

| | Caller (A) | Attendee (B) |
|--|------------|--------------|
| **API** | same `POST /api/v1/calls` | — |
| **HTTP get** | `200` → `{ "call": { "status":"ended", "ended_reason":"busy" } }` **no livekit** | — |
| **Socket** | **`call.busy`** | (no incoming ring in normal busy path) |

Do not connect LiveKit.

#### Ring timeout (nobody answers)

Server marks missed:

| Caller (A) socket | Attendee (B) socket |
|-------------------|---------------------|
| `call.missed` + usually `call.ended` | `call.missed` + usually `call.ended` |

---

### 7.3 Group call — Starter + members join

#### Step 1 — STARTER starts group call (creates LiveKit room)

| | Starter (host) | Other members |
|--|----------------|---------------|
| **API** | `POST /api/v1/calls/group` | — |
| **Send** | `{ "conversation_id": "<group_id>", "media_mode": "video" }` | — |
| **HTTP get** | `201` → `{ call, livekit }` | — |
| **Flutter does** | `Room.connect(url, token)` — host does **NOT** ring | — |
| **Socket** | `call.started` (to starter) | each other gets **`call.incoming`** (+ FCM) |

Starter is already `joined`. Others are `ringing`.

#### Step 2 — MEMBER joins (not accept)

| | Member | Starter + already joined |
|--|--------|---------------------------|
| **API** | `POST /api/v1/calls/{call_id}/join` | — |
| **Send** | empty | — |
| **HTTP get** | `200` → `{ call, livekit }` | — |
| **Flutter does** | `Room.connect(url, token)` | stay in room |
| **Socket** | — | **`call.participant_joined`** (data includes `call`, `user_id`) |

Incoming rule for members: if `type == "group"` → use **Join**, never Accept.

#### Leave / End (group)

| Action | API | Who gets what socket |
|--------|-----|----------------------|
| Member leaves, **3+** still joined | `POST .../leave` | others → `call.participant_left` (call continues) |
| Someone leaves, **only 2** were joined | `POST .../leave` | everyone → `call.participant_left` + **`call.ended`** |
| Host/admin ends for all | `POST .../end` | everyone → **`call.ended`** |

---

### 7.4 Mid-call invite (A↔B private active, A adds C)

#### Step 1 — CALLER/joined user invites C

| | Inviter (A) | Already in call (B) | Invitee (C) |
|--|-------------|---------------------|-------------|
| **API** | `POST /api/v1/calls/{call_id}/participants` | — | — |
| **Send** | `{ "user_ids": ["<C_user_id>"] }` | — | — |
| **HTTP get** | `200` → updated `call` (still `type: private`, C `ringing`) | — | — |
| **Socket** | `call.updated` / may see invite events | **`call.updated`** + **`call.participant_invited`** | **`call.incoming`** with `mid_call_invite: true`, `status: "active"` |

C must call **Join** (not Accept).

#### Step 2a — C joins

| | C | A and B |
|--|---|---------|
| **API** | `POST /api/v1/calls/{call_id}/join` | — |
| **HTTP get** | `{ call, livekit }` → connect LiveKit | — |
| **Socket** | — | **`call.participant_joined`** (+ often **`call.updated`** with `converted: true`) |

Call `type` becomes `group`. **Same** LiveKit room.

#### Step 2b — C declines

| | C | A and B |
|--|---|---------|
| **API** | `POST /api/v1/calls/{call_id}/decline` | — |
| **Socket** | — | **`call.participant_declined`** (call stays private A↔B, does **not** end) |

---

### 7.5 Mute / camera / media-mode

| Actor does | API | Send | Other side socket |
|------------|-----|------|-------------------|
| Mute/unmute mic (also mute in LiveKit SDK) | `POST /calls/{id}/signal` | `{ "muted": true }` | **`call.mute_changed`** `{ call_id, user_id, muted }` |
| Camera on/off (also in LiveKit SDK) | `POST /calls/{id}/signal` | `{ "camera_on": true }` | **`call.camera_changed`** `{ call_id, user_id, camera_on }` |
| Voice → video | `POST /calls/{id}/media-mode` | `{ "media_mode": "video" }` | **`call.media_mode_changed`** (`refresh_token: true`) → peers may `POST .../token` then enable camera |

---

### 7.6 Reconnect / app resume

| Side | What to do |
|------|------------|
| Any | On WS `connection.ready` → `GET /api/v1/calls/active` |
| If HTTP returns `livekit` | You are joined → `Room.connect(url, token)` again |
| If call exists but you are `ringing` | Show incoming / outgoing UI (no LiveKit yet) |
| If `{ call: null }` | Clear call UI |

---

### 7.7 Quick map — action → other side’s socket

| Someone does this API | Other side listens for |
|-----------------------|------------------------|
| `POST /calls` (private start) | Attendee: `call.incoming` · Caller also gets `call.ringing` |
| `POST /calls/group` | Members: `call.incoming` · Starter: `call.started` |
| `POST .../accept` | Caller (+ participants): `call.accepted`, `call.started` |
| `POST .../join` | Others: `call.participant_joined` (+ `call.updated` if mid-call convert) |
| `POST .../participants` | Joined: `call.updated`, `call.participant_invited` · Invitee: `call.incoming` |
| `POST .../decline` (private ringing) | Other: `call.declined`, `call.ended` |
| `POST .../decline` (group / mid-call) | Others: `call.participant_declined` |
| `POST .../cancel` | Other: `call.cancelled`, `call.ended` |
| `POST .../leave` | Others: `call.participant_left` (and `call.ended` if ≤1 joined left) |
| `POST .../end` | Everyone: `call.ended` |
| `POST .../signal` | Others: `call.mute_changed` / `call.camera_changed` |
| `POST .../media-mode` | Everyone: `call.media_mode_changed` |
| Server timeout | `call.missed` (+ often `call.ended`) |
| Callee busy on start | Caller: `call.busy` |

---

## 8. Client checklist

- [ ] **Room:** only start APIs create rooms (`POST /calls`, `POST /calls/group`) — never create rooms in Flutter  
- [ ] Connect LiveKit only with server `livekit.url` + `livekit.token`; never invent `room_name`  
- [ ] Register FCM device token after login  
- [ ] Keep chat WebSocket connected while app is usable for calls  
- [ ] On `connection.ready` → `GET /calls/active`  
- [ ] Private **accept** vs group/mid-call **join** (both join existing room)  
- [ ] Participant roster from `call.participants` + mute map from signals  
- [ ] Leave vs End rules based on joined count / call type  
- [ ] After `media_mode` change, remint token for peers  
- [ ] Clear UI on `call.ended` / `call.cancelled` / `call.missed` / `call.busy`  
- [ ] History: `GET /calls/history` for Calls tab  
- [ ] Profile images on participants may be relative paths — prefix API base URL 

---

## Quick endpoint index

| # | Method | Path | Creates LiveKit room? |
|---|--------|------|------------------------|
| 1 | POST | `/api/v1/calls` | **Yes** (`call_<id>`) |
| 2 | POST | `/api/v1/calls/group` | **Yes** (`gcall_<id>`) |
| 3 | GET | `/api/v1/calls/active` | No (returns existing token if joined) |
| 4 | GET | `/api/v1/calls/{call_id}` | No |
| 5 | GET | `/api/v1/calls/history` | No |
| 6 | POST | `/api/v1/calls/{call_id}/accept` | No — join existing room |
| 7 | POST | `/api/v1/calls/{call_id}/join` | No — join existing room |
| 8 | POST | `/api/v1/calls/{call_id}/participants` | No — same room |
| 9 | POST | `/api/v1/calls/{call_id}/decline` | No |
| 10 | POST | `/api/v1/calls/{call_id}/cancel` | No |
| 11 | POST | `/api/v1/calls/{call_id}/leave` | No |
| 12 | POST | `/api/v1/calls/{call_id}/end` | No (ends call / room cleanup server-side) |
| 13 | POST | `/api/v1/calls/{call_id}/token` | No — remint for same room |
| 14 | POST | `/api/v1/calls/{call_id}/media-mode` | No — same room |
| 15 | POST | `/api/v1/calls/{call_id}/signal` | No |
| 16 | POST | `/api/v1/livekit/webhook` (server only) | No — Flutter never calls |

Device helpers: `POST/GET/DELETE /api/v1/devices` (for call push).
