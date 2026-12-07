# IUQT Flutter Implementation Guide

Complete client guide for building the IUQT Flutter app against the current Go API.  
This document covers **every implemented module, API, WebSocket event, business rule, and recommended Flutter flow**. Do not invent endpoints that are not listed here.

**Source of truth for the backend:** `postman.json` + this repo’s handlers/services.  
**Human-readable API docs (flows + every endpoint):** `docs/API_DOCUMENTATION.md`  
**Production API:** `https://iuqt.novainpk.com`  
**Local API:** `http://127.0.0.1:8080`

---

## Table of contents

1. [Product scope (what to build now)](#1-product-scope-what-to-build-now)
2. [Environments & base URLs](#2-environments--base-urls)
3. [Global HTTP / auth rules](#3-global-http--auth-rules)
4. [Recommended Flutter architecture](#4-recommended-flutter-architecture)
5. [Secure token storage & session lifecycle](#5-secure-token-storage--session-lifecycle)
6. [Auth module (full)](#6-auth-module-full)
7. [Profile module (full)](#7-profile-module-full)
8. [Users search module (full)](#8-users-search-module-full)
9. [Friends module (full)](#9-friends-module-full)
10. [Media module (full)](#10-media-module-full)
11. [Chat HTTP module (full)](#11-chat-http-module-full)
12. [Chat WebSocket module (full)](#12-chat-websocket-module-full)
13. [Offline sync & reconnection](#13-offline-sync--reconnection)
14. [Presence](#14-presence)
15. [End-to-end screen flows](#15-end-to-end-screen-flows)
16. [Dart models (field maps)](#16-dart-models-field-maps)
17. [Error handling map](#17-error-handling-map)
18. [Testing checklist](#18-testing-checklist)
19. [Not implemented yet (do not build against API)](#19-not-implemented-yet-do-not-build-against-api)

---

## 1. Product scope (what to build now)

IUQT is a multi-region social / messaging backend. The Flutter app for **current APIs** must implement:

| Area | Status on API | Flutter must implement |
|------|---------------|------------------------|
| Phone OTP register / login | Done | Full auth UX |
| JWT access + refresh sessions | Done | Persist, refresh, logout |
| Optional email bind | Done | Settings / profile |
| Profile create / update | Done | Onboarding + edit profile |
| User search (username / phone) | Done | Find people |
| Friend requests + friends list | Done | Full friends UX |
| Private 1:1 chat (text) | Done | Inbox + thread |
| Image / video / audio messages | Done | Upload → send → display |
| WebSocket realtime + presence | Done | Always-on chat socket |
| Offline catch-up via history cursor | Done | Sync on connect / resume |
| Calls / LiveKit | **On API** | See `docs/API_DOCUMENTATION.md` §13 and `docs/LIVEKIT_CALLING_PLAN.md` §13 Flutter contract |
| Block, Cloudinary upload API | **Not on API** | Stub UI only / hide |
| Group chat | **Implemented** | Use `/api/v1/chat/groups` + shared conversation message routes |

**Auth model (critical):**

- Phone + country code only for register/login.
- **No passwords**, no forgot-password.
- Email is **optional binding**, never login.
- Dev OTP is fixed: `123456` (`DEV_PHONE_OTP`) until SMS is added.

---

## 2. Environments & base URLs

| Env | HTTP base | WebSocket |
|-----|-----------|-----------|
| Local | `http://127.0.0.1:8080` | `ws://127.0.0.1:8080/api/v1/chat/ws` |
| Production | `https://iuqt.novainpk.com` | `wss://iuqt.novainpk.com/api/v1/chat/ws` |

Health check (no auth):

```http
GET /
→ 200 {"message":"server is running"}
```

Configure in Flutter via `--dart-define` or flavor config, e.g.:

```dart
const apiBaseUrl = String.fromEnvironment(
  'API_BASE_URL',
  defaultValue: 'https://iuqt.novainpk.com',
);
```

**Android emulator note:** `127.0.0.1` is the emulator itself. Use `http://10.0.2.2:8080` to reach the host machine’s local API. iOS simulator can use `127.0.0.1`.

**CORS:** API allows `*` origin and `Authorization` / `Content-Type` — relevant for web Flutter; mobile is unaffected.

---

## 3. Global HTTP / auth rules

### Headers

| Header | When |
|--------|------|
| `Content-Type: application/json` | All JSON bodies |
| `Authorization: Bearer <access_token>` | Every protected route |
| Multipart: do **not** set JSON Content-Type | Media upload |

### Error body (almost everywhere)

```json
{ "error": "<message>" }
```

Exception: reverse friend-request conflict returns extra fields (see Friends).

### Auth middleware failures

| Situation | Status | `error` |
|-----------|--------|---------|
| Missing header | 401 | `missing authorization header` |
| Bad format | 401 | `invalid authorization header` |
| Invalid / expired access JWT | 401 | `invalid or expired access token` |

### WebSocket auth

Connect to `GET /api/v1/chat/ws` with **either**:

1. `Authorization: Bearer <access_token>`, or  
2. Query: `?token=<access_token>`

Prefer query token for packages that cannot set upgrade headers easily. Failure → HTTP `401` before upgrade (JSON `{error}`).

### Unknown JSON fields

Server uses `DisallowUnknownFields` on many bodies → extra keys can cause `400 invalid JSON body`. Send **only documented fields**.

---

## 4. Recommended Flutter architecture

Use a clean layered structure (names can vary; responsibilities must not):

```text
lib/
  app/                 # MaterialApp, router, DI, flavors
  core/
    network/           # ApiClient (Dio), interceptors, ApiException
    websocket/         # ChatSocketClient
    storage/           # SecureStorage for tokens
    config/            # Env
  features/
    auth/
    profile/
    users/
    friends/
    media/
    chat/
  shared/
    models/
    widgets/
```

**Suggested packages:**

| Concern | Package ideas |
|---------|----------------|
| HTTP | `dio` |
| Secure storage | `flutter_secure_storage` |
| Local DB (messages / cursors) | `drift` or `hive` / `isar` |
| WebSocket | `web_socket_channel` |
| State | your choice (`riverpod` / `bloc` / etc.) |
| Images | `cached_network_image` + authenticated image provider |
| File pick | `image_picker`, `file_picker`, `record` (voice) |
| Permissions | `permission_handler` |

**Rules:**

1. One `ApiClient` with auth interceptor + single-flight refresh.
2. One long-lived `ChatSocket` service owned by the authenticated session.
3. Treat HTTP history as source of truth for catch-up; WS for live.
4. Never send `user_id` / `sender_id` in bodies when the server derives identity from the JWT.

---

## 5. Secure token storage & session lifecycle

### Tokens issued only by login verify

Registration **does not** return tokens. After register verify → navigate to login (or auto-start login OTP).

Login verify returns:

```json
{
  "message": "...",
  "access_token": "...",
  "refresh_token": "...",
  "access_token_expires_at": "<RFC3339>",
  "refresh_token_expires_at": "<RFC3339>",
  "user": { ... }
}
```

Refresh returns the same token fields (no `user`).

### Persist

Store at minimum:

- `access_token`
- `refresh_token`
- `access_token_expires_at`
- `refresh_token_expires_at`
- cached `user.id` / profile snapshot (optional, non-secret)

Use **secure storage**, not SharedPreferences plain text.

### Access interceptor algorithm

1. Attach `Authorization: Bearer <access>`.
2. On `401` for protected APIs (except logout):
   - Call `POST /api/v1/auth/refresh` with `{ "refresh_token": "..." }` (**no** Bearer required).
   - Persist new tokens.
   - Retry original request once.
3. If refresh fails → clear session → force login.
4. Do not run parallel refreshes (mutex / single-flight).

### Logout

```http
POST /api/v1/auth/logout
Authorization: Bearer <access>
{ "refresh_token": "<refresh>" }
```

Then clear local tokens, close WebSocket, wipe chat cache if required by privacy policy.

**Note:** Access JWT may remain valid until expiry after logout; refresh session is revoked. Always clear local state on logout.

### Multi-device

Multiple refresh sessions are allowed (one per login). Logout revokes **the refresh token you send**, not necessarily all devices.

---

## 6. Auth module (full)

### 6.1 Screens / UX

1. **Welcome** → Register or Login  
2. **Register phone** → country code picker + national number  
3. **Register OTP**  
4. After success → **Login** (or continue to login OTP)  
5. **Login phone**  
6. **Login OTP** → tokens → home  
7. Optional later: **Bind email**, **Verify email**, **Resend email code**  
8. **Logout**

Phone input rules (client should mirror server):

- `country_code`: like `+92` (include `+`)
- `phone`: national digits only, 7–15 digits; strip leading `0`
- OTP: exactly 6 digits
- Dev OTP: `123456`

### 6.2 APIs

#### Start registration

```http
POST /api/v1/auth/register
Content-Type: application/json

{ "phone": "3409086301", "country_code": "+92" }
```

**200:**

```json
{
  "phone": "3409086301",
  "country_code": "+92",
  "home_country": "PK",
  "home_region": "...",
  "message": "..."
}
```

| Status | Meaning |
|--------|---------|
| 400 | Invalid input / unsupported country code |
| 409 | Phone already registered |

Show `home_country` / `home_region` only if useful; region is server-assigned.

#### Verify registration

```http
POST /api/v1/auth/register/verify

{
  "phone": "3409086301",
  "country_code": "+92",
  "otp": "123456"
}
```

**201:**

```json
{
  "message": "Registration successful",
  "user": { /* User — see models */ }
}
```

| Status | Meaning |
|--------|---------|
| 400 | Bad input |
| 401 | Invalid OTP |
| 409 | Already registered |

**No tokens here.** Proceed to login flow.

#### Start login

```http
POST /api/v1/auth/login

{ "phone": "3409086301", "country_code": "+92" }
```

**200:** `{ "phone", "country_code", "message" }`

| Status | Meaning |
|--------|---------|
| 400 | Bad input |
| 404 | User not found |

#### Verify login (issues tokens)

```http
POST /api/v1/auth/login/verify

{
  "phone": "3409086301",
  "country_code": "+92",
  "otp": "123456"
}
```

**200:** tokens + `user` (see session section).

| Status | Meaning |
|--------|---------|
| 400 | Bad input |
| 401 | Invalid OTP |
| 404 | User not found |

Registration OTP and login OTP are **separate purposes** — do not reuse a registration OTP for login.

#### Me

```http
GET /api/v1/auth/me
Authorization: Bearer <access>
```

**200:** `ProfileResponse` (same shape as profile/me).

#### Refresh

```http
POST /api/v1/auth/refresh

{ "refresh_token": "..." }
```

**200:** new access + refresh + expiries.  
Refresh **rotates** tokens — always replace both locally.

#### Logout

See §5.

#### Email bind (optional)

```http
POST /api/v1/auth/email/bind
Authorization: Bearer <access>

{ "email": "you@example.com" }
```

**200:** `{ "message", "email"?, "email_verified" }`

| Status | Meaning |
|--------|---------|
| 409 | Already bound / verified |
| 503 | SMTP not configured / send failed |

#### Email verify

```http
POST /api/v1/auth/email/verify
Authorization: Bearer <access>

{ "code": "123456" }
```

#### Email resend

```http
POST /api/v1/auth/email/resend-code
Authorization: Bearer <access>

{}
```

Respect server limits (TTL / max attempts / resend cooldown from env; defaults ~10m TTL, 5 attempts, 5 resends, 60s cooldown).

---

## 7. Profile module (full)

### Screens

1. **Complete profile** (first time: require `username` + `display_name`)  
2. **Edit profile**  
3. **Username availability** while typing (debounce)

### Get my profile

```http
GET /api/v1/profile/me
Authorization: Bearer <access>
```

Identical private fields to `/auth/me`.

### Update profile

```http
PATCH /api/v1/profile/me
Authorization: Bearer <access>
Content-Type: application/json

{
  "username": "ahzaz",
  "display_name": "Ahzaz",
  "gender": "male",
  "address": "Karachi, Pakistan"
}
```

To upload a profile photo from the phone, send the **same endpoint** as `multipart/form-data` with text fields plus `file` (image). Do **not** send a Cloudinary/URL in `profile_image`.

```http
PATCH /api/v1/profile/me
Authorization: Bearer <access>
Content-Type: multipart/form-data

username=ahzaz
display_name=Ahzaz
file=<image bytes>
```

All fields optional **except** on first create: both `username` and `display_name` required.

**Rules:**

| Field | Rule |
|-------|------|
| `username` | 3–30 chars, `[a-z0-9_]`, stored lowercase |
| `display_name` | Required on first create |
| `gender` | `male` \| `female` \| `non_binary` \| `prefer_not_to_say` \| `other` |
| Avatar | Multipart field `file` (image). Response `profile_image` = `/api/v1/media/public/{media_id}` |
| `profile_image` | Empty string clears avatar. Non-empty URL is rejected |
| `gender` / `address` empty string | Clears |

**200:** `ProfileResponse`  
**409:** username taken  
**400:** incomplete / invalid

### Username check

```http
GET /api/v1/profile/username/check?username=ahzaz
Authorization: Bearer <access>
```

**200:**

```json
{
  "username": "ahzaz",
  "available": true,
  "is_own": false,
  "message": "..."
}
```

`available` is also true when the name already belongs to the caller (`is_own: true`).

---

## 8. Users search module (full)

```http
GET /api/v1/users/search?username=ahzaz
Authorization: Bearer <access>
```

**or**

```http
GET /api/v1/users/search?country_code=%2B92&phone_number=3001234567
Authorization: Bearer <access>
```

Exactly one mode: username **or** (country_code + phone_number). Not both, not neither.

**200:** `PublicUserResponse` — never includes phone/email/address.  
**404:** not found, or searching yourself.  
**400:** bad query combination.

Flutter: after search → open user card → call friendship status → show Add Friend / Accept / Message.

---

## 9. Friends module (full)

### Screens

1. Friends list (paginated)  
2. Incoming requests  
3. Outgoing requests  
4. User actions: Add / Accept / Reject / Cancel / Unfriend  
5. Status-driven CTA on profile

### Relationship statuses (`GET .../status/{user_id}`)

| `status` | Meaning | UI |
|----------|---------|-----|
| `none` | No relation | Add friend |
| `request_sent` | I sent pending | Cancel (`request_id`) |
| `request_received` | They sent pending | Accept / Reject (`request_id`) |
| `friends` | Accepted | Message / Unfriend |

### Send request

```http
POST /api/v1/friends/requests
Authorization: Bearer <access>

{ "receiver_id": "674a00000000000000000001" }
```

**201:** `FriendRequestResponse`

| Status | Meaning |
|--------|---------|
| 400 | Self / invalid |
| 404 | User not found |
| 409 | Already friends / already pending |

**Special 409** when the other user already sent you a request:

```json
{
  "error": "incoming friend request already pending",
  "request_id": "<id>",
  "status": "request_received"
}
```

Flutter: treat this as “open Accept” using `request_id`.

### List received / sent

```http
GET /api/v1/friends/requests/received
GET /api/v1/friends/requests/sent
```

**200:** `{ "items": [ ... ] }`  
Incoming items include sender profile fields; outgoing include receiver profile fields.

### Accept / reject / cancel

```http
POST /api/v1/friends/requests/{request_id}/accept
POST /api/v1/friends/requests/{request_id}/reject
DELETE /api/v1/friends/requests/{request_id}
```

Accept/reject: must be **receiver**. Cancel: must be **sender**. Only while `pending`.

### List friends

```http
GET /api/v1/friends?limit=20&offset=0
```

Defaults: limit 20, max 100.

**200:**

```json
{
  "items": [ { "id", "username", "display_name", "profile_image", "friends_since" } ],
  "limit": 20,
  "offset": 0,
  "total": 1
}
```

### Remove friend

```http
DELETE /api/v1/friends/{user_id}
```

**200:** `{ "message": "friendship removed" }`

After unfriend: existing conversation remains readable; `can_message` becomes `false`; sends fail with 403.

### Friendship status

```http
GET /api/v1/friends/status/{user_id}
```

**200:** `{ "user_id", "status", "request_id"? }`  
**400:** querying yourself.

### Not available

Blocking / unblocking APIs do **not** exist. Do not build block UI against backend yet.

---

## 10. Media module (full)

Media is required before sending image/video/audio chat messages.

### Upload

```http
POST /api/v1/media/upload
Authorization: Bearer <access>
Content-Type: multipart/form-data

file: <binary>   # field name MUST be "file"
```

**201:**

```json
{
  "media_id": "674d00000000000000000001",
  "category": "image",
  "mime_type": "image/jpeg",
  "file_size": 12345,
  "url": "/api/v1/media/674d00000000000000000001"
}
```

| Constraint | Value |
|------------|--------|
| Field name | `file` only |
| Max size | Default **5 MB** (`MEDIA_MAX_UPLOAD_SIZE_MB`) → `413` |
| Detection | Magic bytes (filename / client MIME not trusted) |
| Images | JPEG, PNG, GIF, WebP → `category: image` |
| Video | MP4, MOV, WebM-video → `video` |
| Audio | MP3, WAV, M4A, OGG, WebM-audio → `audio` |
| Unsupported | `415` |

### Retrieve

```http
GET /api/v1/media/{media_id}
Authorization: Bearer <access>
```

Returns **raw bytes** with `Content-Type` / `Content-Length`.  
`Cache-Control: private, no-store`.

Access:

- Uploader always  
- Other private-chat participant **only after** media is attached to a message in that conversation  
- Unsent upload = owner only → `403` for others

**Flutter display:** `url` is a **relative path**. Absolute URL = `apiBaseUrl + url`.  
You **must** send Bearer when loading media (custom `ImageProvider` / Dio download / temp file). Public CDN URLs are not used for chat media today.

### Chat send flow (media)

1. Pick file → compress if needed (stay under 5 MB).  
2. `POST /media/upload` → get `media_id` + `category`.  
3. Prefer **WebSocket** send (`message.send_image` / `_video` / `_audio`) for realtime delivery.  
4. Or HTTP `POST .../messages/media` (persists; **no** live hub push — see Chat notes).  
5. Receiver loads `GET /media/{id}` with their token after `message.new` / history.

---

## 11. Chat HTTP module (full)

All chat HTTP routes require Bearer access.

Private chats: `POST /api/v1/chat/conversations` with `receiver_id`.  
Groups: `POST /api/v1/chat/groups` with `name`, optional `description` / `image_media_id` / `member_ids` (friends of creator).  
Messaging for both types uses the same conversation routes (`.../messages`, `.../messages/media`, `.../read`). Inbox mixes private + group rows (`type` field). Group membership: add/remove/leave/role under `/api/v1/chat/groups/...`.

### List conversations (inbox)

```http
GET /api/v1/chat/conversations?limit=20&offset=0
```

**200:**

```json
{
  "items": [
    {
      "conversation_id": "...",
      "type": "private",
      "participant": {
        "user_id": "...",
        "username": "...",
        "display_name": "...",
        "profile_image": "...",
        "online": true,
        "last_seen_at": null
      },
      "last_message": {
        "message_id": "...",
        "content": "...",
        "message_type": "text",
        "media_id": null,
        "duration_seconds": null,
        "sender_id": "...",
        "sender": {
          "user_id": "...",
          "username": "bob",
          "display_name": "Bob",
          "profile_image": "https://..."
        },
        "created_at": "..."
      },
      "unread_count": 2,
      "can_message": true
    }
  ],
  "limit": 20,
  "offset": 0,
  "total": 1
}
```

`last_message` may be `null`.  
For groups, show `last_message.sender.display_name` in the inbox preview (who sent the last message).  
`can_message: false` after unfriend — show history read-only.

### Create or get private conversation

```http
POST /api/v1/chat/conversations

{ "receiver_id": "<friend_user_id>" }
```

**201** if created, **200** if already exists:

```json
{
  "id": "...",
  "type": "private",
  "participants": ["id1", "id2"],
  "created_at": "...",
  "updated_at": "...",
  "last_message_at": null,
  "created": true,
  "can_message": true
}
```

Requires active friendship → else `403` `users are not friends`.  
Self → `400`.

### Message history (cursor pagination)

```http
GET /api/v1/chat/conversations/{conversation_id}/messages?limit=20
GET /api/v1/chat/conversations/{conversation_id}/messages?limit=20&cursor={opaque}
```

- Omit `cursor` for cold start (oldest → newer page).  
- Pass last processed message’s `cursor` to fetch messages **after** it (offline sync).

**200:**

```json
{
  "items": [
    {
      "message_id": "...",
      "conversation_id": "...",
      "sender_id": "...",
      "sender": {
        "user_id": "...",
        "username": "bob",
        "display_name": "Bob",
        "profile_image": "https://..."
      },
      "receiver_id": "...",
      "message_type": "text",
      "content": "Hello",
      "media_id": null,
      "url": null,
      "duration_seconds": null,
      "status": "delivered",
      "created_at": "...",
      "cursor": "<opaque>"
    }
  ],
  "limit": 20,
  "next_cursor": "...",
  "has_more": true,
  "can_message": true,
  "online": false,
  "last_seen_at": "..."
}
```

Use `sender.display_name` / `sender.profile_image` for message bubbles (especially groups). While `has_more`, follow `next_cursor`. Persist latest `cursor` per conversation locally.

### Send text (HTTP)

```http
POST /api/v1/chat/conversations/{conversation_id}/messages

{ "content": "Hello from IUQT" }
```

Max content length: **5000** chars.  
**201:** `MessageResponse`.

**Important:** HTTP send **persists only**. It does **not** emit WebSocket `message.sent` / `message.new` / `message.delivered`.  
For live chat UX, **prefer WebSocket sends**. Use HTTP send only as fallback if you also refresh history / sync.

### Send media (HTTP)

```http
POST /api/v1/chat/conversations/{conversation_id}/messages/media

{
  "media_id": "...",
  "type": "image"
}
```

`type`: `image` | `video` | `audio`  
For audio optional: `"duration_seconds": 18` (integer **1–600**).

`media_id` must belong to sender and match category.  
Same realtime caveat as HTTP text send — prefer WS.

### Mark read (HTTP)

```http
POST /api/v1/chat/conversations/{conversation_id}/read

{ "message_ids": ["...", "..."] }
```

Max **100** IDs per call.  
**Does** fan out `message.read` on the WebSocket hub to sender and reader.

### Global unread

```http
GET /api/v1/chat/unread-count
```

**200:** `{ "total_unread": 3 }`

Unread = messages where you are `receiver_id` and `status != "read"` (includes `sent` and `delivered`).

### Message statuses

| Status | Meaning |
|--------|---------|
| `sent` | Persisted; not confirmed delivered to a live socket |
| `delivered` | At least one live local delivery of `message.new` succeeded |
| `read` | Explicitly marked read |

Reconnect / history sync does **not** auto-mark delivered or read.

---

## 12. Chat WebSocket module (full)

### Connect

```text
wss://iuqt.novainpk.com/api/v1/chat/ws?token=<access_token>
```

Keep connection for the authenticated session. Reconnect with backoff on drop; refresh access token before reconnect if expired.

Server ping ~54s / presence heartbeat; client should answer WebSocket pongs (handled by most libraries). Max client frame **64 KiB**.

### Envelope

```json
{ "type": "<event>", "data": { } }
```

Errors:

```json
{
  "type": "error",
  "error": { "code": "forbidden", "message": "..." }
}
```

Error codes: `invalid_event`, `invalid_payload`, `unsupported_event`, `invalid_input`, `not_found`, `forbidden`, `internal_error`.

### Client → server

#### Text

```json
{
  "type": "message.send",
  "data": {
    "conversation_id": "674b00000000000000000010",
    "content": "Hello"
  }
}
```

#### Image

```json
{
  "type": "message.send_image",
  "data": {
    "conversation_id": "...",
    "media_id": "..."
  }
}
```

#### Video

```json
{
  "type": "message.send_video",
  "data": {
    "conversation_id": "...",
    "media_id": "..."
  }
}
```

#### Audio / voice note

```json
{
  "type": "message.send_audio",
  "data": {
    "conversation_id": "...",
    "media_id": "...",
    "duration_seconds": 18
  }
}
```

#### Read receipts

```json
{
  "type": "message.read",
  "data": {
    "conversation_id": "...",
    "message_ids": ["674c00000000000000000020"]
  }
}
```

### Server → client

#### `connection.ready` (first event after connect)

```json
{
  "type": "connection.ready",
  "data": {
    "connection_id": "...",
    "user_id": "...",
    "server_time": "...",
    "sync": {
      "history_path": "/api/v1/chat/conversations/{conversation_id}/messages",
      "conversations_path": "/api/v1/chat/conversations",
      "use_cursor": true,
      "dedupe_by": "message_id"
    }
  }
}
```

Trigger offline sync after this (see §13).

#### `message.sent` (to sender)

Full `MessageResponse` fields:  
`id`, `conversation_id`, `sender_id`, `sender` (`user_id`, `username`, `display_name`, `profile_image`), `receiver_id`, `message_type`, `content`, optional `media_id` / `url` / `duration_seconds`, `status`, `created_at`, `updated_at`.

Replace optimistic local bubble with this payload.

#### `message.new` (to receiver)

Same message fields **plus**:

- `unread_count`
- `cursor` (persist as watermark)

Media payloads include `media_id` + `url`. Audio may include `duration_seconds`.

#### `message.delivered` (to sender)

```json
{
  "conversation_id": "...",
  "message_id": "...",
  "delivered_at": "..."
}
```

#### `message.read`

```json
{
  "conversation_id": "...",
  "message_ids": ["..."],
  "read_at": "...",
  "unread_count": 0
}
```

#### `presence.update` (friends only)

```json
{
  "user_id": "...",
  "online": true,
  "last_seen_at": null
}
```

When offline: `online: false`, `last_seen_at` RFC3339 string.

### Flutter socket service responsibilities

1. Connect after login / app resume (if authenticated).  
2. On `connection.ready` → run sync.  
3. Route events into chat repository (upsert by `message_id` / `id`).  
4. Update inbox last message + unread.  
5. Update friend / thread presence.  
6. On token refresh → reconnect with new token.  
7. On logout → close socket.

---

## 13. Offline sync & reconnection

Local WebSocket delivery is process-scoped. Messages are **always persisted in Mongo first**. Offline users catch up via HTTP history.

### Algorithm (required)

1. Open WebSocket; wait for `connection.ready`.  
2. While syncing, **buffer** live `message.new` (and related) events.  
3. `GET /api/v1/chat/conversations` — sync conversations you care about (at least those with activity).  
4. For each conversation:

   ```http
   GET /api/v1/chat/conversations/{id}/messages?cursor={last_cursor}&limit=20
   ```

   - `last_cursor` = last successfully processed message cursor (history item or live `message.new`).  
   - Omit cursor only on cold start.  
   - Follow `next_cursor` while `has_more`.

5. Merge history + buffered live events; **dedupe by `message_id`** (WS payload uses `id` on some events — normalize to one id field in local DB).  
6. Persist latest cursor per conversation.  
7. Do **not** auto-mark delivered/read during sync.  
8. When user opens a thread and views messages, send `message.read` (WS or HTTP) with visible unread IDs.

### Local persistence recommendations

Per conversation store:

- messages by id  
- `last_cursor`  
- unread count cache  
- participant snapshot / presence  

On app kill → next launch: login restore → socket → sync from stored cursors.

---

## 14. Presence

| Source | Behavior |
|--------|----------|
| WebSocket connected | User considered online (hub + optional Redis TTL) |
| Last connection closed | `last_seen_at` persisted; friends get `presence.update` offline |
| Conversation list / history | `online`, `last_seen_at` (null while online / never seen) |

Flutter:

- Show green / online in friends list and chat header from list/history + live `presence.update`.  
- Prefer live event over stale list fields when socket is up.  
- Multi-device: user stays online until **all** their sockets disconnect.

---

## 15. End-to-end screen flows

### A. First launch

1. Splash → read secure tokens.  
2. If refresh valid → refresh access → `/profile/me` → Home.  
3. Else → Auth.

### B. Register → Login → Profile

1. Register phone → OTP → success.  
2. Login phone → OTP → store tokens.  
3. If `username` / `display_name` null → Complete Profile (PATCH).  
4. Optional email bind.  
5. Connect WebSocket.

### C. Add friend → chat

1. Search user.  
2. `friends/status/{id}`.  
3. Send / accept request.  
4. When `friends` → `POST /chat/conversations` with `receiver_id`.  
5. Open thread; ensure socket connected.  
6. Send via WS; load history for backfill.

### D. Send image / video / voice

1. Pick/record file.  
2. Upload multipart `file`.  
3. Assert `category` matches intent.  
4. WS `message.send_image` / `_video` / `_audio`.  
5. On `message.sent`, show bubble; load media with auth for local preview if needed.  
6. Receiver on `message.new` downloads media with Bearer.

### E. Read receipts

1. When messages visible and `receiver_id == me` and status ≠ read → batch `message.read`.  
2. Update ticks: sent → delivered → read from WS events.

### F. App background / resume

1. On resume: refresh token if near expiry; reconnect WS; run sync.  
2. Refresh unread badge via `/chat/unread-count` + inbox.

---

## 16. Dart models (field maps)

Use `json_serializable` or freezed. Nullable pointers from API → nullable Dart fields.

### User (register/login `user`)

`id`, `phone_number`, `country_code`, `home_country`, `home_region`, `email?`, `email_verified`, `username?`, `display_name?`, `profile_image?`, `gender?`, `address?`, `last_seen_at?`, `created_at`, `updated_at`

### ProfileResponse

`id`, `phone_number`, `country_code`, `home_country`, `home_region`, `email`, `email_verified`, `username`, `display_name`, `profile_image`, `gender`, `address`, `created_at`, `updated_at`  
*(email/username/etc. may be JSON `null`)*

### PublicUserResponse

`id`, `username`, `display_name`, `profile_image`

### AuthTokens

`access_token`, `refresh_token`, `access_token_expires_at`, `refresh_token_expires_at`

### FriendRequestResponse

`id`, `sender_id`, `receiver_id`, `status`, `created_at`, `updated_at`  
Request statuses: `pending` | `accepted` | `rejected` | `cancelled` | `removed`

### FriendItem

`id`, `username`, `display_name`, `profile_image`, `friends_since`

### ConversationListItem / Message / Media

Use JSON keys exactly as in §10–§12 (`conversation_id` vs message `id` / history `message_id`).

**Normalize in repository:**

```text
localMessageId = message_id ?? id
```

### Message types

`text` | `image` | `video` | `audio`

---

## 17. Error handling map

| HTTP | Typical cause | Flutter UX |
|------|---------------|------------|
| 400 | Validation | Show field error |
| 401 | OTP / token / session | Retry OTP or re-login |
| 403 | Not friends / not participant / media access | Disable send / hide media |
| 404 | Missing user/request/conversation/media | Empty state |
| 409 | Conflicts (phone, username, friend pending) | Specific recovery (e.g. accept incoming) |
| 413 | File too large | Compress / smaller file |
| 415 | Unsupported media | Show allowed formats |
| 503 | Email SMTP | Retry later |

Always parse `{ "error": "..." }` for snackbars; for friend reverse-pending also read `request_id` + `status`.

---

## 18. Testing checklist

### Auth

- [ ] Register new phone → OTP `123456` → 201  
- [ ] Register duplicate → 409  
- [ ] Login verify → tokens stored  
- [ ] `/auth/me` with Bearer  
- [ ] Refresh rotates both tokens  
- [ ] Logout clears local session; refresh fails after  

### Profile / users

- [ ] First PATCH requires username + display_name  
- [ ] Username check debounce  
- [ ] Search by username and by phone  
- [ ] Cannot search self (404)

### Friends

- [ ] Send / accept / reject / cancel  
- [ ] Reverse pending 409 → accept flow  
- [ ] List pagination  
- [ ] Unfriend → `can_message` false  

### Media + chat

- [ ] Upload image/video/audio under 5MB  
- [ ] Reject oversize / bad type  
- [ ] Create conversation with friend only  
- [ ] WS text send → sender `message.sent`, receiver `message.new`  
- [ ] Media send via WS; peer can GET media  
- [ ] Unsent media not fetchable by peer  
- [ ] History cursor pagination + dedupe  
- [ ] Read receipts update ticks  
- [ ] Unread badge  
- [ ] Reconnect sync without auto-read  

### Presence

- [ ] Friend sees online on connect  
- [ ] Offline + last_seen after disconnect  

---

## 19. Calls & devices (implemented on API)

- **Calls:** `docs/API_DOCUMENTATION.md` §13 — start/accept/join/decline/cancel/leave/end, token refresh, history, active call sync.
- **LiveKit:** Connect with `livekit.url` + `token` from API responses. Never store LiveKit API secrets in the app.
- **WebSocket:** Handle `call.*` events; after `connection.ready` call `GET /api/v1/calls/active`.
- **Devices:** `POST/GET/DELETE /api/v1/devices` for FCM tokens. After login, register the device token; unregister on logout. Server delivers data-only FCM when `FCM_CREDENTIALS_FILE` + `FCM_PROJECT_ID` are configured; otherwise only WebSocket notifies (push is logged server-side). Always confirm call state with `GET /api/v1/calls/active` or `GET /api/v1/calls/{id}` before joining — never trust push alone.
- **Active restore:** `GET /api/v1/calls/active` returns `{ call, livekit? }`. `livekit` is included only when your participant status is already `joined` (reconnect without a separate token call).

## 20. Not implemented yet (do not build against API)

| Feature | Notes for Flutter |
|---------|-------------------|
| Live streaming | Stub only on server |
| Block / unblock | Not in API |
| Cloudinary upload API | Profile accepts Cloudinary **URL string** only; chat media is local authenticated files |
| Cross-region NATS fanout | Not used by current API process |
| Production SMS OTP | Fixed dev OTP |
| Password auth | Out of scope forever per product rules |
| Edit / delete message | No APIs |
| Typing indicators | No events |
| HTTP send → realtime push | Not wired; use WebSocket for live send |

When these ship, extend this guide; until then hide or stub UI.

---

## Quick API index

| Method | Path | Auth |
|--------|------|------|
| GET | `/` | No |
| POST | `/api/v1/auth/register` | No |
| POST | `/api/v1/auth/register/verify` | No |
| POST | `/api/v1/auth/login` | No |
| POST | `/api/v1/auth/login/verify` | No |
| GET | `/api/v1/auth/me` | Yes |
| POST | `/api/v1/auth/refresh` | No (body refresh) |
| POST | `/api/v1/auth/logout` | Yes |
| POST | `/api/v1/auth/email/bind` | Yes |
| POST | `/api/v1/auth/email/verify` | Yes |
| POST | `/api/v1/auth/email/resend-code` | Yes |
| GET | `/api/v1/profile/me` | Yes |
| PATCH | `/api/v1/profile/me` | Yes |
| GET | `/api/v1/profile/username/check` | Yes |
| GET | `/api/v1/users/search` | Yes |
| POST | `/api/v1/friends/requests` | Yes |
| GET | `/api/v1/friends/requests/received` | Yes |
| GET | `/api/v1/friends/requests/sent` | Yes |
| POST | `/api/v1/friends/requests/{id}/accept` | Yes |
| POST | `/api/v1/friends/requests/{id}/reject` | Yes |
| DELETE | `/api/v1/friends/requests/{id}` | Yes |
| GET | `/api/v1/friends` | Yes |
| DELETE | `/api/v1/friends/{user_id}` | Yes |
| GET | `/api/v1/friends/status/{user_id}` | Yes |
| POST | `/api/v1/media/upload` | Yes |
| GET | `/api/v1/media/{media_id}` | Yes |
| GET | `/api/v1/chat/conversations` | Yes |
| POST | `/api/v1/chat/conversations` | Yes |
| GET | `/api/v1/chat/conversations/{id}/messages` | Yes |
| POST | `/api/v1/chat/conversations/{id}/messages` | Yes |
| POST | `/api/v1/chat/conversations/{id}/messages/media` | Yes |
| POST | `/api/v1/chat/conversations/{id}/read` | Yes |
| GET | `/api/v1/chat/unread-count` | Yes |
| GET | `/api/v1/chat/ws` | Token (WS upgrade) |

---

## Related docs

- Project context / roadmap: `docs/PROJECT_CONTEXT.md`  
- Deploy / production host: `docs/SERVER_DEPLOY_GUIDE.md`  
- Architecture reference (future multi-region): `docs/reference/architecture-document-en.md`  
- Executable HTTP examples: `postman.json`
