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

## Project layout

- `cmd/api` — application entrypoint
- `internal/` — private application code (config, modules, middleware, workers)
- `pkg/utils` — small shared helpers
- `configs/` — deployment and environment config files
- `scripts/` — utility scripts
- `docs/` — project context and architecture reference

See `docs/PROJECT_CONTEXT.md` for requirements and technology decisions.
