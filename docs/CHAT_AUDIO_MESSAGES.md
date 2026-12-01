# Audio messages / voice notes (one-to-one chat)

Audio messages follow the same private-chat media flow as images and videos. Binary audio is never stored on the message document or sent over WebSocket.

## HTTP

### `POST /api/v1/chat/conversations/{conversation_id}/messages/media`

Request:

```json
{
  "media_id": "674d00000000000000000003",
  "type": "audio",
  "duration_seconds": 18
}
```

`duration_seconds` is optional. When present it must be an integer from 1 to 600.

Rules:

- Sender comes from the access token.
- Conversation must be private; sender must be a participant.
- Friendship / `can_message` rules are unchanged.
- `media_id` must exist, belong to the sender, and have category `audio`.
- Image/video media IDs are rejected on `type: "audio"`.

Response (`201`) includes `message_type: "audio"`, `media_id`, optional `duration_seconds`, and retrieval `url` (`/api/v1/media/{media_id}`).

## Retrieval

`GET /api/v1/media/{media_id}` uses the same participant-aware authorization as other media:

- Uploader can always retrieve.
- Other conversation participant can retrieve after the audio is attached to a persisted message.
- Unsent uploads remain owner-only.

## WebSocket

Client event:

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

Server events reuse existing names (`message.sent`, `message.new`, `message.delivered`, `message.read`). No audio bytes are sent over the socket.

## History / conversation list

Audio messages appear with `message_type: "audio"`, `media_id`, and `duration_seconds` when available. Text, image, and video responses remain compatible.

## Upload limits

Audio uses the shared media upload foundation (`MEDIA_MAX_UPLOAD_SIZE_MB`, default 5). There is no separate audio size cap.
