# IUQT API

Multi-region social and communication backend for IUQT.

## Stack

- Go
- MongoDB
- Redis
- NATS JetStream
- WebSocket
- LiveKit (voice/video calls; one Cloud project for local + international; see `docs/LIVEKIT_CALLING_PLAN.md`)
- Local media storage (authenticated upload / retrieval)

## Run

```bash
go run ./cmd/api
```

## Media uploads

Local authenticated media upload is available at `POST /api/v1/media/upload`. Retrieval at `GET /api/v1/media/{media_id}` is allowed for the uploader and, after media is sent in a private chat, the other participant.

## Project layout

- `cmd/api` — application entrypoint
- `internal/` — private application code (config, modules, middleware, workers)
- `pkg/utils` — small shared helpers
- `configs/` — deployment and environment config files
- `scripts/` — utility scripts
- `docs/` — project context, deploy guide, and Flutter client guide

See `docs/PROJECT_CONTEXT.md` for requirements and technology decisions.  
See `docs/API_DOCUMENTATION.md` for complete human-readable API docs (all flows, endpoints, payloads, responses).  
See `docs/FLUTTER_IMPLEMENTATION_GUIDE.md` for the Flutter client implementation guide.
