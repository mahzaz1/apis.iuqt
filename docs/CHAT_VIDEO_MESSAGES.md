# Video messages (one-to-one chat)

Video messages follow the same private-chat media flow as images. Binary files are never stored on the message document or sent over WebSocket.

## HTTP

### `POST /api/v1/chat/conversations/{conversation_id}/messages/media`

Request:

```json
{
  "media_id": "674d00000000000000000002",
  "type": "video"
}
```

Rules:

- Sender comes from the access token.
- Conversation must be private; sender must be a participant.
- Friendship / `can_message` rules are unchanged.
- `media_id` must exist, belong to the sender, and have category `video`.
- Image and audio media IDs are rejected on `type: "video"`.

Response (`201`) includes `message_type: "video"`, `media_id`, and retrieval `url` (`/api/v1/media/{media_id}`).

## Retrieval

`GET /api/v1/media/{media_id}` uses the same participant-aware authorization as images:

- Uploader can always retrieve.
- Other conversation participant can retrieve after the video is attached to a persisted message.
- Unsent uploads remain owner-only.

## WebSocket

Client event:

```json
{
  "type": "message.send_video",
  "data": {
    "conversation_id": "...",
    "media_id": "..."
  }
}
```

Server events reuse existing names (`message.sent`, `message.new`, `message.delivered`, `message.read`). Image `message.send_image` is unchanged.

## History / conversation list

Video messages appear with `message_type: "video"` and `media_id`. Text and image fields remain compatible.
