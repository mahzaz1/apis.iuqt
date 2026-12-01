# IUQT API

Multi-region social and communication backend for IUQT.

## Stack

- Go
- MongoDB
- Redis
- NATS JetStream
- WebSocket
- LiveKit
- Cloudinary

## Run

```bash
go run ./cmd/api
```

## Media uploads

Local authenticated media upload is available at `POST /api/v1/media/upload`. Retrieval at `GET /api/v1/media/{media_id}` is allowed for the uploader and, after media is sent in a private chat, the other participant. See `docs/MEDIA_UPLOAD.md`, `docs/CHAT_IMAGE_MESSAGES.md`, `docs/CHAT_VIDEO_MESSAGES.md`, and `docs/CHAT_AUDIO_MESSAGES.md`.

## Project layout

- `cmd/api` — application entrypoint
- `internal/` — private application code (config, modules, middleware, workers)
- `pkg/utils` — small shared helpers
- `configs/` — deployment and environment config files
- `scripts/` — utility scripts
- `docs/` — project context and architecture reference

See `docs/PROJECT_CONTEXT.md` for requirements and technology decisions.
