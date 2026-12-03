# IUQT Architecture Document (Access, Chat Sync, RTC, Deployment)

> Expands the high-level topology in [02-技术架构与全球化部署.md](./02-技术架构与全球化部署.md) (*Global architecture*).  
> Chinese edition: [架构文件.md](./架构文件.md).  
> Audience: architecture, SRE/ops, client engineers. Implementation: `backend/`, `runing_server/`, `api/`.

---

## 1. One-sentence model

**One Region PoP per country/area**: clients connect only to the **local Gateway (edge entry)**; business and chat data live in **local PostgreSQL**; cross-region sync uses **NATS JetStream + relay-worker**; real-time media runs on the **Agora global network**—IUQT issues tokens and enforces policy only.

---

## 2. Global topology (target: 5 Regions; ship with 3 PoPs first)

```text
                         ┌─────────────────────────────────┐
                         │  GeoDNS / smart DNS / CDN / WAF │
                         │  sg.api / us.api / cn.api ...   │
                         └───────────────┬─────────────────┘
                                         │
     ┌───────────┬───────────┬───────────┼───────────┬───────────┐
     ▼           ▼           ▼           ▼           ▼           ▼
   CN PoP      SG PoP      ME PoP      US PoP    LATAM PoP
 (residency)  (AP hub)     (Middle East) (NA)      (LatAm)
     │           │           │           │           │
     │  Each PoP = full Region stack (see §4)         │
     │           │           │           │           │
     └───────────┴───────────┴─────┬─────┴───────────┘
                                   │
                    NATS Leaf :7422 (inter-region bus; not a client entry)
```

| Region code | Typical coverage | `home_region` examples |
|---|---|---|
| `cn` | Mainland China | phone +86 |
| `sg` | Southeast Asia & other APAC | +65, +66, +62 … |
| `me` | Middle East | +971, +966 … |
| `us` | North America | +1, +1-CA … |
| `latam` | Latin America | +55, +52 … |

At registration: `phone_code → home_country → home_region`, embedded in the JWT. Clients **must call the API for `home_region`** (`REGION_AFFINITY=1` enforces this on WebSocket).

---

## 3. How clients connect per country (Regional Connection Agent)

**Connection Agent** here means: **regional Gateway + ConnManager**—no business logic; only admission, auth, long-lived connections, and online push.

### 3.1 Connection model

```mermaid
flowchart LR
  subgraph Client[Flutter client]
    HTTP[HTTPS /v1/*]
    WS[WebSocket /ws]
    AGORA[Agora SDK]
  end

  subgraph RegionPoP[Local Region PoP]
    GW[gateway connection agent]
    IC[im-core business]
    PG[(PostgreSQL)]
    RD[(Redis)]
    NATS[NATS JetStream]
  end

  HTTP --> GW
  WS --> GW
  GW -->|proxy /v1| IC
  GW -->|JWT + realtime frames| WS
  IC --> PG
  IC --> NATS
  GW --> RD
  AGORA -.media plane.-> AgoraCloud[Agora global SFU/CDN]
  IC -.issue RTC tokens.-> Client
```

| Channel | Purpose | Handler |
|---|---|---|
| `HTTPS {region}.api/v1/*` | Register, send message, history, meeting/live APIs | gateway → im-core |
| `WSS {region}.api/ws?token=jwt` | **Downlink**: new messages, revoke, kick | **gateway only** (im-core has no public WS) |
| Agora channel | Group meeting / content live AV | **client ↔ Agora**; channel name & token from im-core |

**Sending chat is not over WebSocket**: client uses `POST /v1/messages`; when the peer is online, gateway consumes `iuqt.local.im.msg.created` from NATS and **pushes over WS**.

### 3.2 Client region selection (same in every country)

| Step | Behavior |
|---|---|
| 1 | Cold start: any reachable bootstrap → `GET /v1/meta/countries` |
| 2 | User picks phone code → build `{region}.api` from `countries[].region` |
| 3 | OTP / register / login → persist `user.home_region` + JWT |
| 4 | All later HTTP + WS target **home** Gateway |
| 5 | Travel: GeoDNS may fetch meta nearby, but IM primary path stays on `home_region` |

Details: [api/00-flutter-接入指南.md](../api/00-flutter-接入指南.md) (Chinese; API paths are English).

### 3.3 Multi-active Gateway (same Region, many nodes)

Horizontally scale multiple gateway processes per Region:

| Setting | Role |
|---|---|
| `GATEWAY_NODE_ID` | Globally unique per instance (e.g. `sg-gw-1`, `sg-gw-2`) |
| Redis `iuqt:presence:{user}` | Cross-node online map |
| NATS durable `gateway-ws-{node_id}` | Per-node consumer so no missed fan-out |

Terminate TLS at LB/Nginx on `:443` and forward to several `:8080` backends.

---

## 4. Components inside one Region

### 4.1 Processes (current codebase)

| Process | Role | Depends on |
|---|---|---|
| **gateway** | Connection agent: HTTP/WS, rate limit, JWT, proxy | Redis, NATS, im-core URL |
| **im-core** | Modular monolith: auth, session, msg, group, meeting, live, video, billing… | PostgreSQL, Redis, NATS, MinIO or local media |
| **notify-worker** | Offline push (FCM/APNs/webhook) | PostgreSQL, NATS |
| **relay-worker** | Cross-region outbox publish + inbound apply | PostgreSQL, NATS, Leaf |
| **postgres** | Regional primary data (**not shared across Regions**) | disk |
| **redis** | Cache, presence, policy cache | — |
| **nats** | In-region events + JetStream + **Leaf 7422** | — |
| **minio** | Regional object store (or `MEDIA_BACKEND=local`) | — |

### 4.2 Logical modules (crates inside im-core)

Chat, policy, meetings, and live run in **one im-core process**, isolated by crates (no cross-module direct DB access):

```text
iuqt-auth / iuqt-session / iuqt-msg / iuqt-group
iuqt-meeting / iuqt-live / iuqt-video / iuqt-billing …
```

Later, split notify, relay, or msg into separate processes per [08-服务拆分与通信.md](./08-服务拆分与通信.md).

### 4.3 Manager layer (phase 1)

| Manager | Responsibility |
|---|---|
| DbManager | PostgreSQL pool, migrations, health |
| RedisManager | Timeouts, circuit breaker |
| NatsManager | JetStream, reconnect, consumers |
| ConnManager | **gateway-only** connection registry / kick |
| ConfigManager | Country list, feature flags, sensitive words hot reload |

---

## 5. Chat synchronization

### 5.1 Same country / same Region (main path)

```text
Sender app
  → POST /v1/messages (local gateway → im-core)
  → write to local PG + policy / sensitive-word checks
  → NATS iuqt.local.im.msg.created
       ├→ local gateway: WS push to online recipients
       └→ notify-worker: offline push

Receiver app
  → WS `im.msg.created` (incremental)
  → or GET /v1/messages/{conversation_id} (backfill / cold start)
```

Notes:

- **Strong write consistency** in the sender’s home Region PG (session anchoring: §6).
- No relay when traffic stays inside one Region.

### 5.2 Cross-border / cross-Region

```text
Sender Region (e.g. SG)
  im-core: write messages + relay_outbox
  relay-worker: publish NATS iuqt.relay.{us}.im.msg.deliver

         ═══ NATS Leaf (7422, inter-region) ═══

Receiver Region (e.g. US)
  relay-worker: consume → relay_inbox → write local PG
  (optional directory replica users with replica_source)
  gateway: WS push / notify-worker: offline push
```

| Data | Where it lives |
|---|---|
| User master record | **Each user’s `home_region` PG** |
| Cross-border message body | **Receiver Region PG** (delivered copy) + sender Region keeps sender-side row |
| Cross-region user stub | Receiver PG `replica_source` rows for session/push |

Config: `RELAY_PEER_REGIONS` (im-core + relay-worker). Leaf templates: `runing_server/docker/nats-leaf-*.conf.example`.

### 5.3 Online / offline / multi-device

| Scenario | Mechanism |
|---|---|
| Online | NATS → gateway.ConnManager → WS |
| Offline | notify-worker ← `msg.created` |
| Revoke | HTTP revoke + NATS `im.msg.revoked` → WS |
| Kick | Admin / revoke device → `conn.kick` → WS `kicked` |
| Read receipts | HTTP; peer read list needs `READ_RECEIPT` entitlement |

### 5.4 Chat sync is **not** global DB replication

- There is **no** single worldwide PostgreSQL.
- Cross-region is **not** full bidirectional real-time dual-write; use **outbox + unidirectional relay**.
- On failure: outbox backlog; replay after Leaf recovers.

---

## 6. Data anchoring and residency

| Conversation / asset | Write anchor |
|---|---|
| Same-country 1v1 / group | Users’ home Region or conversation creation Region (policy + `home_country`) |
| Cross-border 1v1 | After policy allows, messages relay into peer Region DB |
| Media URLs | Upload to **author’s home Region** MinIO/S3; cross-region is URL reference (CDN copy is later) |
| Short-video metadata | Author `origin_country` pool; distribution is logical pool entry—see [13-短视频分发与拉取.md](./13-短视频分发与拉取.md) |

---

## 7. Real-time audio/video (no self-hosted media servers)

> **New IUQT stack (supersedes this section’s Agora choice):** media is **LiveKit**, not Agora. Product keeps **local** (same-country) vs **international** (cross-country) as **logical** call types. **NOW:** one LiveKit Cloud project for both types; Go backend mints tokens. **LATER:** evaluate extra LiveKit deployments for CN / SG / ME only if required — not one project per country or backend by default. Backend region ≠ LiveKit media region. Full plan: [`docs/PROJECT_CONTEXT.md`](../PROJECT_CONTEXT.md) §10. Agora details below remain historical reference for the previous project only.

IUQT does **not** deploy SFU/MCU servers; all media is **Agora** (previous project).

### 7.1 Two room kinds

| room_kind | Product | Token APIs | Policy anchor |
|---|---|---|---|
| `group_meeting` | Group meeting (chat module) | `POST /v1/meetings/start` → join | Group membership, `MEETING_NOT_GROUP_MEMBER` |
| `content_live` | Content live (video module) | `POST /v1/live/rooms` → watch | Home-country watch / cross-border `LIVE_WATCH` or `CONTENT_DIST` |

```text
Flutter ──(RTC SDK)──► Agora global network ◄── other peers
   ▲
   │ token + channel_name + uid
   │
 im-core (iuqt-meeting / iuqt-live + agora_token)
```

Env: `AGORA_APP_ID`, `AGORA_APP_CERTIFICATE` (without cert, dev `iuqt1.*` tokens—no real calls).

### 7.2 Relation to IM

- In-meeting text and live comments: **IUQT HTTP IM**, not Agora messaging.
- Billing: on meeting end / live end—im-core charges **Credit** per minute (regional PG ledger).

See [07-直播与音视频选型.md](./07-直播与音视频选型.md).

### 7.3 Compliance (incl. CN)

- Live **force-end**: `POST /v1/admin/live/rooms/{id}/force-end` (moderation hook).
- Full cloud recording pipeline not in phase 1; CN rules via residency packs + ops workflow.

---

## 8. Deployment architecture

### 8.1 Two ops modes

| Mode | Use case | Doc |
|---|---|---|
| **Docker Compose full stack** | Production Region PoP (Ubuntu 24.04) | [runing_server/DEPLOY.md](../runing_server/DEPLOY.md) |
| **Release bare metal** | Tune config, file logs, debug | [runing_server/DEPLOY-BAREMETAL.md](../runing_server/DEPLOY-BAREMETAL.md) |
| **Three-region mesh** | SG / US / ME + Leaf | [runing_server/DEPLOY-3REGION.md](../runing_server/DEPLOY-3REGION.md) |

### 8.2 One Region server (standard stack)

```text
┌─────────────────────────────────────────────────────────────┐
│ Ubuntu 24.04 — one machine = one full Region stack            │
├─────────────────────────────────────────────────────────────┤
│  :443 ──► Nginx/Caddy ──► gateway:8080                       │
│                              │                                │
│                    im-core:8081 (internal)                      │
│                    notify-worker / relay-worker               │
├─────────────────────────────────────────────────────────────┤
│  postgres:5432  redis:6379  nats:4222,7422,8222  minio:9000  │
└─────────────────────────────────────────────────────────────┘
```

### 8.3 Per-service config (operations)

```text
/opt/iuqt/region-sg/
  shared.env          # JWT (same across Regions), DATABASE_URL, NATS, Redis
  gateway.env         # GATEWAY_NODE_ID, IM_CORE_URL, REGION_AFFINITY
  im-core.env         # media, Agora, RELAY_PEER_REGIONS
  notify-worker.env   # FCM/APNs
  relay-worker.env    # peer Region list
  infra.env           # Compose ports (Docker only)
```

See [runing_server/env/README.md](../runing_server/env/README.md) (Chinese ops notes).

### 8.4 NATS Leaf (phase 1 recommendation)

**Hub-and-spoke** (e.g. SG as hub): US/ME leaf only to SG for simpler ops.  
Full mesh when cross-region traffic grows.

Firewall: **7422 only to trusted peer Region IPs**—never 0.0.0.0/0.

### 8.5 No dedicated “NATS relay machine”

Inter-region bus is each PoP’s NATS + Leaf. A separate global NATS cluster is optional at very high scale only.

---

## 9. Security and secrets

| Item | Rule |
|---|---|
| `JWT_SECRET` | **Identical across all Regions** (cross-region token validation) |
| DB / MinIO passwords | **Unique per Region** |
| TLS | Public internet: HTTPS / WSS only |
| Admin | `X-Admin-Token` for ops—never in mobile apps |

---

## 10. Observability (recommended)

| Path | Trace / logs |
|---|---|
| Client HTTP | `x-trace-id`: gateway → im-core |
| Messages | im-core → NATS → gateway / notify / relay |
| Cross-region | `relay_outbox` status, `relay-worker` logs |
| Metrics | gateway `/metrics`, im-core `/metrics`, NATS `:8222` |

Bare metal debug: `runing_server/release/logs/*.log`, `RUST_LOG=debug,...`.

---

## 11. Code and doc index

| Topic | Path |
|---|---|
| Product / residency | `doc/02`, `doc/03` |
| Service split | `doc/08` |
| Phase 1/2 scope | `doc/09`, `doc/10` |
| Client API | `api/` |
| OpenAPI contract | `backend/proto/iuqt/v1/openapi.yaml` |
| Route source of truth | `backend/services/im-core/src/routes.rs` |
| WebSocket behavior | `api/02-WebSocket.md` |

---

## 12. Mapping to the “global architecture” diagram in doc 02

The **Global Control Plane** box in [02-技术架构与全球化部署.md](./02-技术架构与全球化部署.md) (identity routing, global ledger, bot catalog) is **phase-1 decentralized**: each Region’s PostgreSQL + relay sync—no single central host. Credit is **mastered in the user’s home Region** first; global reconciliation is a later step.

**PoP “API + IM + Live + Agora token”** = this doc’s **gateway + im-core + Agora token minting**.

**Per-country connection Agent** = **regional gateway (ConnManager + Redis presence)**—clients use only this entry.

---

## Revision history

| Date | Notes |
|---|---|
| 2026-08 | Initial: access, chat sync, Agora, Docker/bare metal, 3-PoP topology |
| 2026-08 | English edition `architecture-document-en.md` |
