# Image messages (one-to-one chat)

Image messages reuse the existing private chat pipeline. Binary files are never stored on the message document or sent over WebSocket.

## HTTP

### `POST /api/v1/chat/conversations/{conversation_id}/messages/media`

Request:

```json
{
  "media_id": "674d00000000000000000001",
  "type": "image"
}
```

Rules:

- Sender comes from the access token.
- Conversation must be private; sender must be a participant.
- Receiver is the other participant; friendship / `can_message` rules are unchanged.
- `media_id` must exist, belong to the sender, and have category `image`.
- Video/audio media IDs are rejected on `type: "image"` (use `type: "video"` for videos).

Response (`201`) includes `message_type`, `media_id`, and a secure retrieval `url` (`/api/v1/media/{media_id}`).

## WebSocket

Client event:

```json
{
  "type": "message.send_image",
  "data": {
    "conversation_id": "...",
    "media_id": "..."
  }
}
```

Server events reuse existing names:

- `message.sent` to the sender
- `message.new` to the receiver (includes `media_id`, `url`, `cursor`, `unread_count`)
- `message.delivered` / `message.read` unchanged

## History / conversation list

Image messages appear with `message_type: "image"` and `media_id`. Text message fields remain unchanged.
