# IUQT API Documentation

Human-readable guide to **every implemented API**, how each module works, and the full product flows.

This is **API documentation** (not a Flutter/client coding guide).  
For building a mobile client step-by-step, see `docs/FLUTTER_IMPLEMENTATION_GUIDE.md`.

---

## Contents

1. [Overview](#1-overview)
2. [Base URLs & conventions](#2-base-urls--conventions)
3. [How the whole product works (flows)](#3-how-the-whole-product-works-flows)
4. [Authentication](#4-authentication)
5. [Profile](#5-profile)
6. [Users (search)](#6-users-search)
7. [Friends](#7-friends)
8. [Media](#8-media)
9. [Chat (HTTP)](#9-chat-http)
10. [Chat (WebSocket)](#10-chat-websocket)
11. [Offline sync & presence](#11-offline-sync--presence)
12. [Complete endpoint index](#12-complete-endpoint-index)
13. [Voice & video calls (LiveKit)](#13-voice--video-calls-livekit)
14. [Devices (FCM tokens)](#14-devices-fcm-tokens)
15. [Not implemented yet](#15-not-implemented-yet)

---

## 1. Overview

IUQT is a social / messaging backend. Today it supports:

| Module | What it does |
|--------|----------------|
| **Auth** | Phone OTP register & login, JWT sessions, optional email bind |
| **Profile** | Username, display name, local photo upload, gender, address |
| **Users** | Search people by username or phone |
| **Friends** | Friend requests, accept/reject/cancel, friends list, unfriend |
| **Media** | Authenticated upload & download of image / video / audio files |
| **Chat** | Private 1:1 and group conversations, text + media messages, read receipts, unread counts |
| **Calls** | 1:1 and group voice/video via LiveKit; local/international classification; history |
| **Devices** | FCM device token registration (push delivery needs Firebase credentials) |
| **WebSocket** | Realtime send/receive, delivery, read, presence, group membership, call events |

**Identity model**

- Login identity = **phone + country code**
- No passwords
- Email is optional and never used for login
- Development OTP is fixed: **`123456`**

**Production host:** `https://iuqt.novainpk.com`  
**Local host:** `http://127.0.0.1:8080`

---

## 2. Base URLs & conventions

### Environments

| Env | HTTP | WebSocket |
|-----|------|-----------|
| Local | `http://127.0.0.1:8080` | `ws://127.0.0.1:8080/api/v1/chat/ws` |
| Production | `https://iuqt.novainpk.com` | `wss://iuqt.novainpk.com/api/v1/chat/ws` |

All business APIs live under `/api/v1/...`.

### Auth header

Protected routes need:

```http
Authorization: Bearer <access_token>
```

WebSocket accepts the same Bearer header **or** `?token=<access_token>`.

### Common headers

```http
Content-Type: application/json
```

For media upload use `multipart/form-data` (field name `file`). Do not force JSON content type on upload.

### Error shape

Most errors:

```json
{ "error": "human readable message" }
```

One friends special case returns extra fields (see Friends → send request).

### Auth middleware errors

| Status | Example `error` |
|--------|------------------|
| 401 | `missing authorization header` |
| 401 | `invalid authorization header` |
| 401 | `invalid or expired access token` |

### Health

```http
GET /
```

**200**

```json
{ "message": "server is running" }
```

No auth required.

---

## 3. How the whole product works (flows)

### 3.1 New user journey

```text
1. POST /auth/register          → server prepares registration OTP
2. POST /auth/register/verify   → account created (NO tokens yet)
3. POST /auth/login             → server prepares login OTP
4. POST /auth/login/verify      → access_token + refresh_token + user
5. PATCH /profile/me            → set username + display_name (first time)
6. (optional) email bind/verify
7. Connect WebSocket /chat/ws
```

### 3.2 Returning user journey

```text
1. POST /auth/login → OTP
2. POST /auth/login/verify → tokens
   OR use stored refresh_token → POST /auth/refresh
3. GET /profile/me or GET /auth/me
4. Connect WebSocket
5. Sync conversations + history (see §11)
```

### 3.3 Find people → become friends → chat

```text
1. GET /users/search?...
2. GET /friends/status/{user_id}
3. POST /friends/requests                 (or accept incoming)
4. When status = friends:
5. POST /chat/conversations              { receiver_id }
6. Prefer WebSocket message.send / send_image / ...
7. Or HTTP send (persists; live push is WS path)
8. Mark read via WS or POST .../read
```

### 3.4 Send image / video / voice note

```text
1. POST /media/upload   (multipart file)
2. Receive media_id + category
3. Send via WebSocket (recommended for realtime)
   OR POST /chat/conversations/{id}/messages/media
4. Peer fetches GET /media/{media_id} with their Bearer token
   (only after message exists in shared conversation)
```

### 3.5 Session refresh & logout

```text
Access expired → POST /auth/refresh { refresh_token } → new pair
Logout → POST /auth/logout (Bearer + refresh_token) → revoke that session
```

---

## 4. Authentication

### Rules

| Rule | Detail |
|------|--------|
| Register / login | Phone + country code only |
| OTP | 6 digits; registration OTP ≠ login OTP purpose |
| Dev OTP | `123456` |
| Tokens | Issued only on **login verify** (not register verify) |
| Refresh | Body only; no Bearer required |
| Logout | Requires Bearer access + refresh body |
| Email | Optional bind; never login |

Phone: national digits `7–15`, leading `0` stripped.  
Country code: like `+92`.

---

### 4.1 Start registration

`POST /api/v1/auth/register`  
**Auth:** No

**Request**

```json
{
  "phone": "3409086301",
  "country_code": "+92"
}
```

**Success 200**

```json
{
  "phone": "3409086301",
  "country_code": "+92",
  "home_country": "PK",
  "home_region": "sg",
  "message": "..."
}
```

| Status | When |
|--------|------|
| 400 | Invalid phone / unsupported country |
| 409 | Phone already registered |

`home_country` / `home_region` are assigned by the server from country code.

---

### 4.2 Verify registration

`POST /api/v1/auth/register/verify`  
**Auth:** No

**Request**

```json
{
  "phone": "3409086301",
  "country_code": "+92",
  "otp": "123456"
}
```

**Success 201**

```json
{
  "message": "Registration successful",
  "user": {
    "id": "674a00000000000000000001",
    "phone_number": "3409086301",
    "country_code": "+92",
    "home_country": "PK",
    "home_region": "sg",
    "email_verified": false,
    "created_at": "2026-11-26T07:00:00Z",
    "updated_at": "2026-11-26T07:00:00Z"
  }
}
```

| Status | When |
|--------|------|
| 400 | Bad input |
| 401 | Invalid OTP |
| 409 | Already registered |

**Important:** No `access_token` here. Client must login next.

---

### 4.3 Start login

`POST /api/v1/auth/login`  
**Auth:** No

**Request**

```json
{
  "phone": "3409086301",
  "country_code": "+92"
}
```

**Success 200**

```json
{
  "phone": "3409086301",
  "country_code": "+92",
  "message": "..."
}
```

| Status | When |
|--------|------|
| 400 | Bad input |
| 404 | User not found |

---

### 4.4 Verify login (issues tokens)

`POST /api/v1/auth/login/verify`  
**Auth:** No

**Request**

```json
{
  "phone": "3409086301",
  "country_code": "+92",
  "otp": "123456"
}
```

**Success 200**

```json
{
  "message": "...",
  "access_token": "<jwt>",
  "refresh_token": "<jwt>",
  "access_token_expires_at": "2026-11-26T08:00:00Z",
  "refresh_token_expires_at": "2026-12-03T07:00:00Z",
  "user": {
    "id": "674a00000000000000000001",
    "phone_number": "3409086301",
    "country_code": "+92",
    "home_country": "PK",
    "home_region": "sg",
    "email_verified": false,
    "username": "ahzaz",
    "display_name": "Ahzaz",
    "created_at": "2026-11-26T07:00:00Z",
    "updated_at": "2026-11-26T07:30:00Z"
  }
}
```

Typical TTLs (configurable): access ~60m, refresh ~168h.

| Status | When |
|--------|------|
| 400 | Bad input |
| 401 | Invalid OTP |
| 404 | User not found |

---

### 4.5 Get current user (auth me)

`GET /api/v1/auth/me`  
**Auth:** Bearer required

**Success 200** — private profile:

```json
{
  "id": "674a00000000000000000001",
  "phone_number": "3409086301",
  "country_code": "+92",
  "home_country": "PK",
  "home_region": "sg",
  "email": null,
  "email_verified": false,
  "username": "ahzaz",
  "display_name": "Ahzaz",
  "profile_image": null,
  "gender": null,
  "address": null,
  "created_at": "2026-11-26T07:00:00Z",
  "updated_at": "2026-11-26T07:30:00Z"
}
```

| Status | When |
|--------|------|
| 401 | Missing/invalid token |
| 404 | User not found |

---

### 4.6 Refresh tokens

`POST /api/v1/auth/refresh`  
**Auth:** No (refresh token in body)

**Request**

```json
{
  "refresh_token": "paste-refresh-token-here"
}
```

**Success 200**

```json
{
  "message": "...",
  "access_token": "<new jwt>",
  "refresh_token": "<new jwt>",
  "access_token_expires_at": "...",
  "refresh_token_expires_at": "..."
}
```

Refresh **rotates** both tokens. Always replace the stored pair.

| Status | When |
|--------|------|
| 400 | Bad body |
| 401 | Invalid / expired / revoked refresh |
| 403 | Session forbidden |
| 404 | Session not found |

---

### 4.7 Logout

`POST /api/v1/auth/logout`  
**Auth:** Bearer required

**Request**

```json
{
  "refresh_token": "paste-refresh-token-here"
}
```

**Success 200**

```json
{
  "message": "Logout successful"
}
```

Revokes that refresh session. Multiple devices can have separate sessions.

| Status | When |
|--------|------|
| 400 | Bad body |
| 401 | Bad access / refresh |
| 403 | Session not owned by this user |
| 404 | Session not found |

---

### 4.8 Bind email (optional)

`POST /api/v1/auth/email/bind`  
**Auth:** Bearer required

**Request**

```json
{
  "email": "you@example.com"
}
```

**Success 200**

```json
{
  "message": "...",
  "email": "you@example.com",
  "email_verified": false
}
```

| Status | When |
|--------|------|
| 400 | Invalid email |
| 404 | User not found |
| 409 | Already bound / already verified |
| 503 | SMTP not configured / send failed |

---

### 4.9 Verify email

`POST /api/v1/auth/email/verify`  
**Auth:** Bearer required

**Request**

```json
{
  "code": "123456"
}
```

**Success 200**

```json
{
  "message": "...",
  "email": "you@example.com",
  "email_verified": true
}
```

| Status | When |
|--------|------|
| 400 | Bad body |
| 401 | Bad / expired code / attempts exceeded |
| 404 | No pending email |

---

### 4.10 Resend email code

`POST /api/v1/auth/email/resend-code`  
**Auth:** Bearer required

**Request**

```json
{}
```

**Success 200** — same shape as bind/verify result (`message`, optional `email`, `email_verified`).

| Status | When |
|--------|------|
| 404 | No pending email |
| 409 | Resend limit / cooldown |
| 503 | SMTP failure |

Default email limits (server env): code TTL 10m, max attempts 5, max resends 5, cooldown 60s.

---

## 5. Profile

Same private profile document as `/auth/me`, with update + username check.

---

### 5.1 Get my profile

`GET /api/v1/profile/me`  
**Auth:** Bearer required

**Success 200** — same fields as §4.5.

---

### 5.2 Update my profile

`PATCH /api/v1/profile/me`  
**Auth:** Bearer required

**Request** (all fields optional except first-time create)

```json
{
  "username": "ahzaz",
  "display_name": "Ahzaz",
  "gender": "male",
  "address": "Karachi, Pakistan"
}
```

Also accepts **`multipart/form-data`** (for phone image upload) with the same text fields plus optional `file` (image). Example fields: `username`, `display_name`, `gender`, `address`, `file`.

**Rules**

| Field | Rule |
|-------|------|
| First create | Must send both `username` and `display_name` |
| `username` | 3–30 chars, `[a-z0-9_]`, stored lowercase |
| `gender` | `male` \| `female` \| `non_binary` \| `prefer_not_to_say` \| `other` |
| Avatar | Multipart field `file` (image only) — stored locally like chat media; `profile_image` becomes `/api/v1/media/public/{media_id}` |
| `profile_image` | Empty string clears avatar. Non-empty URL is **rejected** (upload `file` instead) |
| Empty `gender` / `address` | Clears that field |

`GET /api/v1/media/public/{media_id}` serves profile avatars for `<img src>` (profile-purpose images only).

**Success 200** — full `ProfileResponse`.

| Status | When |
|--------|------|
| 400 | Incomplete / invalid |
| 409 | Username taken |

---

### 5.3 Check username availability

`GET /api/v1/profile/username/check?username=ahzaz`  
**Auth:** Bearer required

**Success 200**

```json
{
  "username": "ahzaz",
  "available": true,
  "is_own": false,
  "message": "..."
}
```

`available` is also `true` when the username already belongs to the caller (`is_own: true`).

| Status | When |
|--------|------|
| 400 | Invalid username query |

---

## 6. Users (search)

### 6.1 Search by username **or** phone

`GET /api/v1/users/search`  
**Auth:** Bearer required

**Exactly one mode:**

```http
GET /api/v1/users/search?username=ahzaz
```

```http
GET /api/v1/users/search?country_code=%2B92&phone_number=3001234567
```

**Success 200** (public, privacy-safe — no phone/email/address)

```json
{
  "id": "674a00000000000000000001",
  "username": "ahzaz",
  "display_name": "Ahzaz",
  "profile_image": null
}
```

| Status | When |
|--------|------|
| 400 | Both modes, neither mode, or bad params |
| 404 | Not found, or searching yourself |

---

## 7. Friends

### How friendship works

```text
none → request_sent / request_received → friends
```

- Only **friends** can create a conversation and send messages.
- After unfriend, old chat history remains readable for participants, but `can_message` becomes `false`.
- **Blocking is not implemented.**

Request document statuses: `pending` | `accepted` | `rejected` | `cancelled` | `removed`.

Relationship API statuses: `none` | `request_sent` | `request_received` | `friends`.

---

### 7.1 Send friend request

`POST /api/v1/friends/requests`  
**Auth:** Bearer required

**Request**

```json
{
  "receiver_id": "674a00000000000000000001"
}
```

**Success 201**

```json
{
  "id": "674a00000000000000000002",
  "sender_id": "674a00000000000000000003",
  "receiver_id": "674a00000000000000000001",
  "status": "pending",
  "created_at": "2026-11-26T08:00:00Z",
  "updated_at": "2026-11-26T08:00:00Z"
}
```

| Status | When |
|--------|------|
| 400 | Self request / invalid id |
| 404 | User not found |
| 409 | Already friends / already pending |

**Special 409** if the other user already sent you a request:

```json
{
  "error": "incoming friend request already pending",
  "request_id": "674a00000000000000000002",
  "status": "request_received"
}
```

Use `request_id` to accept instead of sending again.

---

### 7.2 List received requests

`GET /api/v1/friends/requests/received`  
**Auth:** Bearer required

**Success 200**

```json
{
  "items": [
    {
      "id": "674a00000000000000000002",
      "sender_id": "674a00000000000000000003",
      "username": "bob",
      "display_name": "Bob",
      "profile_image": null,
      "created_at": "2026-11-26T08:00:00Z"
    }
  ]
}
```

---

### 7.3 List sent requests

`GET /api/v1/friends/requests/sent`  
**Auth:** Bearer required

**Success 200**

```json
{
  "items": [
    {
      "id": "674a00000000000000000004",
      "receiver_id": "674a00000000000000000001",
      "username": "alice",
      "display_name": "Alice",
      "profile_image": null,
      "created_at": "2026-11-26T08:05:00Z"
    }
  ]
}
```

---

### 7.4 Accept friend request

`POST /api/v1/friends/requests/{request_id}/accept`  
**Auth:** Bearer required  
**Body:** none

Caller must be the **receiver**. Request must be `pending`.

**Success 200** — `FriendRequestResponse` with `status: "accepted"`.

| Status | When |
|--------|------|
| 403 | Not the receiver |
| 404 | Request not found |
| 409 | Not pending |

---

### 7.5 Reject friend request

`POST /api/v1/friends/requests/{request_id}/reject`  
**Auth:** Bearer required  
**Body:** none

Caller must be the **receiver**.

**Success 200** — `FriendRequestResponse` with `status: "rejected"`.

Same error pattern as accept.

---

### 7.6 Cancel outgoing request

`DELETE /api/v1/friends/requests/{request_id}`  
**Auth:** Bearer required

Caller must be the **sender**.

**Success 200** — `FriendRequestResponse` with cancelled status.

| Status | When |
|--------|------|
| 403 | Not the sender |
| 404 | Not found |
| 409 | Not pending |

---

### 7.7 List friends

`GET /api/v1/friends?limit=20&offset=0`  
**Auth:** Bearer required

Default limit 20, max 100.

**Success 200**

```json
{
  "items": [
    {
      "id": "674a00000000000000000001",
      "username": "alice",
      "display_name": "Alice",
      "profile_image": null,
      "friends_since": "2026-11-26T08:10:00Z"
    }
  ],
  "limit": 20,
  "offset": 0,
  "total": 1
}
```

| Status | When |
|--------|------|
| 400 | Bad limit/offset |

---

### 7.8 Remove friend

`DELETE /api/v1/friends/{user_id}`  
**Auth:** Bearer required

**Success 200**

```json
{
  "message": "friendship removed"
}
```

| Status | When |
|--------|------|
| 404 | Friendship not found |

---

### 7.9 Friendship status

`GET /api/v1/friends/status/{user_id}`  
**Auth:** Bearer required

**Success 200**

```json
{
  "user_id": "674a00000000000000000001",
  "status": "friends",
  "request_id": null
}
```

`request_id` present when status is `request_sent` or `request_received`.

| Status | When |
|--------|------|
| 400 | Querying yourself |
| 404 | Other user not found |

---

## 8. Media

Media files are stored on the server (local disk today). Chat messages store only `media_id` + retrieval `url` path — never binary over WebSocket.

### Access rules

| Who | Can GET media? |
|-----|----------------|
| Uploader | Always |
| Other private-chat participant | Only after that media is attached to a message in their shared conversation |
| Anyone else | No (`403` / `404`) |

Unsent uploads stay owner-only.

---

### 8.1 Upload media

`POST /api/v1/media/upload`  
**Auth:** Bearer required  
**Body:** `multipart/form-data`  
**Field name:** `file` (required)

**Success 201**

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
| Max size | Default **5 MB** → `413` |
| Detection | File magic bytes (not filename / client MIME) |
| Image | JPEG, PNG, GIF, WebP → `category: "image"` |
| Video | MP4, MOV, WebM-video → `"video"` |
| Audio | MP3, WAV, M4A, OGG, WebM-audio → `"audio"` |
| Unsupported | `415` |
| Missing file | `400` |

`url` is a **relative API path**. Absolute URL = `{base}{url}`. Download still needs Bearer.

---

### 8.2 Get / download media

`GET /api/v1/media/{media_id}`  
**Auth:** Bearer required

**Success 200**

- Raw file bytes
- Headers include `Content-Type`, `Content-Length`
- `Cache-Control: private, no-store`

| Status | When |
|--------|------|
| 403 | Not allowed |
| 404 | Unknown media |

---

## 9. Chat (HTTP)

Private one-to-one and group conversations. Sender identity always comes from the access token.

### Important realtime note

| Path | Persists message? | Pushes live WS events? |
|------|-------------------|-------------------------|
| WebSocket send | Yes | Yes (`message.sent` / `message.new` / delivery) |
| HTTP send text/media | Yes | **No** live hub push |
| HTTP mark read | Yes | Yes (`message.read` fanout) |

For live chat UX, prefer WebSocket sends. HTTP send is fine for persistence/testing; clients should refresh history or use WS for live delivery.

### Message types

`text` | `image` | `video` | `audio`

### Message statuses

| Status | Meaning |
|--------|---------|
| `sent` | Saved; not confirmed delivered to a live socket |
| `delivered` | At least one live local delivery succeeded |
| `read` | Explicitly marked read |

Reconnect / history sync does **not** auto-mark delivered or read.

---

### 9.1 List conversations (inbox)

`GET /api/v1/chat/conversations?limit=20&offset=0`  
**Auth:** Bearer required

**Success 200**

```json
{
  "items": [
    {
      "conversation_id": "674b00000000000000000010",
      "type": "private",
      "participant": {
        "user_id": "674a00000000000000000001",
        "username": "alice",
        "display_name": "Alice",
        "profile_image": null,
        "online": true,
        "last_seen_at": null
      },
      "last_message": {
        "message_id": "674c00000000000000000020",
        "content": "Hello! How are you?",
        "message_type": "text",
        "sender_id": "674a00000000000000000002",
        "sender": {
          "user_id": "674a00000000000000000002",
          "username": "bob",
          "display_name": "Bob",
          "profile_image": "https://res.cloudinary.com/demo/image/upload/bob.jpg"
        },
        "created_at": "2026-11-26T07:10:00Z"
      },
      "unread_count": 2,
      "can_message": true
    }
  ],
  "limit": 20,
  "offset": 0,
  "total": 2
}
```

`last_message` may be `null`.  
`last_message.sender` has `display_name` / `username` / `profile_image` so group inbox can show who sent the preview.  
`can_message: false` after unfriend (history still listable if conversation exists).  
Media last messages may include `media_id` / `duration_seconds`.

Group rows use `type: "group"` with `name`, `description`, `image_media_id` / `image_url`, `members_count`, `my_role` and omit `participant`. Private rows keep `participant`.

| Status | When |
|--------|------|
| 400 | Bad pagination |

---

### 9.2 Create or get private conversation

`POST /api/v1/chat/conversations`  
**Auth:** Bearer required

**Request**

```json
{
  "receiver_id": "674a00000000000000000001"
}
```

**Success 201** (created) or **200** (already exists)

```json
{
  "id": "674b00000000000000000010",
  "type": "private",
  "participants": [
    "674a00000000000000000001",
    "674a00000000000000000002"
  ],
  "created_at": "2026-11-26T07:00:00Z",
  "updated_at": "2026-11-26T07:00:00Z",
  "created": true,
  "can_message": true
}
```

| Status | When |
|--------|------|
| 400 | Self / invalid id |
| 403 | Not friends |
| 404 | User not found |

---

### 9.3 Get message history

`GET /api/v1/chat/conversations/{conversation_id}/messages?limit=20`  
`GET /api/v1/chat/conversations/{conversation_id}/messages?limit=20&cursor={opaque}`  
**Auth:** Bearer required

- Omit `cursor` for cold start (first page).
- Pass a message’s `cursor` to fetch messages **after** it (offline catch-up).
- While `has_more`, follow `next_cursor`.

**Success 200**

```json
{
  "items": [
    {
      "message_id": "674c00000000000000000020",
      "conversation_id": "674b00000000000000000010",
      "sender_id": "674a00000000000000000002",
      "sender": {
        "user_id": "674a00000000000000000002",
        "username": "bob",
        "display_name": "Bob",
        "profile_image": "https://res.cloudinary.com/demo/image/upload/bob.jpg"
      },
      "receiver_id": "674a00000000000000000001",
      "message_type": "text",
      "content": "Hello! How are you?",
      "status": "sent",
      "created_at": "2026-11-26T07:10:00Z",
      "cursor": "<opaque-token>"
    }
  ],
  "limit": 20,
  "next_cursor": null,
  "has_more": false,
  "can_message": true,
  "online": false,
  "last_seen_at": "2026-11-26T11:30:00Z"
}
```

Each item includes `sender` (`user_id`, `username`, `display_name`, `profile_image`) for chat UI. Media history items may also include `media_id`, `url`, `duration_seconds`.

| Status | When |
|--------|------|
| 400 | Bad cursor / limit |
| 403 | Not a participant |
| 404 | Conversation not found |

---

### 9.4 Send text message (HTTP)

`POST /api/v1/chat/conversations/{conversation_id}/messages`  
**Auth:** Bearer required

**Request**

```json
{
  "content": "Hello! How are you?"
}
```

Max content length: **5000** characters.

**Success 201**

```json
{
  "id": "674c00000000000000000020",
  "conversation_id": "674b00000000000000000010",
  "sender_id": "674a00000000000000000002",
  "sender": {
    "user_id": "674a00000000000000000002",
    "username": "bob",
    "display_name": "Bob",
    "profile_image": "https://res.cloudinary.com/demo/image/upload/bob.jpg"
  },
  "receiver_id": "674a00000000000000000001",
  "message_type": "text",
  "content": "Hello! How are you?",
  "status": "sent",
  "created_at": "2026-11-26T07:10:00Z",
  "updated_at": "2026-11-26T07:10:00Z"
}
```

| Status | When |
|--------|------|
| 400 | Empty/too long content |
| 403 | Not friends / not participant |
| 404 | Conversation not found |

---

### 9.5 Send media message (HTTP)

`POST /api/v1/chat/conversations/{conversation_id}/messages/media`  
**Auth:** Bearer required

**Image**

```json
{
  "media_id": "674d00000000000000000001",
  "type": "image"
}
```

**Video**

```json
{
  "media_id": "674d00000000000000000002",
  "type": "video"
}
```

**Audio / voice note**

```json
{
  "media_id": "674d00000000000000000003",
  "type": "audio",
  "duration_seconds": 18
}
```

`type` must be `image` | `video` | `audio`.  
`media_id` must belong to the sender and match category.  
`duration_seconds` optional for audio only; integer **1–600**.

**Success 201** (example image)

```json
{
  "id": "674c00000000000000000030",
  "conversation_id": "674b00000000000000000010",
  "sender_id": "674a00000000000000000002",
  "receiver_id": "674a00000000000000000001",
  "message_type": "image",
  "content": "",
  "media_id": "674d00000000000000000001",
  "url": "/api/v1/media/674d00000000000000000001",
  "status": "sent",
  "created_at": "2026-11-26T07:11:00Z",
  "updated_at": "2026-11-26T07:11:00Z"
}
```

| Status | When |
|--------|------|
| 400 | Bad type / duration / media mismatch |
| 403 | Not owner of media / not friends / not participant |
| 404 | Media or conversation not found |

---

### 9.6 Mark messages read (HTTP)

`POST /api/v1/chat/conversations/{conversation_id}/read`  
**Auth:** Bearer required

**Request**

```json
{
  "message_ids": [
    "674c00000000000000000020",
    "674c00000000000000000021"
  ]
}
```

Max **100** IDs per call.

**Success 200**

```json
{
  "conversation_id": "674b00000000000000000010",
  "message_ids": [
    "674c00000000000000000020",
    "674c00000000000000000021"
  ],
  "read_at": "2026-11-26T09:05:00Z",
  "unread_count": 1
}
```

Also fans out WebSocket `message.read` to sender and reader when hub is available.

| Status | When |
|--------|------|
| 400 | Bad / empty / too many IDs |
| 403 | Not a participant |
| 404 | Conversation not found |

---

### 9.7 Total unread count

`GET /api/v1/chat/unread-count`  
**Auth:** Bearer required

**Success 200**

```json
{
  "total_unread": 12
}
```

Unread = private messages where you are the receiver and `status != "read"`, plus unread group receipts for your user.

---

### 9.8 Groups

Group conversations reuse the same message history / send / read / unread routes as private chats (`/api/v1/chat/conversations/{id}/...`). Membership and metadata use dedicated `/api/v1/chat/groups` routes.

**Rules**

| Action | Who |
|--------|-----|
| Create | Any authenticated user; invitees must be friends of the creator |
| View / send / history / read | Active member |
| Update name/description/image, add/remove members, change roles | Admin |
| Leave / remove | Soft-leave: user stays on `participants` so the group remains in `GET /conversations` with `can_message: false` (same pattern as unfriend). Sole admin leave auto-promotes earliest remaining active member; last active member leave sets `active: false` |

Limits: max 50 members; name 1–100 chars; description 0–500 chars; optional image via existing media upload (`image` category).

**Create** `POST /api/v1/chat/groups`

```json
{
  "name": "Trip",
  "description": "Weekend plans",
  "image_media_id": "674d00000000000000000001",
  "member_ids": ["674a00000000000000000003"]
}
```

**Get** `GET /api/v1/chat/groups/{conversation_id}`  
**Update** `PATCH /api/v1/chat/groups/{conversation_id}` — body may include `name`, `description`, `image_media_id`, `clear_image`  
**Add members** `POST /api/v1/chat/groups/{conversation_id}/members` — `{ "member_ids": ["..."] }` (friends of acting admin)  
**Remove member** `DELETE /api/v1/chat/groups/{conversation_id}/members/{user_id}`  
**Leave** `POST /api/v1/chat/groups/{conversation_id}/leave`  
**Set role** `POST /api/v1/chat/groups/{conversation_id}/members/{user_id}/role` — `{ "role": "admin" | "member" }`

Group messages omit `receiver_id`. Delivered/read receipts are per-member (`message_receipts`); WS `message.delivered` / `message.read` include `user_id` for the member who delivered/read. Total unread = private + group.

Membership mutations fan out WebSocket `group.updated`, `group.member_added`, `group.member_removed`, or `group.member_left`.

---

## 10. Chat (WebSocket)

### Connect

```http
GET /api/v1/chat/ws?token=<access_token>
```

Or `Authorization: Bearer <access_token>` on the upgrade request.

| Env | URL |
|-----|-----|
| Local | `ws://127.0.0.1:8080/api/v1/chat/ws?token=...` |
| Production | `wss://iuqt.novainpk.com/api/v1/chat/ws?token=...` |

Failed auth → HTTP **401** (no upgrade).

Envelope format:

```json
{ "type": "<event>", "data": { } }
```

Errors:

```json
{
  "type": "error",
  "error": {
    "code": "forbidden",
    "message": "..."
  }
}
```

Error codes: `invalid_event`, `invalid_payload`, `unsupported_event`, `invalid_input`, `not_found`, `forbidden`, `internal_error`.

---

### 10.1 Client → server events

#### Send text

```json
{
  "type": "message.send",
  "data": {
    "conversation_id": "674b00000000000000000010",
    "content": "Hello"
  }
}
```

#### Send image

```json
{
  "type": "message.send_image",
  "data": {
    "conversation_id": "674b00000000000000000010",
    "media_id": "674d00000000000000000001"
  }
}
```

#### Send video

```json
{
  "type": "message.send_video",
  "data": {
    "conversation_id": "674b00000000000000000010",
    "media_id": "674d00000000000000000002"
  }
}
```

#### Send audio

```json
{
  "type": "message.send_audio",
  "data": {
    "conversation_id": "674b00000000000000000010",
    "media_id": "674d00000000000000000003",
    "duration_seconds": 18
  }
}
```

#### Mark read

```json
{
  "type": "message.read",
  "data": {
    "conversation_id": "674b00000000000000000010",
    "message_ids": ["674c00000000000000000020"]
  }
}
```

---

### 10.2 Server → client events

#### `connection.ready` (first event after connect)

```json
{
  "type": "connection.ready",
  "data": {
    "connection_id": "674d00000000000000000001",
    "user_id": "674a00000000000000000002",
    "server_time": "2026-11-26T10:00:00Z",
    "sync": {
      "history_path": "/api/v1/chat/conversations/{conversation_id}/messages",
      "conversations_path": "/api/v1/chat/conversations",
      "use_cursor": true,
      "dedupe_by": "message_id"
    }
  }
}
```

#### `message.sent` (to sender)

```json
{
  "type": "message.sent",
  "data": {
    "id": "674c00000000000000000020",
    "conversation_id": "674b00000000000000000010",
    "sender_id": "674a00000000000000000002",
    "sender": {
      "user_id": "674a00000000000000000002",
      "username": "bob",
      "display_name": "Bob",
      "profile_image": "https://res.cloudinary.com/demo/image/upload/bob.jpg"
    },
    "receiver_id": "674a00000000000000000001",
    "message_type": "text",
    "content": "Hello",
    "status": "sent",
    "created_at": "2026-11-26T09:00:00Z",
    "updated_at": "2026-11-26T09:00:00Z"
  }
}
```

Media sends include `media_id`, `url`, and optionally `duration_seconds`.

#### `message.new` (to receiver)

```json
{
  "type": "message.new",
  "data": {
    "id": "674c00000000000000000020",
    "conversation_id": "674b00000000000000000010",
    "sender_id": "674a00000000000000000002",
    "sender": {
      "user_id": "674a00000000000000000002",
      "username": "bob",
      "display_name": "Bob",
      "profile_image": "https://res.cloudinary.com/demo/image/upload/bob.jpg"
    },
    "receiver_id": "674a00000000000000000001",
    "message_type": "text",
    "content": "Hello",
    "status": "sent",
    "created_at": "2026-11-26T09:00:00Z",
    "updated_at": "2026-11-26T09:00:00Z",
    "unread_count": 3,
    "cursor": "MjAyNi0xMS0yNlQwOTowMDowMC4wMDAwMDAwMDBafDY3NGMwMDAwMDAwMDAwMDAwMDAwMDAyMA"
  }
}
```

#### `message.delivered` (to sender)

```json
{
  "type": "message.delivered",
  "data": {
    "conversation_id": "674b00000000000000000010",
    "message_id": "674c00000000000000000020",
    "delivered_at": "2026-11-26T09:00:01Z"
  }
}
```

Only when at least one live local delivery of `message.new` succeeded.

#### `message.read`

```json
{
  "type": "message.read",
  "data": {
    "conversation_id": "674b00000000000000000010",
    "message_ids": [
      "674c00000000000000000020",
      "674c00000000000000000021"
    ],
    "read_at": "2026-11-26T09:05:00Z",
    "unread_count": 1
  }
}
```

#### `presence.update` (to friends)

```json
{
  "type": "presence.update",
  "data": {
    "user_id": "674a00000000000000000001",
    "online": false,
    "last_seen_at": "2026-11-26T12:00:00Z"
  }
}
```

While online: `"online": true`, `"last_seen_at": null`.

---

## 11. Offline sync & presence

### Offline sync (how catch-up works)

Messages are always saved in MongoDB first. WebSocket delivery is for online users on this API process.

Recommended sequence:

1. Connect WebSocket → receive `connection.ready`.
2. Buffer live events while catching up.
3. `GET /api/v1/chat/conversations`.
4. For each conversation, page history with `?cursor=<last_cursor>`.
5. Merge history + live events; **dedupe by message id**.
6. Store the latest `cursor` per conversation.
7. Do **not** auto-mark delivered/read on reconnect.
8. When the user opens a chat, send explicit `message.read`.

### Presence

| Event | Behavior |
|-------|----------|
| User connects WS | Friends get `presence.update` online |
| User’s last socket closes | `last_seen_at` saved; friends get offline update |
| Conversation list / history | Include `online` + `last_seen_at` |

Multi-device: user stays online until all their sockets disconnect.

---

## 12. Complete endpoint index

Every implemented HTTP route:

| # | Method | Path | Auth |
|---|--------|------|------|
| 1 | GET | `/` | No |
| 2 | POST | `/api/v1/auth/register` | No |
| 3 | POST | `/api/v1/auth/register/verify` | No |
| 4 | POST | `/api/v1/auth/login` | No |
| 5 | POST | `/api/v1/auth/login/verify` | No |
| 6 | GET | `/api/v1/auth/me` | Bearer |
| 7 | POST | `/api/v1/auth/refresh` | No (refresh in body) |
| 8 | POST | `/api/v1/auth/logout` | Bearer |
| 9 | POST | `/api/v1/auth/email/bind` | Bearer |
| 10 | POST | `/api/v1/auth/email/verify` | Bearer |
| 11 | POST | `/api/v1/auth/email/resend-code` | Bearer |
| 12 | GET | `/api/v1/profile/me` | Bearer |
| 13 | PATCH | `/api/v1/profile/me` | Bearer (JSON or multipart with optional `file`) |
| 14 | GET | `/api/v1/profile/username/check` | Bearer |
| 15 | GET | `/api/v1/users/search` | Bearer |
| 16 | POST | `/api/v1/friends/requests` | Bearer |
| 17 | GET | `/api/v1/friends/requests/received` | Bearer |
| 18 | GET | `/api/v1/friends/requests/sent` | Bearer |
| 19 | POST | `/api/v1/friends/requests/{request_id}/accept` | Bearer |
| 20 | POST | `/api/v1/friends/requests/{request_id}/reject` | Bearer |
| 21 | DELETE | `/api/v1/friends/requests/{request_id}` | Bearer |
| 22 | GET | `/api/v1/friends` | Bearer |
| 23 | DELETE | `/api/v1/friends/{user_id}` | Bearer |
| 24 | GET | `/api/v1/friends/status/{user_id}` | Bearer |
| 25 | POST | `/api/v1/media/upload` | Bearer |
| 25a | GET | `/api/v1/media/public/{media_id}` | Public (profile avatars only) |
| 26 | GET | `/api/v1/media/{media_id}` | Bearer |
| 27 | GET | `/api/v1/chat/conversations` | Bearer |
| 28 | POST | `/api/v1/chat/conversations` | Bearer |
| 29 | GET | `/api/v1/chat/conversations/{conversation_id}/messages` | Bearer |
| 30 | POST | `/api/v1/chat/conversations/{conversation_id}/messages` | Bearer |
| 31 | POST | `/api/v1/chat/conversations/{conversation_id}/messages/media` | Bearer |
| 32 | POST | `/api/v1/chat/conversations/{conversation_id}/read` | Bearer |
| 33 | GET | `/api/v1/chat/unread-count` | Bearer |
| 34 | GET | `/api/v1/chat/ws` | Token (WebSocket upgrade) |
| 35 | POST | `/api/v1/chat/groups` | Bearer |
| 36 | GET | `/api/v1/chat/groups/{conversation_id}` | Bearer |
| 37 | PATCH | `/api/v1/chat/groups/{conversation_id}` | Bearer |
| 38 | POST | `/api/v1/chat/groups/{conversation_id}/members` | Bearer |
| 39 | DELETE | `/api/v1/chat/groups/{conversation_id}/members/{user_id}` | Bearer |
| 40 | POST | `/api/v1/chat/groups/{conversation_id}/leave` | Bearer |
| 41 | POST | `/api/v1/chat/groups/{conversation_id}/members/{user_id}/role` | Bearer |
| 42 | POST | `/api/v1/calls` | Bearer |
| 43 | POST | `/api/v1/calls/group` | Bearer |
| 44 | GET | `/api/v1/calls/active` | Bearer |
| 45 | GET | `/api/v1/calls/history` | Bearer |
| 46 | GET | `/api/v1/calls/{call_id}` | Bearer |
| 47 | POST | `/api/v1/calls/{call_id}/accept` | Bearer |
| 48 | POST | `/api/v1/calls/{call_id}/join` | Bearer |
| 48a | POST | `/api/v1/calls/{call_id}/participants` | Bearer |
| 49 | POST | `/api/v1/calls/{call_id}/decline` | Bearer |
| 50 | POST | `/api/v1/calls/{call_id}/cancel` | Bearer |
| 51 | POST | `/api/v1/calls/{call_id}/leave` | Bearer |
| 52 | POST | `/api/v1/calls/{call_id}/end` | Bearer |
| 53 | POST | `/api/v1/calls/{call_id}/token` | Bearer |
| 54 | POST | `/api/v1/calls/{call_id}/media-mode` | Bearer |
| 55 | POST | `/api/v1/calls/{call_id}/signal` | Bearer |
| 56 | POST | `/api/v1/livekit/webhook` | LiveKit signature |
| 57 | POST | `/api/v1/devices` | Bearer |
| 58 | GET | `/api/v1/devices` | Bearer |
| 59 | DELETE | `/api/v1/devices/{device_id}` | Bearer |

### WebSocket event index

| Direction | `type` |
|-----------|--------|
| Client → server | `message.send` |
| Client → server | `message.send_image` |
| Client → server | `message.send_video` |
| Client → server | `message.send_audio` |
| Client → server | `message.read` |
| Server → client | `connection.ready` |
| Server → client | `message.sent` |
| Server → client | `message.new` |
| Server → client | `message.delivered` |
| Server → client | `message.read` |
| Server → client | `presence.update` |
| Server → client | `group.updated` |
| Server → client | `group.member_added` |
| Server → client | `group.member_removed` |
| Server → client | `group.member_left` |
| Server → client | `call.incoming` / `call.ringing` / `call.accepted` / `call.declined` / `call.cancelled` / `call.busy` / `call.missed` / `call.started` / `call.ended` |
| Server → client | `call.participant_*` / `call.mute_changed` / `call.camera_changed` / `call.media_mode_changed` / `call.updated` |
| Server → client | `error` |

---

## 13. Voice & video calls (LiveKit)

Full design: `docs/LIVEKIT_CALLING_PLAN.md`.

**Rules:** Friends for 1:1; active group members for group. Local vs international is classified from `home_country` but **not restricted**. Same LiveKit project for both. Auth: Bearer access JWT (except webhook).

**Env (backend only):** `LIVEKIT_URL`, `LIVEKIT_API_KEY`, `LIVEKIT_API_SECRET`, optional `LIVEKIT_TOKEN_TTL`, `CALL_RING_TIMEOUT`, `CALL_DISCONNECT_GRACE`. Push: `FCM_CREDENTIALS_FILE`, `FCM_PROJECT_ID` (optional; without them push is logged only).

### Start private call

`POST /api/v1/calls`

```json
{ "callee_id": "<ObjectID>", "media_mode": "voice|video", "client_request_id": "optional" }
```

**201:** `{ "call": {...}, "livekit": { "url", "token", "room_name" } }`  
**Errors:** 400 · 403 not friends · 404 · 409 busy · 502 LiveKit unavailable  

Busy callee: call is stored as `ended` / `busy` (no LiveKit block for caller).

### Start group call

`POST /api/v1/calls/group`

```json
{ "conversation_id": "<group id>", "media_mode": "voice|video", "invitee_ids": [], "client_request_id": "optional" }
```

Default invitees = all other active members. Starter is joined; others ring.

### Shared actions

| Method | Path | Who |
|--------|------|-----|
| POST | `/api/v1/calls/{id}/accept` | Private callee |
| POST | `/api/v1/calls/{id}/join` | Group invitee |
| POST | `/api/v1/calls/{id}/participants` | Joined member — `{ "user_ids": ["..."] }`; active private call converts to ad-hoc conference (`type=group`, same LiveKit room) |
| POST | `/api/v1/calls/{id}/decline` | Invitee |
| POST | `/api/v1/calls/{id}/cancel` | Starter (ringing / no other joined) |
| POST | `/api/v1/calls/{id}/leave` | Group joined member |
| POST | `/api/v1/calls/{id}/end` | Private either; group starter or group admin |
| POST | `/api/v1/calls/{id}/token` | Joined participant (reconnect) |
| POST | `/api/v1/calls/{id}/media-mode` | `{ "media_mode": "voice\|video" }` |
| POST | `/api/v1/calls/{id}/signal` | `{ "muted"?, "camera_on"? }` |
| GET | `/api/v1/calls/{id}` | Participant |
| GET | `/api/v1/calls/active` | `{ "call": null\|Call, "livekit": null\|{url,token,room_name} }` — token present only when the actor is already **joined** |
| GET | `/api/v1/calls/history?filter=&limit=&offset=` | `missed\|incoming\|outgoing\|group` |

### LiveKit webhook

`POST /api/v1/livekit/webhook` — **no** user JWT; LiveKit signature verified with API key/secret. Configure this HTTPS URL in LiveKit Cloud (e.g. `https://iuqt.novainpk.com/api/v1/livekit/webhook`).

Handled events: `participant_left` / `participant_disconnected` (WS notify only — Mongo stay joined so clients can remint tokens); `room_finished` (end call as `disconnected`). Duplicate event IDs are ignored.

On WS `connection.ready`, clients should `GET /api/v1/calls/active` to restore ringing/active state (and LiveKit credentials when already joined).

---

## 14. Devices (FCM tokens)

| Method | Path | Body |
|--------|------|------|
| POST | `/api/v1/devices` | `{ "device_id", "token", "platform": "ios\|android" }` |
| GET | `/api/v1/devices` | — |
| DELETE | `/api/v1/devices/{device_id}` | — |

Requires Bearer JWT. When `FCM_CREDENTIALS_FILE` and `FCM_PROJECT_ID` are set, the API sends data-only high-priority FCM messages via Firebase Admin SDK on incoming / cancelled / ended / missed calls. Invalid or unregistered tokens are deleted. Without those env vars, device registration still works and push attempts are logged only (`LoggingPush`). Firebase credentials are never returned by APIs.

---

## 15. Not implemented yet

These are **not** available as APIs today:

| Area | Status |
|------|--------|
| Live streaming rooms | Not implemented (calls use LiveKit; streaming is separate) |
| Block / unblock users | Not implemented |
| Cloudinary upload API | Removed — profile photos upload via multipart `file` on `PATCH /api/v1/profile/me` |
| Cross-region NATS fanout | Not wired into current API process |
| Production SMS OTP | Fixed development OTP only |
| Password / forgot password | Out of scope |
| Edit / delete message | No APIs |
| Typing indicators | No events |
| Country unlock / paid international | **Not required** for calling (calls allowed for all friends/members) |

---

## Related files

| File | Purpose |
|------|---------|
| `postman.json` | Importable request collection |
| `docs/LIVEKIT_CALLING_PLAN.md` | Calling design / state machines |
| `docs/FLUTTER_IMPLEMENTATION_GUIDE.md` | Flutter client build guide (separate from this API doc) |
| `docs/PROJECT_CONTEXT.md` | Product / tech context |
| `docs/SERVER_DEPLOY_GUIDE.md` | Deploy / production host |
| `docs/reference/architecture-document-en.md` | Longer-term architecture reference |
