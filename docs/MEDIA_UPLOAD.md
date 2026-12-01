# Media upload (local foundation)

Authenticated local media upload for IUQT one-to-one chat. Image, video, and audio (voice note) messages can reference uploaded media via `media_id`.

## Endpoints

### `POST /api/v1/media/upload`

- Requires a valid Bearer access token.
- Uploader identity comes from the access token, never from the request body.
- Body: `multipart/form-data` with a single field named `file`.
- One file per request.
- Default maximum size: **5 MB** (`MEDIA_MAX_UPLOAD_SIZE_MB`, default `5`).
- Content is sniffed from file bytes. Filename and client MIME type are not trusted.

Success response (`201`):

```json
{
  "media_id": "674d00000000000000000001",
  "category": "image",
  "mime_type": "image/jpeg",
  "file_size": 12345,
  "url": "/api/v1/media/674d00000000000000000001"
}
```

Internal filesystem paths are never returned.

### `GET /api/v1/media/{media_id}`

- Requires a valid Bearer access token.
- The uploader can always retrieve their own file.
- The other private-conversation participant can retrieve image, video, or audio only after that media is attached to a persisted message in their shared conversation.
- Unsent uploads remain owner-only. Unrelated users cannot retrieve the file.
- Authorization uses MongoDB message/conversation data — clients cannot grant access by sending a conversation ID.
- Returns the raw file bytes with the detected `Content-Type`.

## Supported formats

| Category | Formats |
| --- | --- |
| Image | JPEG, PNG, WebP, GIF |
| Video | MP4, MOV (QuickTime), WebM video when codec markers are detectable |
| Audio | MP3, WAV, M4A / MP4 audio, OGG, WebM audio when codec markers are detectable |

Unsupported or unreliable content is rejected.

## Configuration

| Variable | Default | Meaning |
| --- | --- | --- |
| `MEDIA_MAX_UPLOAD_SIZE_MB` | `5` | Max upload size per file in megabytes |
| `MEDIA_UPLOAD_DIR` | `uploads/media` | Local storage directory (created automatically) |

## Storage

- Files are stored on disk under `MEDIA_UPLOAD_DIR` with a server-generated UUID filename.
- Metadata is stored in MongoDB collection `media` (`owner_id`, category, MIME type, size, storage provider/path, timestamps).
- Binary content is **not** stored in MongoDB.
- Storage is behind a small interface so a future Cloudinary (or other) provider can be added without rewriting chat.
- The upload directory is **not** mounted as a public static route.

## Errors

| Situation | Status |
| --- | --- |
| Missing/invalid access token | `401` |
| Missing file / invalid multipart | `400` |
| Unsupported or misleading content | `415` |
| File exceeds configured limit | `413` |
| Non-owner retrieval | `403` |
| Unknown media ID | `404` |
