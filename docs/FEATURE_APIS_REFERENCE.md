# IUQT Feature API Reference

Human-readable reference for the product features listed below.  
**Base URL:** `https://iuqt.novainpk.com` (or local `http://localhost:8080`)  
**Auth:** all endpoints require `Authorization: Bearer <access_token>` unless noted.  
**WebSocket:** `GET /api/v1/chat/ws` (same Bearer / query token as the chat client).

| # | Feature |
|---|--------|
| 1 | [Delete messages (single / multiple)](#1-delete-messages-single--multiple) |
| 2 | [Delete chat](#2-delete-chat) |
| 3 | [Search messages](#3-search-messages) |
| 4 | [Reply messages](#4-reply-messages) |
| 5 | [User detail](#5-user-detail) |
| 6 | [Block / unblock](#6-block--unblock) |
| 7 | [Real-time data updates](#7-real-time-data-updates) |
| 8 | [Edit message](#8-edit-message) |
| 9 | [Update user profile](#9-update-user-profile) |
| 10 | [Delete for everyone](#10-delete-for-everyone) |
| 11 | [Single session (one device)](#11-single-session-one-device) |
| 12 | [Pin messages](#12-pin-messages) |
| 13 | [Forward messages](#13-forward-messages) |
| 14 | [Share contact](#14-share-contact) |
| 15 | [Conversation media gallery](#15-conversation-media-gallery) |

---

## Shared conventions

### Auth header

```http
Authorization: Bearer <access_token>
Content-Type: application/json
```

### Common error shape

```json
{ "error": "human readable message" }
```

Typical status codes: `400` invalid input, `401` unauthorized, `403` forbidden, `404` not found, `409` conflict, `500` server error.

### Message object (HTTP send / edit / WS)

Fields used across history, send, edit, and socket payloads:

| Field | Type | Notes |
|-------|------|--------|
| `id` / `message_id` | string | HTTP send uses `id`; history/search use `message_id` |
| `conversation_id` | string | |
| `sender_id` | string | |
| `sender` | object | `{ user_id, username, display_name, profile_image }` |
| `receiver_id` | string | private chats only |
| `message_type` | string | `text` \| `image` \| `video` \| `audio` \| `document` \| `contact` |
| `content` | string | empty for media / contact / deleted tombstones |
| `media_id` / `url` | string | media messages |
| `duration_seconds` | number | audio |
| `shared_contact` | object | contact cards: `{ user_id, username, display_name, profile_image, is_friend }` — `is_friend` is **viewer-relative** |
| `reply_to_message_id` | string | optional |
| `reply_to` | object | quote preview (see §4) |
| `status` | string | `sent` \| `delivered` \| `read` |
| `deleted` | bool | delete-for-everyone tombstone |
| `edited` / `edited_at` | bool / time | after text edit |
| `created_at` / `updated_at` | time | |
| `cursor` | string | history pagination only |

---

## 1. Delete messages (single / multiple)

Hide one or many messages **for the authenticated user only** (“delete for me”). Other participants still see them until they delete too.

> For **delete for everyone**, see [§10](#10-delete-for-everyone) (same endpoint, `for_everyone: true`).

### 1.1 Delete messages for me

| | |
|--|--|
| **Method / path** | `POST /api/v1/chat/conversations/{conversation_id}/messages/delete` |
| **Auth** | Bearer |

**Path params**

| Name | Required | Description |
|------|----------|-------------|
| `conversation_id` | yes | Conversation ObjectId |

**Request body**

```json
{
  "message_ids": [
    "674c00000000000000000020",
    "674c00000000000000000021"
  ],
  "for_everyone": false
}
```

| Field | Type | Required | Rules |
|-------|------|----------|--------|
| `message_ids` | string[] | yes | 1–100 unique ObjectIds; must belong to this conversation |
| `for_everyone` | bool | no | omit or `false` = delete for me |

**Response — 200**

```json
{
  "conversation_id": "674b00000000000000000010",
  "message_ids": [
    "674c00000000000000000020",
    "674c00000000000000000021"
  ],
  "deleted_at": "2026-12-14T10:00:00Z",
  "user_id": "674a00000000000000000001",
  "for_everyone": false
}
```

**Flow**

1. Client multi-selects messages (own or others).
2. Calls delete with `for_everyone: false` (or omitted).
3. Server adds the user to each message’s `deleted_for` list (idempotent).
4. Those messages disappear from **this user’s** history / search / inbox last-message aggregation.
5. Server pushes WS only to the deleting user.

**WebSocket event**

| Event | Audience | When |
|-------|----------|------|
| `message.deleted` | Deleting user only (all their devices) | After successful delete-for-me |

**Event payload**

```json
{
  "type": "message.deleted",
  "data": {
    "conversation_id": "...",
    "message_ids": ["...", "..."],
    "deleted_at": "...",
    "user_id": "...",
    "for_everyone": false
  }
}
```

**Client behavior:** remove those IDs from the open thread; if inbox `last_message` matches, clear or refresh preview for this user only.

---

## 2. Delete chat

Hide an entire conversation **for the authenticated user only**. Does not delete the chat for others. A later new message can un-hide the chat for them.

### 2.1 Delete conversation for me

| | |
|--|--|
| **Method / path** | `DELETE /api/v1/chat/conversations/{conversation_id}` |
| **Auth** | Bearer |
| **Body** | none |

**Response — 200**

```json
{
  "conversation_id": "674b00000000000000000010",
  "deleted_at": "2026-12-14T10:15:00Z",
  "user_id": "674a00000000000000000001"
}
```

**Flow**

1. User chooses “Delete chat”.
2. Server marks **all** messages in that conversation as deleted-for this user, and adds them to `hidden_for` on the conversation.
3. Chat leaves **this user’s** inbox.
4. Other participants are unchanged.
5. If someone sends a new message later, the chat can reappear for the user who deleted it.

**WebSocket event**

| Event | Audience |
|-------|----------|
| `conversation.deleted` | Deleting user only |

```json
{
  "type": "conversation.deleted",
  "data": {
    "conversation_id": "...",
    "deleted_at": "...",
    "user_id": "..."
  }
}
```

**Client behavior:** remove the row from the inbox; if that chat is open, navigate away.

---

## 3. Search messages

In-conversation text search (WhatsApp-style). Also includes **jump-around** so the UI can load a window at a hit without scanning the full history.

### 3.1 Search text in a conversation

| | |
|--|--|
| **Method / path** | `GET /api/v1/chat/conversations/{conversation_id}/messages/search` |
| **Auth** | Bearer |

**Query params**

| Name | Required | Description |
|------|----------|-------------|
| `q` | no* | Search string (1–100 chars after trim) |
| `date` | no* | Single calendar day `YYYY-MM-DD` (WhatsApp “search by date”) |
| `date_from` | no* | Inclusive range start `YYYY-MM-DD` (ignored if `date` set) |
| `date_to` | no* | Inclusive range end `YYYY-MM-DD` (ignored if `date` set) |
| `tz_offset_minutes` | no | Client timezone offset from UTC in minutes (e.g. `300` for UTC+5). Default `0` (UTC). Used to expand `date` / `date_from` / `date_to` into local midnights. |
| `limit` | no | Page size (default 20, max 100) |
| `cursor` | no | Opaque cursor from previous page (older matches) |

\* Provide **`q` and/or a date filter** (`date`, or `date_from` / `date_to`).

**Examples**

```http
GET /api/v1/chat/conversations/{id}/messages/search?q=hello&limit=20
GET /api/v1/chat/conversations/{id}/messages/search?date=2026-12-15&tz_offset_minutes=300
GET /api/v1/chat/conversations/{id}/messages/search?q=hello&date=2026-12-15&tz_offset_minutes=300
GET /api/v1/chat/conversations/{id}/messages/search?date_from=2026-12-01&date_to=2026-12-15
```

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
      "message_type": "text",
      "content": "hello there",
      "status": "read",
      "deleted": false,
      "edited": false,
      "created_at": "...",
      "cursor": "opaque..."
    }
  ],
  "limit": 20,
  "next_cursor": "opaque...",
  "has_more": true,
  "query": "hello",
  "date": "2026-12-15"
}
```

**Rules**

- **Text search (`q`)**: only **text** messages; case-insensitive substring match.
- **Date-only**: all visible message types that day/range (text, media, etc.).
- **`q` + date**: text matches restricted to that day/range.
- Messages the viewer deleted-for-me are omitted.
- Delete-for-everyone tombstones are omitted from search.
- Newest matches first; `cursor` pages to older hits.

### 3.2 Load messages around a search hit

| | |
|--|--|
| **Method / path** | `GET /api/v1/chat/conversations/{conversation_id}/messages/around/{message_id}` |
| **Auth** | Bearer |

**Query params**

| Name | Required | Default | Description |
|------|----------|---------|-------------|
| `before` | no | 40 | How many older messages |
| `after` | no | 20 | How many newer messages |

**Response — 200**

```json
{
  "items": [ /* chronological HistoryMessageItem[] including target */ ],
  "target_message_id": "...",
  "before": 40,
  "after": 20,
  "has_more_before": true,
  "has_more_after": false,
  "before_cursor": "...",
  "after_cursor": "...",
  "can_message": true,
  "online": false,
  "last_seen_at": "..."
}
```

**Flow**

1. User types query → call search.
2. User taps a hit → call around with that `message_id`.
3. UI highlights the target; use `before_cursor` / `after_cursor` with history `direction=before|after` to load more.

**Related history API (not search, but used with jump)**

```http
GET /api/v1/chat/conversations/{conversation_id}/messages?limit=50&cursor=...&direction=before|after|latest
```

---

## 4. Reply messages

WhatsApp-style quote: send a message that references another message in the **same** conversation.

### 4.1 Send text with reply (HTTP)

| | |
|--|--|
| **Method / path** | `POST /api/v1/chat/conversations/{conversation_id}/messages` |
| **Auth** | Bearer |

**Request body**

```json
{
  "content": "Sounds good",
  "reply_to_message_id": "674c00000000000000000020"
}
```

| Field | Required | Rules |
|-------|----------|--------|
| `content` | yes | 1–5000 characters (trimmed) |
| `reply_to_message_id` | no | Must exist in this conversation and still be visible to the sender (not delete-for-me hidden) |

**Response — 201** — message object including:

```json
{
  "id": "...",
  "conversation_id": "...",
  "sender_id": "...",
  "sender": { "user_id": "...", "username": "...", "display_name": "...", "profile_image": null },
  "message_type": "text",
  "content": "Sounds good",
  "reply_to_message_id": "674c00000000000000000020",
  "reply_to": {
    "message_id": "674c00000000000000000020",
    "sender_id": "...",
    "sender": { "user_id": "...", "username": "...", "display_name": "...", "profile_image": null },
    "message_type": "text",
    "content": "Original text…",
    "media_id": null,
    "url": null,
    "deleted": false
  },
  "status": "sent",
  "deleted": false,
  "edited": false,
  "created_at": "...",
  "updated_at": "..."
}
```

### 4.2 Send media with reply (HTTP)

| | |
|--|--|
| **Method / path** | `POST /api/v1/chat/conversations/{conversation_id}/messages/media` |

**Request body**

```json
{
  "media_id": "<from POST /api/v1/media/upload>",
  "type": "image",
  "duration_seconds": 18,
  "reply_to_message_id": "<optional>"
}
```

| Field | Required | Notes |
|-------|----------|--------|
| `media_id` | yes | Previously uploaded media |
| `type` | yes | `image` \| `video` \| `audio` |
| `duration_seconds` | for audio | optional metadata |
| `reply_to_message_id` | no | same rules as text |

**Response — 201:** media message + optional `reply_to`.

### 4.3 Send via WebSocket (preferred for live UX)

**Client → server**

```json
{
  "type": "message.send",
  "data": {
    "conversation_id": "...",
    "content": "Sounds good",
    "reply_to_message_id": "..."
  }
}
```

Also: `message.send_image` / `message.send_video` / `message.send_audio` with `media_id` (+ optional `reply_to_message_id`).

**Server → clients**

| Event | To |
|-------|-----|
| `message.sent` | Sender |
| `message.new` | Other participants |

Both carry the full message including `reply_to` when present.

### 4.4 Reply preview rules

| Situation | `reply_to.deleted` | Content |
|-----------|--------------------|---------|
| Target visible | `false` | Truncated original text / media refs |
| Target delete-for-everyone or missing / hidden for viewer | `true` | Empty content; UI shows “Original message was deleted” |

---

## 5. User detail

Contact / peer detail used by the chat “info” panel and friendship UI.

### 5.1 Private contact detail (chat info)

| | |
|--|--|
| **Method / path** | `GET /api/v1/chat/conversations/{conversation_id}/contact` |
| **Auth** | Bearer |
| **Body** | none |

**Response — 200**

```json
{
  "conversation_id": "...",
  "type": "private",
  "user": {
    "user_id": "...",
    "username": "bob",
    "display_name": "Bob",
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

**Rules:** private conversations only (`400` for groups). `nickname` is **your** private label for them. `status`: `none` · `friends` · `request_sent` · `request_received` · `blocked` · `blocked_by`.

### 5.2 Friendship status (e.g. after user search)

| | |
|--|--|
| **Method / path** | `GET /api/v1/friends/status/{user_id}` |
| **Auth** | Bearer |

**Response — 200**

```json
{
  "user_id": "...",
  "status": "friends",
  "request_id": null,
  "nickname": "Boss"
}
```

### 5.3 Search users (find people)

| | |
|--|--|
| **Method / path** | `GET /api/v1/users/search` |
| **Auth** | Bearer |

**Query — exactly one mode**

- `?username=alice`
- or `?country_code=+92&phone_number=3xxxxxxxxx`

**Response — 200:** user card(s) for the matching public profile (no private email/phone of others unless product rules allow).

### 5.4 Contact nickname (private label)

| Method | Path | Body |
|--------|------|------|
| `PUT` | `/api/v1/friends/nicknames/{user_id}` | `{ "nickname": "Boss" }` (empty clears) |
| `DELETE` | `/api/v1/friends/nicknames/{user_id}` | none |

**PUT response — 200**

```json
{ "user_id": "...", "nickname": "Boss" }
```

**Realtime:** owner only receives `contact.nickname_updated` (see §7) so the chat list title updates without refresh.

### 5.5 Group detail (group info)

| Method | Path |
|--------|------|
| `GET` | `/api/v1/chat/groups/{conversation_id}` |

Returns group name, description, image, members (with roles / nicknames), `my_role`, `can_message`, etc.

---

## 6. Block / unblock

Directed block: **you → them**. Removes friendship and pending requests both ways. Blocks messaging and 1:1 calling.

### 6.1 Block user

| | |
|--|--|
| **Method / path** | `POST /api/v1/friends/block` |
| **Auth** | Bearer |

**Request body**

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

**Errors:** `409` if you already blocked them. Cannot block yourself.

**Side effects**

- Friendship removed if any.
- Pending friend requests cancelled both ways.
- `can_message` / calls become unavailable for both directions while any block exists.

### 6.2 Unblock user

| | |
|--|--|
| **Method / path** | `DELETE /api/v1/friends/block/{user_id}` |
| **Auth** | Bearer |
| **Body** | none |

**Response — 200**

```json
{ "message": "user unblocked" }
```

**Notes:** Removes **your** block only. Does **not** restore friendship. Either side may send a new friend request afterward (unless the other side still blocks).

### 6.3 List blocked users

| | |
|--|--|
| **Method / path** | `GET /api/v1/friends/blocked?limit=50&offset=0` |
| **Auth** | Bearer |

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

### 6.4 Realtime events (block / unblock)

| Event | Meaning |
|-------|---------|
| `friend.blocked` | Sent to **both** users with `user_id` of the other party and `status` `blocked` (for blocker) / `blocked_by` (for blocked) |
| `friend.unblocked` | Sent to both; messaging restored only if still friends and no remaining block |

**Example payload**

```json
{
  "type": "friend.blocked",
  "data": {
    "user_id": "<other user>",
    "status": "blocked_by",
    "can_message": false,
    "can_call": false
  }
}
```

---

## 7. Real-time data updates

Connect once; apply events without refetching lists when possible.

### 7.1 Connect

```http
GET /api/v1/chat/ws
Authorization: Bearer <access_token>
```

(Or the client’s supported query-token form.)

**First event**

```json
{ "type": "connection.ready", "data": { ... } }
```

On `connection.ready`, clients typically refresh inbox / catch up history.

### 7.2 Messaging events

| Event | Direction | Who receives | Purpose |
|-------|-----------|--------------|---------|
| `message.send` / `message.send_image` / `message.send_video` / `message.send_audio` | Client → server | — | Send |
| `message.sent` | Server → client | Sender | ACK + message body |
| `message.new` | Server → client | Recipients | New inbound message |
| `message.delivered` | Server → client | Sender | Tick update |
| `message.read` | Server → client | Senders + reader devices | Read receipts / unread |
| `message.deleted` | Server → client | See §1 / §10 | Hide or tombstone |
| `message.edited` | Server → client | All participants | Text body + `edited` |
| `conversation.deleted` | Server → client | Deleting user | Remove chat from inbox |

### 7.3 Presence

| Event | Payload highlights |
|-------|--------------------|
| `presence.update` | `user_id`, `online`, `last_seen_at` |

### 7.4 Groups

| Event | When |
|-------|------|
| `group.updated` | Meta change, role, group nickname, etc. |
| `group.member_added` | Create / add / join |
| `group.member_removed` | Admin removes member |
| `group.member_left` | Member leaves |

Payload is a personalized `GroupResponse` (`my_role`, `can_message` for each viewer) plus `actor_id` / `changed_user_ids` on membership events.

### 7.5 Profile & social

| Event | Audience | Data |
|-------|----------|------|
| `user.profile_updated` | Friends + chat co-participants | `user_id`, `username`, `display_name`, `profile_image` (public only) |
| `contact.nickname_updated` | **Owner only** | `user_id` (target), `nickname` (null if cleared) |
| `friend.request_received` | Receiver | Request card + relation flags |
| `friend.request_accepted` | Both | Friend card + `can_message` |
| `friend.request_rejected` / `friend.request_cancelled` | Both | Clear pending |
| `friend.removed` | Both | `can_message: false` |
| `friend.blocked` / `friend.unblocked` | Both | See §6 |

### 7.6 Envelope shape

```json
{
  "type": "<event name>",
  "data": { }
}
```

Clients should match on `type` and merge `data` into local state (inbox row, open thread, friends list).

### 7.7 Frontend event handling (chat.iuqt)

**Rule:** apply the socket payload in place. Do **not** re-GET inbox / friends / group / contact for these events.

| FE module | Role |
|-----------|------|
| `lib/chat-ws.js` | Shared WS connection + subscribe |
| `lib/inbox-events.js` | `applyMessageEventToInbox`, `applyGroupEventToInbox` |
| `lib/social-events.js` | Profile / nickname / friendship patches |
| `lib/groups.js` | `applyGroupEventToDetail` for open group info |
| `components/chat-shell.js` | Inbox list live updates |
| `app/chat/[id]/page.js` | Open thread live updates |
| `app/friends/page.js` | Friends / requests live updates |
| `components/contact-info.js` | Contact panel relationship + profile |
| `app/chat/[id]/info/page.js` | Group / contact info page |

#### Inbox (`chat-shell`)

| Event | FE action |
|-------|-----------|
| `connection.ready` | Mark WS ok; soft-refresh inbox once for catch-up |
| `message.new` / `message.sent` | `applyMessageEventToInbox` → update `last_message`, bump/reset unread, re-sort (do **not** invent unknown chats) |
| `message.read` | If reader is me → set `unread_count` from payload; if peer → set ticks on my last outbound |
| `message.deleted` | `for_everyone: true` → tombstone matching `last_message` (`deleted: true`, clear content); else clear `last_message` when id matches |
| `message.edited` | If `last_message.message_id` matches → patch `content`, `edited: true`, `edited_at` |
| `conversation.deleted` | Remove that row from inbox |
| `group.updated` / `group.member_added` | Patch or insert inbox group row from personalized payload |
| `group.member_removed` / `group.member_left` | Patch title/meta / `can_message`; leave inactive rows as product rules say |
| `user.profile_updated` | Patch peer avatar/name on matching private inbox rows |
| `contact.nickname_updated` | Patch title/`nickname` for that `user_id` (owner only) |
| `presence.update` | Patch `online` / `last_seen_at` on matching private rows |
| `friend.request_accepted` | May insert / enable messaging flags if payload includes friend |
| `friend.removed` / `friend.blocked` | Reflect `can_message: false` where shown |

#### Open chat thread (`app/chat/[id]`)

| Event | FE action |
|-------|-----------|
| `message.sent` | Replace optimistic send / append confirmed message |
| `message.new` | Append if same `conversation_id`; mark read if viewing |
| `message.delivered` / `message.read` | Update `status` ticks on matching message ids |
| `message.deleted` | Same conversation: `for_everyone` → tombstone rows (`deleted: true`); else remove ids from list |
| `message.edited` | Merge normalized payload into matching `message_id`; exit edit mode if that msg; show edited badge |
| `presence.update` | Private peer only → header online / last seen |
| `user.profile_updated` | Patch `sender` / `reply_to.sender` in loaded messages + header peer |
| `contact.nickname_updated` | Update header title / nickname for peer |
| `friend.*` | Update `can_message` / contact relationship strip |
| `group.member_*` / `group.updated` | Update `can_message`, composer lock, header title |

#### Friends page

| Event | FE action |
|-------|-----------|
| `user.profile_updated` | Patch friend / request cards |
| `contact.nickname_updated` | Patch local nickname on that friend |
| `friend.request_received` | Prepend / upsert pending incoming |
| `friend.request_accepted` | Move to friends; drop pending |
| `friend.request_rejected` / `friend.request_cancelled` | Remove pending with that user |
| `friend.removed` / `friend.blocked` | Remove from friends |
| `friend.unblocked` | Do **not** auto-restore friendship; only clear block UI |

#### Contact / group info

| Event | FE action |
|-------|-----------|
| `user.profile_updated` | Patch shown user card |
| `contact.nickname_updated` | Patch nickname field |
| `friend.*` | Recompute `relationshipFlags(status)` (`can_message`, `can_block`, `can_unblock`, …) |
| `group.*` | `applyGroupEventToDetail` — members, roles, name, image, `my_role`, `can_message` — **no** GET |

#### UI copy helpers

| State | Show |
|-------|------|
| `message.deleted === true` | “This message was deleted” |
| `message.edited === true` | Edited badge / “(edited)” |
| `reply_to.deleted === true` | “Original message was deleted” |

---

## 8. Edit message

Sender may edit **their own text** messages within **5 minutes of `created_at`**. Media and delete-for-everyone tombstones cannot be edited. Editing does **not** reset the 5-minute clock.

### 8.1 Edit text message

| | |
|--|--|
| **Method / path** | `PATCH /api/v1/chat/conversations/{conversation_id}/messages/{message_id}` |
| **Auth** | Bearer |

**Request body**

```json
{
  "content": "Updated text"
}
```

| Field | Required | Rules |
|-------|----------|--------|
| `content` | yes | Same as send: trimmed, 1–5000 chars |

**Response — 200**

```json
{
  "id": "...",
  "conversation_id": "...",
  "sender_id": "...",
  "sender": { "user_id": "...", "username": "...", "display_name": "...", "profile_image": null },
  "message_type": "text",
  "content": "Updated text",
  "status": "sent",
  "deleted": false,
  "edited": true,
  "edited_at": "2026-12-14T10:04:00Z",
  "created_at": "2026-12-14T10:00:00Z",
  "updated_at": "2026-12-14T10:04:00Z"
}
```

**Errors**

| Status | When |
|--------|------|
| `403` | Not the sender, or edit window (> 5 minutes) expired |
| `400` | Non-text message / invalid content |
| `404` | Missing message / tombstone / hidden for you |

**Flow**

1. UI shows Edit only for own text messages with `now - created_at ≤ 5m`.
2. PATCH with new content.
3. Server sets `edited_at`, keeps original `created_at`.
4. Broadcasts `message.edited` to **all** conversation participants.
5. History / inbox `last_message` show `edited: true` and new content (no original leak).

**WebSocket**

```json
{
  "type": "message.edited",
  "data": {
    "id": "...",
    "conversation_id": "...",
    "sender_id": "...",
    "content": "Updated text",
    "edited": true,
    "edited_at": "...",
    "created_at": "...",
    "updated_at": "..."
  }
}
```

**Client:** patch message in thread; if it is inbox `last_message`, update preview + edited flag.

---

## 9. Update user profile

Owner-private profile read/update. Public fields fan out over the socket when changed.

### 9.1 Get my profile

| | |
|--|--|
| **Method / path** | `GET /api/v1/profile/me` |
| **Auth** | Bearer |
| **Body** | none |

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

### 9.2 Update my profile

| | |
|--|--|
| **Method / path** | `PATCH /api/v1/profile/me` |
| **Auth** | Bearer |

**Option A — JSON**

```json
{
  "username": "alice",
  "display_name": "Alice",
  "gender": "male",
  "address": "Karachi, Pakistan",
  "profile_image": ""
}
```

**Option B — multipart** (`Content-Type: multipart/form-data`)

| Form field | Purpose |
|------------|---------|
| `username` | optional |
| `display_name` | optional |
| `gender` | optional |
| `address` | optional |
| `profile_image` | empty string clears avatar |
| `file` | image upload for avatar |

**Response — 200:** same shape as GET.

**Field rules**

| Field | Rule |
|-------|------|
| First create | Must supply both `username` and `display_name` |
| `username` | 3–30 `[a-z0-9_]`, lowercase; `409` if taken |
| `gender` | `male` \| `female` \| `non_binary` \| `prefer_not_to_say` \| `other` |
| Avatar | Upload via multipart `file` only — non-empty external URLs rejected |
| Empty `gender` / `address` / `profile_image` | Clears that field |

### 9.3 Check username availability

```http
GET /api/v1/profile/username/check?username=alice
```

```json
{
  "username": "alice",
  "available": true,
  "is_own": false,
  "message": "..."
}
```

`available` is also `true` when the name is already yours (`is_own: true`).

### 9.4 Realtime after public profile change

When username, display name, or avatar changes, server emits:

```json
{
  "type": "user.profile_updated",
  "data": {
    "user_id": "...",
    "username": "alice",
    "display_name": "Alice",
    "profile_image": "/api/v1/media/public/..."
  }
}
```

**Audience:** friends + users who share a chat/group. Never includes phone, email, or address.

---

## 10. Delete for everyone

Same HTTP endpoint as delete-for-me, with `for_everyone: true`. Only the **sender** may delete **their own** messages for everyone, and only within **5 minutes of `created_at`** (same window as edit). After 5 minutes the UI hides “Everyone” and the API returns `403`. Messages become tombstones: content/media cleared; UI shows “This message was deleted”. **Delete for me** has no time limit.

### 10.1 Delete own messages for everyone

| | |
|--|--|
| **Method / path** | `POST /api/v1/chat/conversations/{conversation_id}/messages/delete` |
| **Auth** | Bearer |

**Request body**

```json
{
  "message_ids": [
    "674c00000000000000000020",
    "674c00000000000000000021"
  ],
  "for_everyone": true
}
```

| Field | Rules |
|-------|--------|
| `message_ids` | 1–100; all must be in this conversation **and** sent by the caller |
| `for_everyone` | must be `true` |
| Age | Every selected message: `now - created_at ≤ 5 minutes` |

**Response — 200**

```json
{
  "conversation_id": "...",
  "message_ids": ["...", "..."],
  "deleted_at": "...",
  "user_id": "...",
  "for_everyone": true
}
```

**Errors**

| Status | When |
|--------|------|
| `403` | Any selected message is not yours, **or** any message is older than 5 minutes |
| `400` | Invalid IDs / wrong conversation |
| `404` | Message not found |

**Flow**

1. UI offers “Everyone” only when **all** selected messages are the user’s own **and** still inside the 5-minute window (ticker refreshes the option).
2. Server clears `content` / `media_id` / `duration_seconds`, sets `deleted_for_everyone_at`.
3. History / inbox keep the row with `deleted: true` and empty content (not removed).
4. Media ACL no longer serves that attachment via shared-message checks.
5. Broadcasts `message.deleted` with `for_everyone: true` to **all** participants.

**WebSocket**

```json
{
  "type": "message.deleted",
  "data": {
    "conversation_id": "...",
    "message_ids": ["...", "..."],
    "deleted_at": "...",
    "user_id": "...",
    "for_everyone": true
  }
}
```

**Client**

- Open thread: tombstone matching messages (`deleted: true`, no media/text).
- Inbox: if `last_message.message_id` is in the list, set `deleted: true` and clear content → show “This message was deleted”.
- Replies quoting that message: `reply_to.deleted: true`.

### 10.2 Delete for me vs everyone (comparison)

| | Delete for me | Delete for everyone |
|--|---------------|---------------------|
| Who can | Any participant (on messages they can see) | Sender only |
| Time window | None | **5 minutes** from `created_at` |
| Body | `for_everyone: false` / omitted | `for_everyone: true` |
| Storage | Add user to `deleted_for` | Clear body + `deleted_for_everyone_at` |
| Others see original? | Yes | No (tombstone) |
| WS audience | Deleting user | All participants |
| Inbox last message | Hidden for you | Tombstone for everyone |

---

## 11. Single session (one device)

Only **one** live login per account. A new login on another device **revokes** every previous session and kicks older sockets in realtime. The latest login wins.

### 11.1 Login verify (creates the only active session)

| | |
|--|--|
| **Method / path** | `POST /api/v1/auth/login/verify` |
| **Auth** | none (OTP) |

**Request body**

```json
{
  "phone": "3409086301",
  "country_code": "+92",
  "otp": "123456"
}
```

**Response — 200** (extra field for single-session)

```json
{
  "message": "Login successful",
  "access_token": "...",
  "refresh_token": "...",
  "access_token_expires_at": "...",
  "refresh_token_expires_at": "...",
  "session_id": "674a00000000000000000099",
  "user": { "id": "...", "...": "..." }
}
```

**Server flow**

1. Verify OTP.
2. `RevokeAllActiveSessionsForUser` — all older refresh sessions get `revoked_at`.
3. Create **one** new session; issue access + refresh JWTs bound to that `session_id` (`sid` claim).
4. Emit WS `session.replaced` to that user’s open sockets, then close those connections.
5. Return tokens + `session_id` to the new device.

### 11.2 Access enforcement

Every authenticated HTTP / WS upgrade checks the access JWT `sid` against a **live** (non-revoked, non-expired) session. After a login elsewhere:

| Call | Old device result |
|------|-------------------|
| Any Bearer API | `401` — `"session replaced"` |
| `POST /api/v1/auth/refresh` with old refresh | fails (`session revoked`) |
| WebSocket reconnect with old access | rejected |

### 11.3 Realtime event

| Event | Audience | Purpose |
|-------|----------|---------|
| `session.replaced` | Older device sockets (same `user_id`) | Force logout UI |

```json
{
  "type": "session.replaced",
  "data": {
    "reason": "login_elsewhere",
    "session_id": "<winning / new session id>"
  }
}
```

### 11.4 Frontend (`chat.iuqt`)

| Piece | Behavior |
|-------|----------|
| `setSession` | Stores `session_id` with tokens |
| WS `session.replaced` | If local `session_id` ≠ event `session_id` → clear tokens, stop reconnect, go to `/login?reason=session` |
| Same device just logged in | Local `session_id` matches winning id → **ignore** kick |
| Failed refresh | Clear session → login with same reason |

Login screen shows: *“Signed out because this account logged in on another device.”*

### 11.5 Refresh keeps the same session

`POST /api/v1/auth/refresh` rotates tokens but returns the **same** `session_id` (does not kick other devices — only a new login does).

---

## 12. Pin messages

WhatsApp-style **shared** pins for private and group chats. Every participant sees the same pins. **Anyone** in the chat can unpin (not only the person who pinned). Pins always have an expiry and auto-unpin when time is up. Max **3** pins per conversation.

### 12.1 Pin a message

| | |
|--|--|
| **Method / path** | `POST /api/v1/chat/conversations/{conversation_id}/messages/{message_id}/pin` |
| **Auth** | Bearer |

**Request body**

```json
{ "duration": "24h" }
```

| `duration` | Expiry |
|------------|--------|
| `24h` | 24 hours |
| `7d` | 7 days |
| `30d` | 30 days |

**Response — 200**

```json
{
  "conversation_id": "...",
  "message_id": "...",
  "pinned": {
    "message_id": "...",
    "pinned_by": "...",
    "pinned_at": "...",
    "expires_at": "...",
    "message_type": "text",
    "content": "Hello",
    "deleted": false
  },
  "pinned_messages": [ /* full active list */ ]
}
```

**Rules:** caller must be in the conversation; message must belong to it; delete-for-everyone tombstones cannot be pinned; re-pinning the same message refreshes duration / `pinned_by`.

### 12.2 Unpin a message

| | |
|--|--|
| **Method / path** | `DELETE /api/v1/chat/conversations/{conversation_id}/messages/{message_id}/pin` |
| **Auth** | Bearer |
| **Body** | none |

Any participant may unpin. Idempotent if already unpinned.

### 12.3 List pins

| | |
|--|--|
| **Method / path** | `GET /api/v1/chat/conversations/{conversation_id}/pins` |

Also returned on message history as `pinned_messages`.

### 12.4 Realtime + auto-expiry

| Event | When |
|-------|------|
| `message.pinned` | After pin (all participants) |
| `message.unpinned` | Manual unpin, expiry sweeper, or delete-for-everyone of a pinned message |

Expiry sweeper runs ~every 30s. Payload includes `reason`: `manual` · `expired` · `deleted`, plus `pinned_messages` snapshot when available.

### 12.5 Frontend

- Select one message → **Pin** → choose 24h / 7d / 30d
- Banner under chat header shows pins; tap jumps to message; **Unpin** for anyone
- Apply `message.pinned` / `message.unpinned` without refetch

---

## 13. Forward messages

WhatsApp-style forward: select **one or many** messages in a chat, pick friends (or chats), and send copies. Each copy is marked **`forwarded: true`**. After many hops (`forward_count >= 5`) clients show **“Forwarded many times”**.

### 13.1 Forward API

| | |
|--|--|
| **Method / path** | `POST /api/v1/chat/messages/forward` |
| **Auth** | Bearer |

**Request body**

```json
{
  "source_conversation_id": "<current chat>",
  "message_ids": ["msg1", "msg2"],
  "target_user_ids": ["friendId1", "friendId2"],
  "target_conversation_ids": []
}
```

| Field | Rules |
|-------|--------|
| `message_ids` | 1–20; must belong to source chat; not delete-for-everyone; visible to you |
| `target_user_ids` | Friends — private chat created/fetched automatically |
| `target_conversation_ids` | Existing private/group chats you can send in |
| Targets total | At least one; max **5** combined |

**Response — 201**

```json
{
  "targets": [
    {
      "conversation_id": "...",
      "messages": [
        {
          "id": "...",
          "forwarded": true,
          "forwarded_many_times": false,
          "message_type": "text",
          "content": "..."
        }
      ]
    }
  ]
}
```

**Behavior**

- Copies text / media / audio duration; **does not** copy reply quotes
- Sets `forwarded` + increments forward chain count
- Fans out `message.sent` (sender) and `message.new` (recipients) over WebSocket
- History / inbox last_message include `forwarded` / `forwarded_many_times`

### 13.2 Frontend

- Multi-select → **Forward** → friend picker (max 5) → Send
- Bubble shows italic **Forwarded** or **Forwarded many times**
- Forwarding a **contact** message copies the `shared_contact` snapshot and keeps `forwarded: true`

---

## 14. Share contact

WhatsApp-style **contact cards**: share a friend’s profile (or your own) into one or more chats as `message_type: "contact"`. The card stores a snapshot (`shared_contact`) so the bubble still renders if profiles change later.

### 14.1 Share to friends / chats

| | |
|--|--|
| **Method / path** | `POST /api/v1/chat/messages/share-contact` |
| **Auth** | Bearer |

**Request body**

```json
{
  "contact_user_id": "<friend or self>",
  "target_user_ids": ["friendId1"],
  "target_conversation_ids": []
}
```

| Field | Rules |
|-------|--------|
| `contact_user_id` | Required. Yourself, or a current friend |
| `target_user_ids` | Friends — private chat created/fetched automatically |
| `target_conversation_ids` | Existing chats you can send in |
| Targets total | At least one; max **5** combined |

**Response — 201** — same shape as forward (`targets[].messages[]`), each message:

```json
{
  "id": "...",
  "message_type": "contact",
  "shared_contact": {
    "user_id": "...",
    "username": "ada",
    "display_name": "Ada",
    "profile_image": "/api/v1/media/...",
    "is_friend": true
  },
  "forwarded": false
}
```

`is_friend` is computed for the **authenticated viewer** (history / WS `message.new` use the recipient). FE uses it for **Message** vs **Add friend** — no extra status call.

### 14.2 Send contact into current chat

| | |
|--|--|
| **Method / path** | `POST /api/v1/chat/conversations/{conversation_id}/messages/contact` |
| **Auth** | Bearer |

```json
{ "contact_user_id": "<friend or self>" }
```

**Response — 201** — single message object with `message_type: "contact"`.

### 14.3 Behavior

- Snapshot fields only (no live presence)
- Delete-for-everyone clears `shared_contact`
- Forward of a contact message copies the snapshot and sets `forwarded`
- Realtime: `message.sent` / `message.new` include `shared_contact`
- Inbox last_message preview uses `Contact: <name>`

### 14.4 Frontend (`chat.iuqt`)

- **Friends** / **Contact info** → Share contact → friend picker (max 5)
- Chat attach menu → **Contact** → pick friend → card in current chat
- Bubble shows avatar + name + **Message** (opens/creates private chat)
- Contact messages can be multi-selected and **Forwarded** like other types

---

## 15. Conversation media gallery

WhatsApp-style **Media / Docs / Links** tabs for friend (or group) detail. One endpoint; change `type` for each tab. Skips delete-for-everyone and delete-for-me rows.

### 15.1 List media tab

| | |
|--|--|
| **Method / path** | `GET /api/v1/chat/conversations/{conversation_id}/media` |
| **Auth** | Bearer |

**Query**

| Param | Rules |
|-------|--------|
| `type` | **Required.** `image` \| `video` \| `audio` \| `document` \| `links` |
| `limit` | 1–100 (default 40) |
| `cursor` | Opaque next-page cursor from previous response (`next_cursor`) |
| `include_counts` | `true`/`false`. Default **true** when `cursor` is empty; **false** when paging |

**Response — 200**

```json
{
  "conversation_id": "...",
  "type": "image",
  "counts": {
    "image": 12,
    "video": 3,
    "audio": 5,
    "document": 1,
    "links": 8
  },
  "items": [
    {
      "message_id": "...",
      "message_type": "image",
      "media_id": "...",
      "url": "/api/v1/media/...",
      "filename": "photo.jpg",
      "mime_type": "image/jpeg",
      "file_size": 20480,
      "duration_seconds": null,
      "sender_id": "...",
      "sender": { "user_id": "...", "username": "bob", "display_name": "Bob", "profile_image": null },
      "created_at": "...",
      "cursor": "..."
    }
  ],
  "limit": 40,
  "next_cursor": null,
  "has_more": false
}
```

**Links tab item shape** (`type=links`)

```json
{
  "message_id": "...",
  "message_type": "links",
  "link_url": "https://example.com/path",
  "content_preview": "check this https://example.com/path",
  "sender_id": "...",
  "sender": { "...": "..." },
  "created_at": "...",
  "cursor": "..."
}
```

One text message can yield **multiple** link items (one per unique URL). `counts.links` counts **messages that contain URLs**, not exploded URLs.

### 15.2 Documents

- Upload PDF via `POST /api/v1/media/upload` → category `document`
- Send with `POST .../messages/media` and `"type": "document"`
- Gallery tab `type=document` lists those messages

### 15.3 Rules

- Caller must be able to read the conversation (same access as message history)
- Newest first; `cursor` pages to older items
- Media items require `media_id`; links come from text `https?://…`

---

## Quick endpoint index (this document)

| Feature | Method | Path |
|---------|--------|------|
| Delete messages (me / everyone) | `POST` | `/api/v1/chat/conversations/{id}/messages/delete` |
| Delete chat | `DELETE` | `/api/v1/chat/conversations/{id}` |
| Search messages | `GET` | `/api/v1/chat/conversations/{id}/messages/search` |
| Messages around hit | `GET` | `/api/v1/chat/conversations/{id}/messages/around/{message_id}` |
| Message history | `GET` | `/api/v1/chat/conversations/{id}/messages` |
| Send text (+ reply) | `POST` | `/api/v1/chat/conversations/{id}/messages` |
| Send media (+ reply) | `POST` | `/api/v1/chat/conversations/{id}/messages/media` |
| Edit message | `PATCH` | `/api/v1/chat/conversations/{id}/messages/{message_id}` |
| Contact detail | `GET` | `/api/v1/chat/conversations/{id}/contact` |
| Conversation media gallery | `GET` | `/api/v1/chat/conversations/{id}/media` |
| Friendship status | `GET` | `/api/v1/friends/status/{user_id}` |
| Set / clear nickname | `PUT` / `DELETE` | `/api/v1/friends/nicknames/{user_id}` |
| Block | `POST` | `/api/v1/friends/block` |
| Unblock | `DELETE` | `/api/v1/friends/block/{user_id}` |
| List blocked | `GET` | `/api/v1/friends/blocked` |
| Get / update profile | `GET` / `PATCH` | `/api/v1/profile/me` |
| Username check | `GET` | `/api/v1/profile/username/check` |
| Login verify (single session) | `POST` | `/api/v1/auth/login/verify` |
| Refresh tokens | `POST` | `/api/v1/auth/refresh` |
| Pin message | `POST` | `/api/v1/chat/conversations/{id}/messages/{message_id}/pin` |
| Unpin message | `DELETE` | `/api/v1/chat/conversations/{id}/messages/{message_id}/pin` |
| List pins | `GET` | `/api/v1/chat/conversations/{id}/pins` |
| Forward messages | `POST` | `/api/v1/chat/messages/forward` |
| Share contact | `POST` | `/api/v1/chat/messages/share-contact` |
| Send contact in chat | `POST` | `/api/v1/chat/conversations/{id}/messages/contact` |
| WebSocket | `GET` | `/api/v1/chat/ws` |

---

*Generated from the IUQT API handlers and service contracts. For the full platform catalog (auth, groups CRUD, calls, media upload), see `COMPLETE_API_DOCUMENTATION.md`.*