# IUQT Complete API Documentation

Human-readable guide to **every HTTP and WebSocket API** in this project.  
Format for each API: **endpoint → payload → response → how it behaves**.

| | |
|--|--|
| **Production** | `https://iuqt.novainpk.com` |
| **Local** | `http://127.0.0.1:8080` |
| **WebSocket** | `wss://iuqt.novainpk.com/api/v1/chat/ws` (local: `ws://127.0.0.1:8080/api/v1/chat/ws`) |
| **Auth header** | `Authorization: Bearer <access_token>` |
| **Dev OTP** | `123456` (fixed; phone login has no password) |
| **Errors** | `{ "error": "human readable message" }` |

**Calling deep-dive:** `docs/CALLING_API_FLUTTER.md`  
**Postman:** `postman.json`

---

## Contents

1. [Conventions](#1-conventions)
2. [Health](#2-health)
2b. [Countries](#2b-countries)
3. [Auth](#3-auth)
4. [Profile & users](#4-profile--users)
5. [Friends](#5-friends)
6. [Media](#6-media)
7. [Chat HTTP](#7-chat-http)
8. [Groups](#8-groups)
9. [Chat WebSocket](#9-chat-websocket)
10. [Calls (LiveKit)](#10-calls-livekit)
11. [Devices (FCM)](#11-devices-fcm)
12. [Complete endpoint index](#12-complete-endpoint-index)

---

## 1. Conventions

- All business APIs under `/api/v1/...`.
- Protected routes need Bearer access JWT.
- WebSocket accepts Bearer header **or** `?token=<access_token>`.
- JSON bodies use `Content-Type: application/json` unless multipart upload.
- IDs are MongoDB ObjectId hex strings (24 chars).
- Profile / avatar images may be relative paths like `/api/v1/media/public/{id}` — prefix with API base URL for display.
- Common HTTP: `400` invalid · `401` unauthorized · `403` forbidden · `404` not found · `409` conflict · `413` too large · `415` unsupported media · `502` upstream (e.g. LiveKit) · `500` server

---

## 2. Health

### API 1 — Health check

**Endpoint:** `GET /`  
**Auth:** none  
**Payload:** none

**Response — 200**

```json
{ "message": "server is running" }
```

**How it behaves:** Confirms the HTTP process is up (behind Nginx in production).

---

## 2b. Countries

### API 1b — List countries (phone dial codes)

**Endpoint:** `GET /api/v1/countries`  
**Auth:** none  
**Payload:** none

**Response — 200:** same JSON array as `data/countries.json`

```json
[
  {
    "country_name": "Pakistan",
    "country_code": "PK",
    "phone_code": "+92",
    "flag": "https://flagcdn.com/pk.svg"
  }
]
```

**How it behaves:** Public catalog for login/register country pickers. Embedded in the API binary; returns the raw countries list (name, ISO code, phone dial code, flag URL).

---

## 3. Auth

### API 2 — Start registration

**Endpoint:** `POST /api/v1/auth/register`  
**Auth:** none

**Payload**

```json
{
  "phone": "3001234567",
  "country_code": "+92"
}
```

- Phone: digits only, **without** country code (7–15 digits).
- Country code: must start with `+`.

**Response — 200**

```json
{
  "phone": "3001234567",
  "country_code": "+92",
  "home_country": "PK",
  "home_region": "...",
  "message": "..."
}
```

**How it behaves:** Validates phone, derives home country/region, prepares registration OTP. Does **not** create the user yet. Dev OTP is always `123456`.

---

### API 3 — Verify registration

**Endpoint:** `POST /api/v1/auth/register/verify`  
**Auth:** none

**Payload**

```json
{
  "phone": "3001234567",
  "country_code": "+92",
  "otp": "123456"
}
```

**Response — 201**

```json
{
  "message": "Registration successful",
  "user": {
    "id": "...",
    "phone_number": "3001234567",
    "country_code": "+92",
    "home_country": "PK",
    "home_region": "...",
    "email_verified": false,
    "created_at": "...",
    "updated_at": "..."
  }
}
```

**How it behaves:** Verifies OTP and creates the user. Then client should **login** to get tokens (or follow product flow that issues session). Duplicate phone → error.

---

### API 4 — Start login

**Endpoint:** `POST /api/v1/auth/login`  
**Auth:** none

**Payload**

```json
{
  "phone": "3001234567",
  "country_code": "+92"
}
```

**Response — 200**

```json
{
  "phone": "3001234567",
  "country_code": "+92",
  "message": "..."
}
```

**How it behaves:** User must already exist. Prepares login OTP (`123456` in dev).

---

### API 5 — Verify login

**Endpoint:** `POST /api/v1/auth/login/verify`  
**Auth:** none

**Payload**

```json
{
  "phone": "3001234567",
  "country_code": "+92",
  "otp": "123456"
}
```

**Response — 200**

```json
{
  "message": "...",
  "access_token": "...",
  "refresh_token": "...",
  "access_token_expires_at": "...",
  "refresh_token_expires_at": "...",
  "user": { "id": "...", "phone_number": "...", "...": "..." }
}
```

**How it behaves:** Issues JWT access + refresh session. Store both on device. Use access for APIs; refresh when access expires.

---

### API 6 — Refresh tokens

**Endpoint:** `POST /api/v1/auth/refresh`  
**Auth:** none (refresh in body)

**Payload**

```json
{ "refresh_token": "..." }
```

**Response — 200**

```json
{
  "message": "...",
  "access_token": "...",
  "refresh_token": "...",
  "access_token_expires_at": "...",
  "refresh_token_expires_at": "..."
}
```

**How it behaves:** Rotates/issues new tokens for a valid refresh session. On failure, clear local session and send user to login.

---

### API 7 — Get auth me

**Endpoint:** `GET /api/v1/auth/me`  
**Auth:** Bearer  
**Payload:** none

**Response — 200** — private profile (same family as profile/me):

```json
{
  "id": "...",
  "phone_number": "...",
  "country_code": "+92",
  "home_country": "PK",
  "home_region": "...",
  "email": null,
  "email_verified": false,
  "username": "alice",
  "display_name": "Alice",
  "profile_image": null,
  "gender": null,
  "address": null,
  "created_at": "...",
  "updated_at": "..."
}
```

**How it behaves:** Returns the logged-in user document view. Prefer `/profile/me` for profile edits; both are owner-private.

---

### API 8 — Logout

**Endpoint:** `POST /api/v1/auth/logout`  
**Auth:** Bearer

**Payload**

```json
{ "refresh_token": "..." }
```

**Response — 200**

```json
{ "message": "..." }
```

**How it behaves:** Invalidates the refresh session. Clear local tokens after success (or always clear locally).

---

### API 9 — Bind email

**Endpoint:** `POST /api/v1/auth/email/bind`  
**Auth:** Bearer

**Payload**

```json
{ "email": "user@example.com" }
```

**Response — 200**

```json
{
  "message": "...",
  "email": "user@example.com",
  "email_verified": false
}
```

**How it behaves:** Saves email (unverified) and sends verification code via SMTP when configured. Email is **never** used for login.

---

### API 10 — Verify email

**Endpoint:** `POST /api/v1/auth/email/verify`  
**Auth:** Bearer

**Payload**

```json
{ "code": "123456" }
```

**Response — 200**

```json
{
  "message": "...",
  "email": "user@example.com",
  "email_verified": true
}
```

**How it behaves:** Marks email verified when code matches.

---

### API 11 — Resend email code

**Endpoint:** `POST /api/v1/auth/email/resend-code`  
**Auth:** Bearer  
**Payload:** none (or empty JSON)

**Response — 200**

```json
{ "message": "...", "email": "...", "email_verified": false }
```

**How it behaves:** Resends verification code for the currently bound email.

---

## 4. Profile & users

### API 12 — Get my profile

**Endpoint:** `GET /api/v1/profile/me`  
**Auth:** Bearer  
**Payload:** none

**Response — 200**

```json
{
  "id": "...",
  "phone_number": "...",
  "country_code": "+92",
  "home_country": "PK",
  "home_region": "...",
  "email": null,
  "email_verified": false,
  "username": "alice",
  "display_name": "Alice",
  "profile_image": "/api/v1/media/public/...",
  "profile_image_media_id": "...",
  "gender": "male",
  "address": "Karachi",
  "created_at": "...",
  "updated_at": "..."
}
```

**How it behaves:** Owner-private profile. Same fields used across app “me” screens.

---

### API 13 — Update my profile (JSON or multipart avatar)

**Endpoint:** `PATCH /api/v1/profile/me`  
**Auth:** Bearer

**Payload (JSON)**

```json
{
  "username": "alice",
  "display_name": "Alice",
  "gender": "male",
  "address": "Karachi, Pakistan",
  "profile_image": ""
}
```

**Payload (multipart)** — for phone image upload  
Fields: `username`, `display_name`, `gender`, `address`, `profile_image`, `file` (image)

**Response — 200:** full profile (same as GET)

**How it behaves**

| Field | Rule |
|-------|------|
| First create | Must send both `username` and `display_name` |
| `username` | 3–30 chars `[a-z0-9_]`, stored lowercase; `409` if taken |
| `gender` | `male` \| `female` \| `non_binary` \| `prefer_not_to_say` \| `other` |
| Avatar | Multipart `file` (image). Stored locally; `profile_image` becomes `/api/v1/media/public/{media_id}` |
| `profile_image` | Empty string clears avatar. Non-empty URL is **rejected** |
| Empty `gender` / `address` | Clears that field |

**Do not** send external image URLs. Upload `file` instead.

---

### API 14 — Check username availability

**Endpoint:** `GET /api/v1/profile/username/check?username=alice`  
**Auth:** Bearer  
**Payload:** none

**Response — 200**

```json
{
  "username": "alice",
  "available": true,
  "is_own": false,
  "message": "..."
}
```

**How it behaves:** `available` is also `true` when the name already belongs to you (`is_own: true`).

---

### API 15 — Search users

**Endpoint:** `GET /api/v1/users/search`  
**Auth:** Bearer

**Query (exactly one mode)**

- By username: `?username=alice`
- By phone: `?country_code=+92&phone_number=3001234567`

**Response — 200** (public user; never phone/email/address)

```json
{
  "id": "...",
  "username": "alice",
  "display_name": "Alice",
  "profile_image": null
}
```

**How it behaves:** Finds another user. Does **not** return yourself. Used before sending friend requests.

---

## 5. Friends

### API 16 — Send friend request

**Endpoint:** `POST /api/v1/friends/requests`  
**Auth:** Bearer

**Payload**

```json
{ "receiver_id": "<user ObjectId>" }
```

**Response — 201**

```json
{
  "id": "...",
  "sender_id": "...",
  "receiver_id": "...",
  "status": "pending",
  "created_at": "...",
  "updated_at": "..."
}
```

**How it behaves:** Creates pending request. Cannot request self; conflicts if already friends / pending. Forbidden if either user has blocked the other. Some errors may include extra fields for UI.

---

### API 17 — List received requests

**Endpoint:** `GET /api/v1/friends/requests/received`  
**Auth:** Bearer  
**Payload:** none

**Response — 200**

```json
{
  "items": [
    {
      "id": "...",
      "sender_id": "...",
      "username": "bob",
      "display_name": "Bob",
      "profile_image": null,
      "created_at": "..."
    }
  ]
}
```

*(Wrapped as list response — items array.)*

**How it behaves:** Pending requests **to you**.

---

### API 18 — List sent requests

**Endpoint:** `GET /api/v1/friends/requests/sent`  
**Auth:** Bearer  
**Payload:** none

**Response — 200**

```json
{
  "items": [
    {
      "id": "...",
      "receiver_id": "...",
      "username": "carol",
      "display_name": "Carol",
      "profile_image": null,
      "created_at": "..."
    }
  ]
}
```

**How it behaves:** Pending requests **you sent**.

---

### API 19 — Accept friend request

**Endpoint:** `POST /api/v1/friends/requests/{request_id}/accept`  
**Auth:** Bearer  
**Payload:** none

**Response — 200:** friend request object (status accepted / friendship created)

**How it behaves:** Only the **receiver** can accept. Both become friends; can message and call privately.

---

### API 20 — Reject friend request

**Endpoint:** `POST /api/v1/friends/requests/{request_id}/reject`  
**Auth:** Bearer  
**Payload:** none

**Response — 200**

**How it behaves:** Receiver rejects; request closed.

---

### API 21 — Cancel friend request

**Endpoint:** `DELETE /api/v1/friends/requests/{request_id}`  
**Auth:** Bearer  
**Payload:** none

**Response — 200**

**How it behaves:** Sender cancels their pending outgoing request.

---

### API 22 — List friends

**Endpoint:** `GET /api/v1/friends?limit=50&offset=0`  
**Auth:** Bearer  
**Payload:** none

**Response — 200**

```json
{
  "items": [
    {
      "id": "...",
      "username": "bob",
      "display_name": "Bob",
      "profile_image": null,
      "friends_since": "..."
    }
  ],
  "limit": 50,
  "offset": 0,
  "total": 12
}
```

**How it behaves:** Paginated friends list for contacts / call invite pickers.

---

### API 23 — Remove friend

**Endpoint:** `DELETE /api/v1/friends/{user_id}`  
**Auth:** Bearer  
**Payload:** none

**Response — 200**

**How it behaves:** Unfriends. Messaging / 1:1 calling may be blocked afterward (`can_message` false).

---

### API 24 — Friendship status

**Endpoint:** `GET /api/v1/friends/status/{user_id}`  
**Auth:** Bearer  
**Payload:** none

**Response — 200**

```json
{
  "user_id": "...",
  "status": "none",
  "request_id": null
}
```

`status` examples: `none` · `friends` · `request_sent` · `request_received` · `blocked` · `blocked_by` (exact strings as returned by API).

**How it behaves:** Used on search result screens to show Add / Pending / Message / Block / Unblock actions. `blocked` means you blocked them; `blocked_by` means they blocked you.

---

### API 24a — Set contact nickname

**Endpoint:** `PUT /api/v1/friends/nicknames/{user_id}`  
**Auth:** Bearer  

**Payload**

```json
{ "nickname": "Boss" }
```

Empty string clears. Max **50** characters. **Private to you** — only your lists/chats show it.

**Response — 200**

```json
{ "user_id": "...", "nickname": "Boss" }
```

**Also:** `DELETE /api/v1/friends/nicknames/{user_id}` clears. Friends list items include `nickname` when set.

---

### API 24b — Block user

**Endpoint:** `POST /api/v1/friends/block`  
**Auth:** Bearer  

**Payload**

```json
{ "user_id": "<ObjectID>" }
```

**Response — 201**

```json
{
  "id": "...",
  "username": "...",
  "display_name": "...",
  "profile_image": "...",
  "blocked_at": "..."
}
```

**How it behaves:** Creates a directed block (you → them). Removes friendship if any; cancels pending requests both ways. Messaging / 1:1 calling become unavailable (`can_message` false). Neither side can send or accept friend requests while a block exists either way. Idempotent conflict if already blocked by you (`409`).

---

### API 24c — Unblock user

**Endpoint:** `DELETE /api/v1/friends/block/{user_id}`  
**Auth:** Bearer  
**Payload:** none

**Response — 200**

```json
{ "message": "user unblocked" }
```

**How it behaves:** Removes **your** block only. Does not restore friendship; either user may send a new friend request after unblock (unless the other side still has a block).

---

### API 24d — List blocked users

**Endpoint:** `GET /api/v1/friends/blocked?limit=50&offset=0`  
**Auth:** Bearer  
**Payload:** none

**Response — 200**

```json
{
  "items": [
    {
      "id": "...",
      "username": "...",
      "display_name": "...",
      "profile_image": "...",
      "blocked_at": "..."
    }
  ],
  "limit": 50,
  "offset": 0,
  "total": 1
}
```

**How it behaves:** Paginated list of users **you** blocked (newest first).

---

## 6. Media

### API 25 — Upload media (chat)

**Endpoint:** `POST /api/v1/media/upload`  
**Auth:** Bearer  
**Content-Type:** `multipart/form-data`

**Payload:** form field `file` (image / video / audio; default max **5 MB**)

**Response — 201**

```json
{
  "media_id": "...",
  "category": "image",
  "mime_type": "image/jpeg",
  "file_size": 12345,
  "url": "/api/v1/media/..."
}
```

**How it behaves:** Stores file for the uploader. Then send chat message with `media_id` (HTTP or WS). Chat media download needs auth.

---

### API 26 — Download media (authenticated)

**Endpoint:** `GET /api/v1/media/{media_id}`  
**Auth:** Bearer  
**Payload:** none

**Response — 200:** raw file bytes (`Content-Type` = mime)

**How it behaves:** Allowed for owner, or conversation participants who received that media. Use blob/object URL in app.

---

### API 27 — Public profile avatar

**Endpoint:** `GET /api/v1/media/public/{media_id}`  
**Auth:** **none** (safe for `<img src>` / `Image.network`)

**Payload:** none  
**Response — 200:** image bytes

**How it behaves:** Only **profile-purpose** images. Used when `profile_image` is `/api/v1/media/public/...`.

---

## 7. Chat HTTP

### API 28 — List conversations

**Endpoint:** `GET /api/v1/chat/conversations?limit=50&offset=0`  
**Note:** Excludes conversations **you** archived. Peer archive state is independent.
**Auth:** Bearer  
**Payload:** none

**Response — 200**

```json
{
  "items": [
    {
      "conversation_id": "...",
      "type": "private",
      "participant": {
        "user_id": "...",
        "username": "bob",
        "display_name": "Bob",
        "profile_image": null,
        "online": true,
        "last_seen_at": null
      },
      "last_message": {
        "message_id": "...",
        "content": "Hi",
        "message_type": "text",
        "sender_id": "...",
        "sender": {
          "user_id": "...",
          "username": "bob",
          "display_name": "Bob",
          "profile_image": null
        },
        "created_at": "..."
      },
      "unread_count": 2,
      "can_message": true,
      "archived": false,
      "pinned": true
    },
    {
      "conversation_id": "...",
      "type": "group",
      "name": "Trip",
      "description": "...",
      "image_media_id": "...",
      "image_url": "...",
      "members_count": 6,
      "my_role": "member",
      "last_message": { "...": "..." },
      "unread_count": 0,
      "can_message": true,
      "archived": false,
      "pinned": false
    }
  ],
  "limit": 50,
  "offset": 0,
  "total": 10
}
```

**How it behaves:** Inbox for private + group chats (your archived threads are hidden). **Pinned chats appear first** (newest pin first), then unpinned by last activity. Presence on private `participant.online` / `last_seen_at`. Pin/archive are **per user**.

---

### API 28a — Private contact detail

**Endpoint:** `GET /api/v1/chat/conversations/{conversation_id}/contact`  
**Auth:** Bearer  

**Response — 200**

```json
{
  "conversation_id": "...",
  "type": "private",
  "user": {
    "user_id": "...",
    "username": "...",
    "display_name": "...",
    "nickname": "Boss",
    "profile_image": null,
    "online": true,
    "last_seen_at": null
  },
  "relationship": {
    "status": "friends",
    "request_id": null,
    "can_message": true,
    "can_unfriend": true,
    "can_block": true,
    "can_unblock": false
  },
  "conversation": {
    "pinned": false,
    "archived": false,
    "created_at": "...",
    "updated_at": "...",
    "last_message_at": "..."
  }
}
```

**How it behaves:** Private chats only. Aggregates peer profile, your nickname for them, friendship/block status, and your pin/archive flags for the contact-info panel. Groups return `400`.

---

### API 28b — List archived conversations

**Endpoint:** `GET /api/v1/chat/conversations/archived?limit=50&offset=0`  
**Auth:** Bearer  
**Payload:** none

**Response — 200:** same shape as list conversations; items have `"archived": true`.

**How it behaves:** Only conversations **you** archived. Peer still sees the chat in their normal inbox.

---

### API 28c — Archive conversation

**Endpoint:** `POST /api/v1/chat/conversations/{conversation_id}/archive`  
**Auth:** Bearer  
**Payload:** none

**Response — 200**

```json
{ "conversation_id": "...", "archived": true }
```

**How it behaves:** Hides the chat from **your** `GET /conversations` only. Must be a participant / former group member with access.

---

### API 28d — Unarchive conversation

**Endpoint:** `DELETE /api/v1/chat/conversations/{conversation_id}/archive`  
**Auth:** Bearer  
**Payload:** none

**Response — 200**

```json
{ "conversation_id": "...", "archived": false }
```

**How it behaves:** Restores the chat to **your** main inbox.

---

### API 28e — Pin conversation

**Endpoint:** `POST /api/v1/chat/conversations/{conversation_id}/pin`  
**Auth:** Bearer  
**Payload:** none

**Response — 200**

```json
{ "conversation_id": "...", "pinned": true }
```

**How it behaves:** Pins private or group chat for **you only**. Multiple pins allowed. Pinned rows sort to the top of `GET /conversations`. Peer inbox unchanged.

---

### API 28f — Unpin conversation

**Endpoint:** `DELETE /api/v1/chat/conversations/{conversation_id}/pin`  
**Auth:** Bearer  
**Payload:** none

**Response — 200**

```json
{ "conversation_id": "...", "pinned": false }
```

**How it behaves:** Removes your pin; chat sorts again by last message / activity with other unpinned chats.

---

### API 29 — Create or get private conversation

**Endpoint:** `POST /api/v1/chat/conversations`  
**Auth:** Bearer

**Payload**

```json
{ "receiver_id": "<friend user id>" }
```

**Response — 200 or 201**

```json
{
  "id": "...",
  "type": "private",
  "participants": ["...", "..."],
  "created_at": "...",
  "updated_at": "...",
  "created": true,
  "can_message": true
}
```

**How it behaves:** Idempotent get-or-create with a **friend**. `created: true` → 201. Non-friends → forbidden / cannot message.

---

### API 30 — List messages (history)

**Endpoint:** `GET /api/v1/chat/conversations/{conversation_id}/messages?limit=50&cursor=`  
**Auth:** Bearer  
**Payload:** none

**Response — 200**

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
        "profile_image": null
      },
      "receiver_id": "...",
      "message_type": "text",
      "content": "Hello",
      "media_id": null,
      "url": null,
      "duration_seconds": null,
      "reply_to_message_id": "...",
      "reply_to": {
        "message_id": "...",
        "sender_id": "...",
        "sender": {
          "user_id": "...",
          "username": "bob",
          "display_name": "Bob",
          "profile_image": null
        },
        "message_type": "text",
        "content": "Original text…",
        "media_id": null,
        "url": null,
        "deleted": false
      },
      "status": "read",
      "created_at": "...",
      "cursor": "opaque-cursor-string"
    }
  ],
  "next_cursor": "...",
  "has_more": true
}
```

*(Exact pagination field names follow API response; use `cursor` / `next_cursor` / `has_more` as returned.)*

**How it behaves:** Cursor-based history for offline catch-up. Deduplicate with live WS by `message_id`. Media items include `media_id` / `url` / `duration_seconds`. Replies include `reply_to` quote preview (own or peer message). If the original is gone, `reply_to.deleted` is `true`.

---

### API 31 — Send text message (HTTP)

**Endpoint:** `POST /api/v1/chat/conversations/{conversation_id}/messages`  
**Auth:** Bearer

**Payload**

```json
{
  "content": "Hello",
  "reply_to_message_id": "<optional message id in this conversation>"
}
```

**Response — 201:** message object (`id` / `message_id`, status `sent`, optional `reply_to` / `reply_to_message_id`, etc.)

**How it behaves:** Sends text in an existing conversation you can message. Optional WhatsApp-style reply to your own or another participant’s visible message. Prefer WebSocket `message.send` for realtime UX; HTTP still works.

---

### API 32 — Send media message (HTTP)

**Endpoint:** `POST /api/v1/chat/conversations/{conversation_id}/messages/media`  
**Auth:** Bearer

**Payload**

```json
{
  "media_id": "<from upload>",
  "type": "image",
  "duration_seconds": 18,
  "reply_to_message_id": "<optional>"
}
```

- `type`: `image` \| `video` \| `audio`
- `duration_seconds`: for audio (optional/required per validation)
- `reply_to_message_id`: optional WhatsApp-style reply target in this conversation

**Response — 201:** message object (includes `reply_to` when replying)

**How it behaves:** Attach previously uploaded media. Upload first via `/media/upload`.

---

### API 33 — Mark messages read

**Endpoint:** `POST /api/v1/chat/conversations/{conversation_id}/read`  
**Auth:** Bearer

**Payload**

```json
{
  "message_ids": ["...", "..."]
}
```

**Response — 200**

```json
{
  "conversation_id": "...",
  "message_ids": ["..."],
  "read_at": "...",
  "unread_count": 0
}
```

**How it behaves:** Marks received messages read. Emits WS `message.read` to senders. Idempotent for already-read.

---

### API 34 — Total unread count

**Endpoint:** `GET /api/v1/chat/unread-count`  
**Auth:** Bearer  
**Payload:** none

**Response — 200**

```json
{ "total_unread": 7 }
```

**How it behaves:** Badge total across conversations.

---

## 8. Groups

### API 35 — Create group

**Endpoint:** `POST /api/v1/chat/groups`  
**Auth:** Bearer

**Payload**

```json
{
  "name": "Trip",
  "description": "Summer trip",
  "image_media_id": "",
  "member_ids": ["friendId1", "friendId2"]
}
```

**Response — 201:** `GroupResponse`

```json
{
  "id": "...",
  "type": "group",
  "name": "Trip",
  "description": "Summer trip",
  "image_media_id": null,
  "image_url": null,
  "created_by": "...",
  "members": [
    {
      "user_id": "...",
      "role": "admin",
      "joined_at": "...",
      "username": "alice",
      "display_name": "Alice",
      "profile_image": "/media/...",
      "online": true,
      "last_seen_at": null
    }
  ],
  "participants": ["..."],
  "my_role": "admin",
  "can_message": true,
  "active": true,
  "created_at": "...",
  "updated_at": "...",
  "created": true
}
```

**How it behaves:** Creator is **admin**. Members should be friends. Emits group WS events to members. Each `members[]` entry includes profile fields (`username`, `display_name`, `profile_image`, `online`, and `last_seen_at` when offline).

---

### API 36 — Get group

**Endpoint:** `GET /api/v1/chat/groups/{conversation_id}`  
**Auth:** Bearer  
**Payload:** none

**Response — 200:** `GroupResponse` (same shape as create; `members[]` includes `username`, `display_name`, `profile_image`, `online`, `last_seen_at`)

**How it behaves:** Active groups are viewable by **any authenticated user** (open join preview; `can_message` is false until you join). Inactive groups still require prior membership. Member list includes enriched profile fields.

---

### API 37 — Update group

**Endpoint:** `PATCH /api/v1/chat/groups/{conversation_id}`  
**Auth:** Bearer

**Payload**

```json
{
  "name": "Trip 2026",
  "description": "...",
  "image_media_id": "<media id>",
  "clear_image": false
}
```

**Response — 200:** `GroupResponse`

**How it behaves:** Admins update name/description/image. `clear_image: true` removes avatar. Emits `group.updated`.

---

### API 37b — Set my group nickname

**Endpoint:** `PUT /api/v1/chat/groups/{conversation_id}/nickname`  
**Auth:** Bearer

**Payload**

```json
{ "nickname": "Papa" }
```

Empty string clears. Max **50** characters. Only **active** members can set **their own** nickname. **Visible to all group members** (also used as `display_name` in member/message payloads). Emits `group.updated`.

**Response — 200:** `GroupResponse` (members include `nickname`)

---

### API 38 — Add group members

**Endpoint:** `POST /api/v1/chat/groups/{conversation_id}/members`  
**Auth:** Bearer

**Payload**

```json
{ "member_ids": ["...", "..."] }
```

**Response — 200:** `GroupResponse`

**How it behaves:** Admin adds **any existing users** (not friends-only). Self-add is rejected — use **Join**. Emits `group.member_added`.

---

### API 38b — Join group (open)

**Endpoint:** `POST /api/v1/chat/groups/{conversation_id}/join`  
**Auth:** Bearer  
**Payload:** none

**Response — 200:** `GroupResponse`

**How it behaves:** Any authenticated user can join an **active** group by ID (no invite / friends required). Soft-left users are restored. Already a member → idempotent success. Inactive groups return forbidden. Emits `group.member_added`.

---

### API 39 — Remove group member

**Endpoint:** `DELETE /api/v1/chat/groups/{conversation_id}/members/{user_id}`  
**Auth:** Bearer  
**Payload:** none

**Response — 200:** `GroupResponse`

**How it behaves:** Admin removes a member. Emits `group.member_removed`.

---

### API 40 — Leave group

**Endpoint:** `POST /api/v1/chat/groups/{conversation_id}/leave`  
**Auth:** Bearer  
**Payload:** none

**Response — 200:** `GroupResponse` (viewer may be marked left)

**How it behaves:** Soft-leave. Emits `group.member_left`. Last-admin rules may apply (cannot leave group without another admin in some cases — follow API error).

---

### API 41 — Set member role

**Endpoint:** `POST /api/v1/chat/groups/{conversation_id}/members/{user_id}/role`  
**Auth:** Bearer

**Payload**

```json
{ "role": "admin" }
```

`role`: `admin` \| `member`

**Response — 200:** `GroupResponse`

**How it behaves:** Admin promotes/demotes. Must keep at least one admin.

---

## 9. Chat WebSocket

### API 42 — WebSocket connect

**Endpoint:** `GET /api/v1/chat/ws` (Upgrade)  
**Auth:** Bearer header **or** `?token=<access_token>`

**Payload:** none at connect

**Server first event — `connection.ready`**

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

**How it behaves:** Marks you online; presence updates fan out. On ready: sync conversations + history cursors; also `GET /calls/active` for ringing/active calls.

---

### Client → server message events

**Send text**

```json
{
  "type": "message.send",
  "data": {
    "conversation_id": "...",
    "content": "Hello",
    "reply_to_message_id": "<optional>"
  }
}
```

**Send image / video / audio**

```json
{
  "type": "message.send_image",
  "data": {
    "conversation_id": "...",
    "media_id": "...",
    "reply_to_message_id": "<optional>"
  }
}
```

```json
{
  "type": "message.send_video",
  "data": {
    "conversation_id": "...",
    "media_id": "...",
    "reply_to_message_id": "<optional>"
  }
}
```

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

**Mark read**

```json
{
  "type": "message.read",
  "data": {
    "conversation_id": "...",
    "message_ids": ["...", "..."]
  }
}
```

---

### Server → client events (chat / presence / groups)

| Type | Meaning |
|------|---------|
| `message.sent` | Ack of your send |
| `message.new` | New message for you |
| `message.delivered` | Delivery receipt |
| `message.read` | Read receipt |
| `presence.update` | Friend online/offline / last_seen |
| `group.updated` | Group metadata changed |
| `group.member_added` | Members added |
| `group.member_removed` | Member removed |
| `group.member_left` | Member left |
| `error` | `{ "message": "..." }` |

---

## 10. Calls (LiveKit)

All call user APIs need Bearer. Shared shapes:

**`livekit`:** `{ "url", "token", "room_name" }`  
**`CallActionResponse`:** `{ "call": {...}, "livekit": {...} }`  

Call `type`: `private` \| `group`  
Call `status`: `ringing` \| `active` \| `ended`  
`media_mode`: `voice` \| `video`  
Participant `status`: `ringing` \| `joined` \| `declined` \| `left` \| `missed` \| `busy`

> Full calling flows (mid-call invite, leave rules, mute map): **`docs/CALLING_API_FLUTTER.md`**

---

### API 43 — Start private call

**Endpoint:** `POST /api/v1/calls`  
**Auth:** Bearer

**Payload**

```json
{
  "callee_id": "...",
  "media_mode": "voice",
  "client_request_id": "optional-uuid"
}
```

**Response — 201** `{ call, livekit }` · **200** if busy ended (`ended_reason: busy`, often no livekit)

**How it behaves:** Friend-only. Caller `joined` + token; callee rings via WS/FCM. Caller gets `call.ringing`.

---

### API 44 — Start group call

**Endpoint:** `POST /api/v1/calls/group`  
**Auth:** Bearer

**Payload**

```json
{
  "conversation_id": "...",
  "media_mode": "video",
  "invitee_ids": [],
  "client_request_id": "optional"
}
```

**Response — 201** `{ call, livekit }`

**How it behaves:** You (host) join immediately — **you do not ring**. Empty/omitted `invitee_ids` = all other active members (broadcast). Non-empty `invitee_ids` = **only those members ring** (must be active group members). Others get `call.incoming`; they **join** (not accept).

---

### API 45 — Get active call

**Endpoint:** `GET /api/v1/calls/active`  
**Auth:** Bearer  
**Payload:** none

**Response — 200** `{ "call": null|Call, "livekit": null|{...} }`

**How it behaves:** Restore after reconnect. Token only if you are already `joined`. Call on every WS `connection.ready`.

---

### API 46 — Get call by id

**Endpoint:** `GET /api/v1/calls/{call_id}`  
**Auth:** Bearer  
**Payload:** none  
**Response — 200:** `Call`  
**How it behaves:** Participants only; refresh roster.

---

### API 47 — Call history

**Endpoint:** `GET /api/v1/calls/history?filter=&limit=&offset=`  
**Auth:** Bearer  

`filter`: `missed` \| `incoming` \| `outgoing` \| `group` \| empty  

**Response — 200** `{ items, limit, offset, total }`  
**How it behaves:** Calls tab history.

---

### API 48 — Accept private call

**Endpoint:** `POST /api/v1/calls/{call_id}/accept`  
**Auth:** Bearer  
**Payload:** none  
**Response — 200:** `{ call, livekit }`  

**How it behaves:** Private + ringing + callee only. For group / mid-call invite use **join**.

---

### API 49 — Join (group / mid-call invite)

**Endpoint:** `POST /api/v1/calls/{call_id}/join`  
**Auth:** Bearer  
**Payload:** none  
**Response — 200:** `{ call, livekit }`  

**How it behaves:** Group invitees, or mid-call invite on **active private** (`mid_call_invite: true`). First mid-call join converts call to `group` (same LiveKit room).

---

### API 50 — Add participants mid-call

**Endpoint:** `POST /api/v1/calls/{call_id}/participants`  
**Auth:** Bearer

**Payload**

```json
{ "user_ids": ["..."] }
```

**Response — 200:** `Call`  

**How it behaves:** Active + you joined. Private stays private until invitee joins; then becomes group. Friends (ad-hoc) or group members (conversation call).

---

### API 51 — Decline

**Endpoint:** `POST /api/v1/calls/{call_id}/decline`  
**Auth:** Bearer  
**Payload:** none  
**Response — 200:** `Call`  

**How it behaves:** Classic private ringing → ends whole call. Group / mid-call active invite → only you declined; others continue.

---

### API 52 — Cancel

**Endpoint:** `POST /api/v1/calls/{call_id}/cancel`  
**Auth:** Bearer  
**Payload:** none  
**Response — 200:** ended `Call`  

**How it behaves:** Starter only. Private while ringing; group only if nobody else joined yet.

---

### API 53 — Leave

**Endpoint:** `POST /api/v1/calls/{call_id}/leave`  
**Auth:** Bearer  
**Payload:** none  
**Response — 200:** `Call`  

**How it behaves:** Group only. If ≥2 joined remain → continue. If ≤1 would remain → **end for everyone**.

---

### API 54 — End

**Endpoint:** `POST /api/v1/calls/{call_id}/end`  
**Auth:** Bearer  
**Payload:** none  
**Response — 200:** ended `Call`  

**How it behaves:** Active calls. Private: either party. Group: starter or group admin → ends for all.

---

### API 55 — Refresh LiveKit token

**Endpoint:** `POST /api/v1/calls/{call_id}/token`  
**Auth:** Bearer  
**Payload:** none  
**Response — 200:** `{ call, livekit }`  

**How it behaves:** Joined participants remint token after reconnect / media-mode change.

---

### API 56 — Media mode

**Endpoint:** `POST /api/v1/calls/{call_id}/media-mode`  
**Auth:** Bearer

**Payload**

```json
{ "media_mode": "video" }
```

**Response — 200:** `{ call, livekit? }`  

**How it behaves:** Voice↔video. Emits `call.media_mode_changed`; peers should refresh token before publishing camera.

---

### API 57 — Signal mute / camera

**Endpoint:** `POST /api/v1/calls/{call_id}/signal`  
**Auth:** Bearer

**Payload**

```json
{ "muted": true, "camera_on": false }
```

**Response — 200** `{ "status": "ok" }`  

**How it behaves:** UI sync only (mute locally in LiveKit SDK first). Emits `call.mute_changed` / `call.camera_changed`.

---

### API 58 — LiveKit webhook

**Endpoint:** `POST /api/v1/livekit/webhook`  
**Auth:** LiveKit signature (no user JWT)  

**How it behaves:** Server-only. Flutter does not call this.

---

### Call WebSocket events (server → client)

`call.incoming` · `call.ringing` · `call.accepted` · `call.declined` · `call.cancelled` · `call.busy` · `call.missed` · `call.started` · `call.ended` · `call.updated` · `call.participant_invited` · `call.participant_joined` · `call.participant_declined` · `call.participant_left` · `call.participant_disconnected` · `call.participant_reconnected` · `call.mute_changed` · `call.camera_changed` · `call.media_mode_changed`

Incoming mid-call extras: `status`, `mid_call_invite` — use **Join**, not Accept.

---

## 11. Devices (FCM)

### API 59 — Register device

**Endpoint:** `POST /api/v1/devices`  
**Auth:** Bearer

**Payload**

```json
{
  "device_id": "stable-device-uuid",
  "token": "<fcm token>",
  "platform": "android"
}
```

`platform`: `ios` \| `android`

**Response — 200:** device record

**How it behaves:** Upserts token for push (incoming/missed/ended calls). Call after login and when FCM token rotates.

---

### API 60 — List devices

**Endpoint:** `GET /api/v1/devices`  
**Auth:** Bearer  
**Payload:** none

**Response — 200**

```json
{ "items": [ { "device_id": "...", "platform": "android", "...": "..." } ] }
```

**How it behaves:** Lists your registered devices.

---

### API 61 — Unregister device

**Endpoint:** `DELETE /api/v1/devices/{device_id}`  
**Auth:** Bearer  
**Payload:** none

**Response — 200** `{ "status": "ok" }`  

**How it behaves:** Remove token on logout.

---

## 12. Complete endpoint index

| # | Method | Path | Auth |
|---|--------|------|------|
| 1 | GET | `/` | No |
| 1b | GET | `/api/v1/countries` | No |
| 2 | POST | `/api/v1/auth/register` | No |
| 3 | POST | `/api/v1/auth/register/verify` | No |
| 4 | POST | `/api/v1/auth/login` | No |
| 5 | POST | `/api/v1/auth/login/verify` | No |
| 6 | POST | `/api/v1/auth/refresh` | Refresh body |
| 7 | GET | `/api/v1/auth/me` | Bearer |
| 8 | POST | `/api/v1/auth/logout` | Bearer |
| 9 | POST | `/api/v1/auth/email/bind` | Bearer |
| 10 | POST | `/api/v1/auth/email/verify` | Bearer |
| 11 | POST | `/api/v1/auth/email/resend-code` | Bearer |
| 12 | GET | `/api/v1/profile/me` | Bearer |
| 13 | PATCH | `/api/v1/profile/me` | Bearer |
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
| 24a | PUT | `/api/v1/friends/nicknames/{user_id}` | Bearer |
| 24a | DELETE | `/api/v1/friends/nicknames/{user_id}` | Bearer |
| 24b | POST | `/api/v1/friends/block` | Bearer |
| 24c | DELETE | `/api/v1/friends/block/{user_id}` | Bearer |
| 24d | GET | `/api/v1/friends/blocked` | Bearer |
| 25 | POST | `/api/v1/media/upload` | Bearer |
| 26 | GET | `/api/v1/media/{media_id}` | Bearer |
| 27 | GET | `/api/v1/media/public/{media_id}` | Public |
| 28 | GET | `/api/v1/chat/conversations` | Bearer |
| 28a | GET | `/api/v1/chat/conversations/{id}/contact` | Bearer |
| 28b | GET | `/api/v1/chat/conversations/archived` | Bearer |
| 28c | POST | `/api/v1/chat/conversations/{id}/archive` | Bearer |
| 28d | DELETE | `/api/v1/chat/conversations/{id}/archive` | Bearer |
| 28e | POST | `/api/v1/chat/conversations/{id}/pin` | Bearer |
| 28f | DELETE | `/api/v1/chat/conversations/{id}/pin` | Bearer |
| 29 | POST | `/api/v1/chat/conversations` | Bearer |
| 30 | GET | `/api/v1/chat/conversations/{id}/messages` | Bearer |
| 31 | POST | `/api/v1/chat/conversations/{id}/messages` | Bearer |
| 32 | POST | `/api/v1/chat/conversations/{id}/messages/media` | Bearer |
| 33 | POST | `/api/v1/chat/conversations/{id}/read` | Bearer |
| 34 | GET | `/api/v1/chat/unread-count` | Bearer |
| 35 | POST | `/api/v1/chat/groups` | Bearer |
| 36 | GET | `/api/v1/chat/groups/{id}` | Bearer |
| 37 | PATCH | `/api/v1/chat/groups/{id}` | Bearer |
| 37b | PUT | `/api/v1/chat/groups/{id}/nickname` | Bearer |
| 38 | POST | `/api/v1/chat/groups/{id}/members` | Bearer |
| 38b | POST | `/api/v1/chat/groups/{id}/join` | Bearer |
| 39 | DELETE | `/api/v1/chat/groups/{id}/members/{user_id}` | Bearer |
| 40 | POST | `/api/v1/chat/groups/{id}/leave` | Bearer |
| 41 | POST | `/api/v1/chat/groups/{id}/members/{user_id}/role` | Bearer |
| 42 | GET | `/api/v1/chat/ws` | Token |
| 43 | POST | `/api/v1/calls` | Bearer |
| 44 | POST | `/api/v1/calls/group` | Bearer |
| 45 | GET | `/api/v1/calls/active` | Bearer |
| 46 | GET | `/api/v1/calls/{call_id}` | Bearer |
| 47 | GET | `/api/v1/calls/history` | Bearer |
| 48 | POST | `/api/v1/calls/{call_id}/accept` | Bearer |
| 49 | POST | `/api/v1/calls/{call_id}/join` | Bearer |
| 50 | POST | `/api/v1/calls/{call_id}/participants` | Bearer |
| 51 | POST | `/api/v1/calls/{call_id}/decline` | Bearer |
| 52 | POST | `/api/v1/calls/{call_id}/cancel` | Bearer |
| 53 | POST | `/api/v1/calls/{call_id}/leave` | Bearer |
| 54 | POST | `/api/v1/calls/{call_id}/end` | Bearer |
| 55 | POST | `/api/v1/calls/{call_id}/token` | Bearer |
| 56 | POST | `/api/v1/calls/{call_id}/media-mode` | Bearer |
| 57 | POST | `/api/v1/calls/{call_id}/signal` | Bearer |
| 58 | POST | `/api/v1/livekit/webhook` | LiveKit sig |
| 59 | POST | `/api/v1/devices` | Bearer |
| 60 | GET | `/api/v1/devices` | Bearer |
| 61 | DELETE | `/api/v1/devices/{device_id}` | Bearer |

**Total: 61 HTTP/WS entry points** documented above.

---

## Related files

| File | Purpose |
|------|---------|
| `docs/COMPLETE_API_DOCUMENTATION.md` | This file — all APIs |
| `docs/CALLING_API_FLUTTER.md` | Expanded calling / LiveKit Flutter guide |
| `docs/SERVER_DEPLOY_GUIDE.md` | Deploy |
| `postman.json` | Importable collection |
