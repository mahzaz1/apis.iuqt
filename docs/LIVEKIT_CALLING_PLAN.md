# IUQT LiveKit Voice & Video Calling — Complete Implementation Plan

**Status:** Approved and implemented in the Go backend (see `internal/modules/live`, `internal/modules/devices`). Use this document as the specification; APIs are documented in `API_DOCUMENTATION.md` §13–14.

**Related docs:** [`PROJECT_CONTEXT.md`](./PROJECT_CONTEXT.md) §10 · [`API_DOCUMENTATION.md`](./API_DOCUMENTATION.md) · [`FLUTTER_IMPLEMENTATION_GUIDE.md`](./FLUTTER_IMPLEMENTATION_GUIDE.md)

---

## Legend

| Label | Meaning |
|-------|---------|
| **Confirmed** | Explicit product decision or already true in the codebase |
| **Proposed** | Technical choice locked for implementation unless review changes it |
| **Assumption** | Reasonable default; change only if product corrects it |
| **Missing today** | Not in the codebase yet — must be built |
| **Future** | Extensibility only; do not implement now |

---

## Locked product decisions (Confirmed)

1. **International calls are allowed for everyone** the same as local calls. **No** country unlock, payment, or subscription restrictions.
2. Users may call **friends** in any country (1:1) and participate in **group** calls with active members from any countries.
3. Still **classify and store** `call_scope` = `local` | `international` from participant `home_country` values (history + future routing). Both types use the **same** LiveKit Cloud project and credentials **now**.
4. **Group defaults:**
   - On start: invite **all other active group members** (optional `invitee_ids` subset allowed).
   - Any **joined** participant may leave themselves.
   - **Call starter or any active group admin** may end the call for everyone.
   - Creator leaving does **not** end the call if others remain.
   - When the **last joined** participant leaves, the call ends.
5. One ringing/active call per user at a time → others get **busy**.
6. HTTP for call control; WebSocket for real-time events; **FCM** for background / closed-app incoming calls.
7. Single Singapore Go process + one MongoDB + Redis presence. **No NATS** in this implementation.
8. LiveKit API key/secret stay on the Go backend only — never in Flutter or Postman.

---

## 1. Existing architecture discovered

### 1.1 Project structure (Confirmed)

| Path | Role |
|------|------|
| `cmd/api/main.go` | Wires config → Mongo → Redis presence → modules → HTTP |
| `internal/config` | Env-based config including LiveKit + FCM fields |
| `internal/modules/auth` | Users, OTP, JWT, sessions |
| `internal/modules/users` | Profile + search |
| `internal/modules/friends` | Friend requests + friendships |
| `internal/modules/chat` | Private + group chat HTTP + WS mount |
| `internal/modules/media` | Local media upload/download |
| `internal/modules/live` | Calling lifecycle, LiveKit client, FCM notify, ring sweeper |
| `internal/modules/devices` | FCM device token registration |
| `internal/modules/regions` | Dialing code → `home_country` / `home_region` |
| `internal/websocket` | Hub, client, envelopes, auth, presence fanout + `call.*` |
| `internal/presence` | Redis connection presence |
| `internal/middleware` | CORS + `RequireAccess` Bearer JWT |
| `internal/messaging` | NATS stub — **not wired**; do not use for calling v1 |
| `internal/workers` | Stub (ring sweeper runs in `live` package) |

**Pattern:** handler → service → repository → Mongo; `EnsureIndexes` at startup; typed `Err*` mapped to HTTP status; WS envelope `{ type, data?, error? }`; hub `SendToUser` (local process only).

### 1.2 Authentication (Confirmed)

- HTTP: `Authorization: Bearer <access_token>` via `middleware.RequireAccess`.
- WebSocket `GET /api/v1/chat/ws`: Bearer **or** `?token=`.
- Claims: `uid` (ObjectID hex), `home_region`.
- Actor identity always from token, never from client “from” fields.

### 1.3 Users / country / region (Confirmed)

- `users.home_country` (e.g. `PK`, `CN`) from phone country code at registration.
- `users.home_region` (e.g. `sg`) = backend affinity — **not** LiveKit media region.
- **Local call:** all relevant participants share the same `home_country`.
- **International call:** any differing `home_country`.

### 1.4 Friendship & chat gates (Confirmed)

- Private messaging requires active friendship; after unfriend, history stays, `can_message=false`.
- Groups: active membership (`left_at` unset); roles `admin` / `member`; max 50; soft-leave keeps thread visible.
- **Missing today:** block/unblock; country unlock/payment (and **not required** for calling per locked decision).

### 1.5 WebSocket & presence (Confirmed)

- Events today: messages, receipts, presence, group updates.
- Hub is in-memory per process; Redis tracks online across instances but **cannot** push WS bytes to other processes.
- Offline sync for chat: `connection.ready` + HTTP history cursor — same idea for calls via `GET /calls/active` + history.

### 1.6 Infra today (Confirmed)

One SG Go API · one MongoDB · Redis presence · one LiveKit Cloud project (`LIVEKIT_URL`, `LIVEKIT_API_KEY`, `LIVEKIT_API_SECRET`) · Firebase Admin FCM when `FCM_CREDENTIALS_FILE` + `FCM_PROJECT_ID` are set (otherwise `LoggingPush`).

### 1.7 Implementation status (backend)

**Shipped:** call APIs, Mongo models/indexes, LiveKit rooms/tokens/webhooks, `call.*` WS events, device tokens, Firebase Admin FCM sender (credential-gated), ring timeout sweeper, call history, active-call restore with token when joined.

**Still needs real credentials / devices to verify end-to-end:** LiveKit Cloud media path, Firebase project + service account on server, Flutter CallKit/FCM UI.

---

## 2. Proposed calling architecture

```mermaid
flowchart TB
  subgraph clients [Clients]
    Flutter[Flutter_App]
  end
  subgraph iuqt [IUQT_Go_Backend]
    HTTP[Call_HTTP_APIs]
    WS[WebSocket_Hub]
    CallSvc[live_CallService]
    LKWrap[LiveKit_Server_SDK]
    FCM[FCM_Notifier]
    Mongo[(MongoDB_calls)]
    Redis[(Redis_presence_busy)]
  end
  subgraph media [LiveKit_Cloud]
    Room[SFU_Room]
  end
  Flutter -->|JWT_REST| HTTP
  Flutter -->|JWT_WS_call_events| WS
  Flutter -->|media_tracks| Room
  HTTP --> CallSvc
  CallSvc --> Mongo
  CallSvc --> LKWrap
  CallSvc --> WS
  CallSvc --> FCM
  CallSvc --> Redis
  LKWrap --> Room
  Room -->|webhooks| HTTP
  FCM -->|push| Flutter
```

| Layer | Responsibility |
|-------|----------------|
| Go backend | AuthN/AuthZ, lifecycle, scope classification, tokens, webhooks, WS + FCM signaling, history |
| LiveKit Cloud | Audio/video media |
| Flutter | UI, LiveKit SDK connect, mic/camera tracks, CallKit/FCM display |
| MongoDB | Authoritative call state |
| Redis | Presence + optional busy cache (Mongo wins if Redis down) |

**Proposed module layout:**

```text
internal/modules/live/
  model/
  repository/
  service/
  handler/
  livekit/          # RoomService + AccessToken
  notify/           # WS + FCM fanout interface

internal/modules/devices/   # FCM token registration (shared)
  model/ repository/ service/ handler/
```

---

## 3. Features covered

### A–D. One-to-one & group voice/video

Full lifecycle: start → ring → accept/decline/cancel → LiveKit connect → mute/camera (client) → busy/missed → disconnect/reconnect → end → history. Group: per-participant states; one decline does **not** end call for others.

### E. WebSocket events

All `call.*` events listed in §6.

### F. FCM background notifications

Device token APIs + incoming/cancel push; Flutter owns OS UI / CallKit.

### G. Network recovery

Mongo authority; token refresh; active-call sync; webhook reconciliation; ring timeout sweeper.

### H. Security

JWT on all user APIs; friendship/membership; short-lived room-scoped LiveKit tokens; webhook verification; rate limits.

### I. Local / international

Classify from `home_country`; store `call_scope`; **no unlock rejection**; same LiveKit config; `livekit_config_id` reserved for Future multi-config.

### J. Call history

Persistent Mongo records + paginated personal history (missed/in/out/group).

### K. LiveKit

Go: create/delete room, mint tokens, remove participant, webhooks. Flutter: connect, publish/subscribe tracks, mute/camera.

---

## 4. Call state machines

### 4.1 One-to-one call (Proposed)

```mermaid
stateDiagram-v2
  [*] --> ringing: start
  ringing --> active: accept
  ringing --> ended: decline
  ringing --> ended: cancel
  ringing --> ended: timeout_missed
  ringing --> ended: busy
  active --> ended: end
  active --> ended: disconnect_grace
  ended --> [*]
```

| From | Event | To | `ended_reason` | Who |
|------|-------|-----|----------------|-----|
| — | `POST /calls` | `ringing` | — | Caller (friend) |
| `ringing` | accept | `active` | — | Callee only (atomic) |
| `ringing` | decline | `ended` | `declined` | Callee |
| `ringing` | cancel | `ended` | `cancelled` | Caller |
| `ringing` | ring timeout | `ended` | `missed` | Server |
| `ringing` | callee busy at create | `ended` | `busy` | Server |
| `active` | end | `ended` | `completed` | Either participant |
| `active` | both gone / grace | `ended` | `disconnected` | Server / webhook |

**Race:** accept/decline/cancel use conditional Mongo updates (`status=ringing` + version/expected state). First writer wins; others get **409**.

**Duration:** `duration_seconds = ended_at - answered_at` only if answered.

### 4.2 Group call (Proposed)

```mermaid
stateDiagram-v2
  [*] --> ringing: start
  ringing --> active: first_invitee_joins_or_starter_in_room
  ringing --> ended: cancel_before_anyone_else_or_timeout_none_joined
  active --> ended: end_for_all
  active --> ended: last_joined_leaves
  ended --> [*]
```

- Starter is `joined` at start; others `ringing`.
- Call becomes `active` when starter is in room (immediate) **or** first invitee accepts — **Proposed:** status `active` as soon as LiveKit room exists and starter is `joined`; others may still be ringing.
- One member declining → that participant `declined` only.
- End-for-all: starter **or** active group admin.
- Last joined leave → `ended` / `completed`.

### 4.3 Group participant states (Proposed)

```mermaid
stateDiagram-v2
  [*] --> ringing: invited
  ringing --> joined: accept_join
  ringing --> declined: decline
  ringing --> missed: timeout
  joined --> left: leave
  joined --> left: disconnected_grace
  joined --> left: removed_by_end
```

Invalid: decline after joined; accept after ended; non-invitee join → **403**.

---

## 5. REST API design

Base: `/api/v1`. All user routes: Bearer access JWT. Shared endpoints for private + group where possible.

### 5.1 Start private call

`POST /api/v1/calls`

```json
{
  "callee_id": "<ObjectID>",
  "media_mode": "voice" | "video",
  "client_request_id": "<optional uuid for idempotency>"
}
```

**AuthZ:** friends; not self; callee not busy; caller not busy.

**201 response:**

```json
{
  "call": { "...CallResponse..." },
  "livekit": { "url": "wss://...", "token": "...", "room_name": "..." }
}
```

**Errors:** 400 invalid · 401 · 403 not friends · 404 user · 409 busy / duplicate in-progress · 502 LiveKit down.

### 5.2 Start group call

`POST /api/v1/calls/group`

```json
{
  "conversation_id": "<group ObjectID>",
  "media_mode": "voice" | "video",
  "invitee_ids": ["optional subset"],
  "client_request_id": "<optional>"
}
```

**AuthZ:** active member; invitees must be active members; default all other active members.

### 5.3 Shared actions

| Method | Path | Purpose | AuthZ |
|--------|------|---------|-------|
| `POST` | `/api/v1/calls/{id}/accept` | Accept 1:1 ringing | Callee |
| `POST` | `/api/v1/calls/{id}/join` | Accept/join group | Invited active member |
| `POST` | `/api/v1/calls/{id}/decline` | Decline invite | Invitee |
| `POST` | `/api/v1/calls/{id}/cancel` | Cancel while ringing | Starter; group: only if no other joined yet **or** treat as end-for-all if admin — **Proposed:** cancel = starter ends ringing before others joined; else use `end` |
| `POST` | `/api/v1/calls/{id}/leave` | Leave group call | Joined member |
| `POST` | `/api/v1/calls/{id}/end` | End (1:1 either; group starter/admin) | See matrix |
| `POST` | `/api/v1/calls/{id}/token` | Re-mint LiveKit token | Participant of `ringing`/`active` |
| `POST` | `/api/v1/calls/{id}/media-mode` | Switch voice↔video | Participant; remint tokens / notify |
| `POST` | `/api/v1/calls/{id}/signal` | Relay mute/camera UI state | Joined participant |
| `GET` | `/api/v1/calls/{id}` | Call detail | Participant |
| `GET` | `/api/v1/calls/active` | My ringing/active call | Self |
| `GET` | `/api/v1/calls/history` | Paginated history | Self (`?filter=missed\|incoming\|outgoing\|group`, limit/offset) |

**Accept/join response:** same shape as start (`call` + `livekit`).

### 5.4 Device tokens (FCM)

| Method | Path | Purpose |
|--------|------|---------|
| `POST` | `/api/v1/devices` | Register/update `{ token, platform, device_id }` |
| `DELETE` | `/api/v1/devices/{device_id}` | Unregister |
| `GET` | `/api/v1/devices` | List my devices |

### 5.5 LiveKit webhook

`POST /api/v1/livekit/webhook` — **no** user JWT; verify LiveKit auth. Handle room/participant events; idempotent.

### 5.6 CallResponse fields (Proposed)

```text
id, type (private|group), media_mode, call_scope (local|international),
status, ended_reason?, conversation_id?,
created_by, participants[], countries[],
livekit_room_name, ringing_expires_at?,
answered_at?, ended_at?, duration_seconds?,
created_at, updated_at
```

Participant: `user_id, role, status, home_country, username?, display_name?, profile_image?, invited_at?, joined_at?, left_at?`.

---

## 6. WebSocket events

Reuse envelope: `{ "type": "...", "data": {..} }` or `{ "type":"error", "error":{code,message} }`.

| Event | When | Recipients |
|-------|------|------------|
| `call.incoming` | Call created / invited | Invitees (all devices) |
| `call.ringing` | Ack to caller that ringing started | Caller |
| `call.accepted` | 1:1 accept | Caller (+ other devices of callee) |
| `call.declined` | Decline | Starter + relevant participants |
| `call.cancelled` | Cancel | Invitees |
| `call.busy` | Busy outcome | Caller |
| `call.missed` | Timeout | Caller (+ optional callee devices) |
| `call.started` | Transition to active | Participants |
| `call.ended` | Terminal | All participants |
| `call.participant_invited` | Mid-call invite (if used) | Invitee + joined |
| `call.participant_joined` | Join | Other participants |
| `call.participant_declined` | Decline | Starter + joined |
| `call.participant_left` | Leave | Remaining |
| `call.participant_disconnected` | Webhook left / grace | Remaining |
| `call.participant_reconnected` | Rejoin after token | Remaining |
| `call.mute_changed` | Via `/signal` | Other joined |
| `call.camera_changed` | Via `/signal` | Other joined |
| `call.media_mode_changed` | Voice↔video switch | Participants |
| `call.updated` | Generic sync payload | Targeted users |
| `error` | Protocol/auth failures | Sender connection |

**`call.incoming` data (Proposed):**

```json
{
  "call_id": "...",
  "type": "private",
  "media_mode": "video",
  "call_scope": "international",
  "conversation_id": null,
  "ringing_expires_at": "...",
  "caller": {
    "user_id": "...",
    "username": "...",
    "display_name": "...",
    "profile_image": "..."
  }
}
```

Mutations stay on **HTTP**; WS is notify/sync only (Proposed).

On `connection.ready`, Flutter must call `GET /api/v1/calls/active`.

---

## 7. MongoDB models and indexes

### 7.1 Collection `calls`

```text
_id                   ObjectID
type                  "private" | "group"
media_mode            "voice" | "video"
call_scope            "local" | "international"
status                "ringing" | "active" | "ended"
ended_reason          string?
conversation_id       ObjectID?          // group
created_by            ObjectID
participant_user_ids  []ObjectID         // query helper
countries             []string           // snapshot unique home_country
participants          []CallParticipant  // embedded
livekit_room_name     string
livekit_config_id     string             // default "default"
client_request_id     string?            // idempotency per creator
ringing_expires_at    time
answered_at           time?
ended_at              time?
duration_seconds      int?
created_at, updated_at time
version               int                // optimistic concurrency
```

**CallParticipant:**

```text
user_id, role ("caller"|"callee"|"host"|"member"),
status ("ringing"|"joined"|"declined"|"left"|"missed"|"busy"),
home_country, livekit_identity,
invited_at, joined_at?, left_at?
```

### 7.2 Indexes (Proposed)

| Index | Purpose |
|-------|---------|
| `{ participant_user_ids: 1, created_at: -1 }` | History |
| `{ participant_user_ids: 1, status: 1 }` | Active lookup |
| `{ livekit_room_name: 1 }` unique | Webhook map |
| `{ conversation_id: 1, status: 1, created_at: -1 }` | Group |
| `{ ringing_expires_at: 1 }` partial `status=ringing` | Timeout sweeper |
| `{ created_by: 1, client_request_id: 1 }` unique sparse | Idempotent start |

### 7.3 Collection `device_tokens`

```text
_id, user_id, device_id, token, platform ("ios"|"android"),
updated_at, created_at
```

Unique: `{ user_id, device_id }`. Index on `token` for invalidation.

### 7.4 Optional `livekit_webhook_events`

`event_id` unique — idempotency for webhook retries.

### 7.5 Cleanup / retention (Assumption)

- Retain call history ≥ 1 year (product can shorten).
- Soft-ended only (no hard delete in v1).
- Stale `ringing` past `ringing_expires_at` swept every ~5s by in-process ticker or worker.

### 7.6 Redis (optional)

- `iuqt:call:user:{user_id}` → `call_id` (busy), TTL ≥ max call.
- Fall back to Mongo if Redis unavailable (same as presence).

---

## 8. LiveKit integration

### 8.1 Config (Proposed env names)

| Variable | Purpose |
|----------|---------|
| `LIVEKIT_URL` | Client/server URL |
| `LIVEKIT_API_KEY` | Server key |
| `LIVEKIT_API_SECRET` | Server secret |
| `LIVEKIT_TOKEN_TTL` | Default `1h` (Assumption) |
| `CALL_RING_TIMEOUT` | Default `45s` |
| `CALL_DISCONNECT_GRACE` | Default `60s` (reserved; 1:1 end on `room_finished` / HTTP) |
| `FCM_CREDENTIALS_FILE` | Absolute path to Firebase service-account JSON (optional) |
| `FCM_PROJECT_ID` | Firebase project id (required together with credentials file) |

Without both FCM vars, push uses `LoggingPush` (logs only; call lifecycle still works).

### 8.2 Room naming (Proposed)

- Private: `call_{callIdHex}`
- Group: `gcall_{callIdHex}`

Non-guessable ObjectIDs; never phone numbers.

### 8.3 Identity & tokens (Proposed)

- `livekit_identity` = user ObjectID hex (one identity per user).
- Grants: join this room only; `canPublish` / `canSubscribe` true; video publish allowed when `media_mode=video` **or** after media-mode upgrade.
- Short TTL; remint via `POST .../token`.
- Go uses official LiveKit **server** SDK. Flutter uses LiveKit **client** SDK.

### 8.4 Go vs Flutter

| Go | Flutter |
|----|---------|
| Create/delete room | Connect with URL+token |
| Mint/revoke tokens | Publish mic/camera |
| Remove participant / end room | Mute, camera switch, interruptions |
| Webhooks reconcile state | Reconnect SDK; call token API |
| Lifecycle AuthZ | UI / permissions prompts |

Invitation ≠ LiveKit join: invitation is IUQT; media starts only after accept/join + SDK connect.

### 8.5 Webhooks (Implemented)

Verify signature with API key/secret via LiveKit `ReceiveWebhookEvent`. Idempotent via `livekit_webhook_events`.

| Event | Behavior |
|-------|----------|
| `participant_left` / `participant_disconnected` | Emit `call.participant_disconnected` only — **do not** flip Mongo joined→left (allows token remint / LiveKit rejoin) |
| `room_finished` | End call as `disconnected`, emit `call.ended` |

LiveKit unavailable on start → **502**, create room before insert (delete room if insert fails).

### 8.6 Future multi-config

Store `livekit_config_id: "default"`. Later map country pairs → config id. Do **not** implement multi-project routing now.

---

## 9. FCM / background notifications

### 9.1 Backend (Implemented)

1. Device token register/update/delete APIs (`/api/v1/devices`).
2. On incoming: WS to online connections; FCM data message to all registered devices of invitees (1:1 and group).
3. On cancel/end/missed: FCM `call_cancelled` / `call_ended` / `call_missed`.
4. On FCM unregistered / invalid / sender mismatch: delete device token record.
5. Failures: log; never fail the HTTP call create/lifecycle.
6. Firebase Admin SDK (`firebase.google.com/go/v4`) when credentials configured; else `LoggingPush`.

Push payload (data keys): `type`, `call_id`, `media_mode`, `call_type`, `caller_id`, `caller_name`, `conversation_id?`, `ringing_expires_at?`. Android priority high; APNs `content-available`.

### 9.2 Flutter

- Register FCM token after login; refresh on rotate; unregister on logout.
- Background/killed: show incoming call UI / CallKit / ConnectionService.
- Must not trust push alone — confirm with `GET /calls/{id}` or `/calls/active` before joining.
- Foreground: prefer WS; still handle push dedupe by `call_id`.

---

## 10. Network recovery & sync

| Scenario | Behavior |
|----------|----------|
| WS drop | Call state stays in Mongo; reconnect → `connection.ready` → `GET /calls/active` |
| LiveKit drop | `POST .../token` → rejoin same room/identity |
| Expired LiveKit token | Remint; if call ended → 409/404 |
| Duplicate events | Client dedupe by `call_id` + event + timestamp; server webhook idempotency |
| Multi-device | Ring all; accept on one → others get `call.accepted`/`ended`; media: one LiveKit identity — second device join **rejected** or kicks first (**Proposed:** prefer first connected; second gets error) |
| Caller leaves while callee reconnects | 1:1 end; callee sync sees `ended` |
| Stale ringing | Sweeper → `missed` |
| Server restart | In-memory hub empty; Mongo intact; clients reconnect; sweeper resumes; LiveKit rooms may outlive — webhook/`room_finished` reconciles |
| Redis down | Presence/busy degraded; Mongo busy check required |

**Backend is authoritative** for status, participants, duration, ended_reason.

---

## 11. Security and authorization

| Rule | Detail |
|------|--------|
| AuthN | Bearer on all user call/device APIs |
| 1:1 start | Must be friends |
| Group start/join | Active membership; invitee list ⊆ active members |
| Join room | Only participants of non-ended call get tokens |
| End | 1:1 either party; group starter or group admin |
| Tokens | Short-lived, room-scoped, identity-bound |
| Webhook | Signature verification |
| Rate limit | **Assumption:** start-call ≤ 10/min/user (middleware later) |
| No unlock | International never rejected for country access |
| Secrets | Never in client, git, or `postman.json` |

---

## 12. Local vs international (Confirmed behavior)

```text
scope = local if all participants' home_country equal else international
```

- Store on call; expose in API/WS/history.
- **Do not** reject international.
- Same `LIVEKIT_*` credentials.
- Do not confuse `home_country` with `home_region` or SG server location.

---

## 13. Flutter integration contract

### Flutter must call

- Start / accept / join / decline / cancel / leave / end / token / active / history / devices / optional signal & media-mode.

### Flutter must listen

- All `call.*` WS events in §6; on ready sync active call.

### LiveKit

- Connect with `livekit.url` + `token` from API; never embed API secret.
- Mic/camera via SDK; report mute/camera via `/signal` if UI sync needed.
- Camera permission failures: client-only; stay in call as audio if possible.
- Background: FCM → validate call still ringing → show UI → accept hits API → connect LiveKit.

### Backend does not

- Capture/render media, switch cameras, or request OS permissions.

---

## 14. Testing plan

### Unit

State transitions; AuthZ (non-friend, non-member, soft-left); scope classification; busy; concurrent accept (one wins); duration; webhook idempotency; token mint mock.

### HTTP / handler

Auth required; 403/404/409; webhook bad signature.

### Integration / E2E (manual or staging)

- Voice + video 1:1 success; decline; cancel; busy; missed.
- Offline callee + FCM path (when FCM wired).
- Multi-device ring/accept.
- Group: 3 users; one declines; one leaves; creator leaves; admin ends.
- Reconnect WS + LiveKit; expired token remint; unauthorized token.
- Duplicate start with `client_request_id`.
- LiveKit outage on start; Redis down; Mongo failure surfaces 500.
- Backend restart mid-ring / mid-call.

### Regression

Existing auth/friends/chat/presence tests remain green; no chat API contract changes.

---

## 15. Implementation roadmap

Do not start a phase until the previous phase is accepted.

### Phase 0 — Plan (this document)

**Done when:** reviewed and approved.

### Phase 1 — Config + LiveKit client wrapper

- Load `LIVEKIT_*` in config; thin `livekit` wrapper; unit test with mocked credentials.
- Files: `internal/config`, `internal/modules/live/livekit`, `.env.example` placeholders (no real secrets).
- **No** public call APIs yet.
- **Accept:** can mint a token in test.

### Phase 2 — Mongo models + repository

- `calls` (+ indexes), CRUD, conditional status updates, idempotency.
- **Accept:** repo tests green; `EnsureIndexes` in `main`.

### Phase 3 — 1:1 lifecycle service (friendship AuthZ)

- Start/accept/decline/cancel/end/busy/missed state machine; scope classification.
- **Accept:** service unit tests cover §4.1.

### Phase 4 — LiveKit rooms + tokens on 1:1

- Create room on start; tokens on start/accept/refresh; delete on end.
- **Accept:** two clients can media-connect in staging.

### Phase 5 — WebSocket `call.*` events

- Extend protocol; notify via hub.
- **Accept:** second client sees ring/accept/end.

### Phase 6 — Webhooks + disconnect reconciliation

- Webhook endpoint + verify + participant/room handlers.
- **Accept:** unexpected disconnect updates Mongo/WS.

### Phase 7 — History + active + ring timeout

- History/active APIs; sweeper for missed; duration.
- **Accept:** history filters + missed after timeout.

### Phase 8 — Group calls

- Group start/join/decline/leave/end; membership AuthZ; participant events.
- **Accept:** 3-user group scenario.

### Phase 9 — Reconnect, media-mode, signal

- Token refresh; voice↔video; mute/camera relay; multi-device policy.
- **Accept:** reconnect + mode switch tests.

### Phase 10 — Devices + FCM

- Device APIs; Firebase Admin FCM send on incoming/cancel/end/missed; token invalidation; LoggingPush fallback.
- **Accept (code):** unit tests with mock messenger. **Accept (ops):** closed-app push needs real Firebase credentials + Flutter.

### Phase 11 — Docs + Postman

- Update `API_DOCUMENTATION.md`, Flutter guide, `postman.json` (no Bearer secrets).
- **Accept:** docs match shipped routes.

### Phase 12 — Hardening

- Rate limits; retention job; load/abuse notes; Future multi-config docs only.

**Dependencies between phases:** 1→2→3→4→5→6→7 before solid 1:1 product; 8 after 7; 10 can start after 5 in parallel with 8–9 if needed, but full offline ring needs 10.

---

## 16. Backend vs Flutter responsibilities

| Backend | Flutter |
|---------|---------|
| AuthZ, lifecycle, history | UI, permissions |
| LiveKit token/room/webhook | LiveKit connect + tracks |
| WS + FCM signaling | Show incoming / CallKit |
| Busy/missed/duration | Local timers as UX only |
| Idempotent state | Dedupe events; sync on resume |

---

## 17. Assumptions

1. Ring timeout **45s**.
2. LiveKit disconnect grace **60s** before 1:1 auto-end if peer gone.
3. LiveKit token TTL **1h**; remint allowed while ringing/active.
4. Mid-call voice↔video **supported** via `POST .../media-mode`.
5. Mute/camera **not** stored as durable call fields; ephemeral signal only.
6. One LiveKit identity per user; second device cannot simultaneously publish.
7. Declined/busy/missed appear in **both** users’ history.
8. No per-minute billing in calling MVP.
9. In-process ring sweeper acceptable on single server (no NATS).

---

## 18. Unresolved / Future (non-blocking for start)

| Item | Notes |
|------|-------|
| Place service-account JSON on server + set `FCM_*` env | Ops — never commit the file |
| iOS VoIP / CallKit vs data-only FCM | Flutter concern; backend sends data payload |
| Live streaming rooms | Separate product; may share `live` module later |
| CN / SG / ME separate LiveKit | Future only |
| Block/unblock interaction with calls | When block ships, reject starts |
| Multi-instance WS fanout | Needs NATS later; single server OK now |
| Data retention exact policy | Confirm with product later |

---

## 19. Explicit non-goals for early build

- NATS / cross-region call routing
- Country unlock / payment gates
- Multiple LiveKit projects
- Flutter implementation in this repo
- Changing existing chat/auth/friends behavior
- Creating LiveKit Cloud resources from code

---

## 20. Review checklist before coding

- [ ] International unrestricted — confirmed
- [ ] Group invite/end/leave rules — confirmed
- [ ] Approve API paths in §5
- [ ] Approve WS event names in §6
- [ ] Approve phases 1–12 order
- [ ] Approve Assumptions in §17 (timeouts, etc.)
- [ ] Explicit “go implement Phase N” before any Go work

---

**Next step after approval:** implement **Phase 1** only when explicitly requested (config + LiveKit wrapper — still no public call product APIs until Phase 3+).
