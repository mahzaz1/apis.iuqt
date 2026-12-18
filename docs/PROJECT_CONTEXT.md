# IUQT - Project Context

## 1. Project Overview

IUQT is a multi-country social media and communication backend project.

We are developing a completely new backend from scratch using Golang and MongoDB.

The system will support multiple regional servers, user authentication, friendships, real-time messaging, cross-country communication, media management, voice/video calls and live streaming.

The existing architecture document in `docs/reference/architecture-document-en.md` describes the previous project's architecture and workflows. Use it as the primary reference for understanding the intended functionality and system behavior.

**Important:** The old document is a reference, not the final technology specification. Follow the new technology stack and requirements defined in this file.

## 2. Technology Stack

- Backend Language: Golang
- Database: MongoDB
- Cache and Presence: Redis
- Inter-region Messaging: NATS JetStream
- Real-time Communication: WebSocket
- Voice, Video and Live Streaming: LiveKit
- Media Storage and Delivery: Local authenticated media storage
- Deployment: Compiled Go binary programs

## 3. Regional Architecture

### Current infrastructure (today)

- **One** Go backend server, deployed in **Singapore**.
- **One** MongoDB database.
- Redis for presence / cache.
- One-to-one and group chat already implemented.
- WebSocket for real-time application communication.

These are **regional** backend deployments (country/area PoPs), **not** one server per every user country.

### Planned backend deployment regions

Near-term planned regional backends:

- China (CN)
- Singapore (SG)
- Middle East (ME)

The older architecture reference also mentioned United States (US) and Latin America (LATAM); those are **not** part of the current near-term deployment plan unless reconfirmed.

Each future region will have its own backend deployment, configuration and regional database.

The same Go codebase should be deployable across different regions.

Regional services must communicate securely when cross-region operations are required.

**Important:** A Go backend **region** (where the API process runs) is not the same thing as a LiveKit **media** region or project. See §10.

## 4. Main Backend Components

### 4.1 Gateway

- Main entry point for client HTTP requests.
- Handle WebSocket connections.
- JWT authentication.
- Rate limiting.
- Manage user connections.
- Route requests to internal business services.

### 4.2 Authentication

Complete authentication module scope:

- User registration with phone number and country code.
- Determine home country from the phone country code.
- Map detected home country to the appropriate home region.
- Globally unique phone numbers across all regions.
- Phone registration and login verification using OTP (fixed development code now; SMS in production).
- Registration OTP and login OTP purposes remain separate.
- Optional email binding with email verification code (separate from phone authentication).
- JWT access and refresh tokens issued after successful phone OTP verification.
- Refresh token and session management.
- Logout and session invalidation.
- Future production SMS OTP verification for registration and login (see §5.5).

Authentication rules:

- Email is not used for registration or login.
- Optional email binding is separate from phone authentication.
- No password-based authentication.
- No forgot-password or reset-password flows.
- No IP-based country detection for authentication or home-region assignment.
- Do not build SMS provider integration during current development.

### 4.3 Business Logic

- Friend requests and relationships.
- Accepting and rejecting friend requests.
- Blocking and unblocking users.
- Country access permissions.
- Payment and credit management.
- Groups, meetings and other business operations.

### 4.4 Chatting

- One-to-one messaging.
- Group conversations.
- Message history.
- Message delivery and read status.
- Online and offline messaging.
- Cross-region message synchronization.
- WebSocket message delivery.

### 4.5 Live Server

- Integrate LiveKit for voice calls, video calls, and live streaming (see §10).
- Classify calls as **local** or **international** (logical categories by participant countries).
- **Now:** use one LiveKit Cloud project for both call types.
- **Later (if required):** select among multiple LiveKit configurations using configurable country/routing rules — do not implement multi-project routing yet.
- Manage call and live-room lifecycle, authZ, and WebSocket call notifications.
- Generate secure LiveKit participant tokens on the Go backend.
- Keep LiveKit API keys and secrets on the backend only.

### 4.6 Resource Server

- Image uploads via local authenticated media storage.
- Video uploads via local authenticated media storage.
- File management.
- Store media IDs and metadata in MongoDB.
- Manage media access and deletion.
- Retrieve media through authenticated/public media endpoints.

## 5. Authentication, Registration and Regional Assignment

### 5.1 Current Development Behavior (fixed OTP `123456`)

During current development:

- Users register using their phone number and country code.
- The system determines the user's home country from the phone country code.
- The system maps the detected home country to the appropriate home region.
- Phone numbers must be globally unique across all regions.
- The user account is created in the appropriate regional database.
- A global identity routing directory is required so phone numbers can be resolved to home regions. Its storage and implementation still require architectural confirmation and must not be assumed.
- Use a fixed development verification code: `123456`.
- The fixed code `123456` must be accepted for phone registration verification and phone login verification.
- Registration OTP and login OTP purposes must remain separate even when both accept the same fixed development code.
- Do not send SMS during development.
- Do not build SMS provider integration yet.
- JWT access and refresh tokens are issued only after successful verification with the fixed development OTP.

### 5.2 Optional Email Binding (Current Development)

- Email binding is optional and is separate from phone authentication.
- Users may bind an email address to an existing phone-based account.
- Bound emails are verified using an email verification code.
- Email is not used for registration or login.
- Email verification does not replace phone identity or phone OTP verification.

### 5.3 Login, Tokens and Sessions (Current Development)

- Users request phone login verification, then submit the fixed development OTP `123456` for the login OTP purpose.
- Registration OTP and login OTP purposes remain separate.
- Successful login OTP verification issues a JWT access token and a JWT refresh token.
- Refresh tokens and sessions must be stored and managed so they can be validated and revoked.
- Logout must invalidate the current session / refresh token.
- The user's home region is included in their authentication information.
- Future requests must follow the user's assigned home region.

### 5.4 Home Region Affinity

The old architecture specifies that users continue using their home-region Gateway for the primary messaging connection, even when travelling to another country.

Home country and home region are assigned from the phone country code during registration. Do not automatically change a user's home region later based on their current IP address.

### 5.5 Production Requirements (SMS OTP)

These requirements apply to production and must not be removed. They replace the fixed development OTP `123456` when an SMS gateway is integrated:

- Replace the fixed development code with real OTP verification through an SMS gateway.
- Integrate an SMS gateway for phone OTP verification and login.
- Registration must send a registration verification OTP through SMS.
- Login must send a separate login OTP through SMS.
- Registration OTPs and login OTPs are separate and cannot be used interchangeably.
- OTPs must support expiration, validation, resend, and attempt limits.
- JWT access and refresh tokens must be issued only after successful SMS OTP verification.
- Do not send SMS while the fixed development OTP flow in §5.1 is active.
- Do not build SMS provider integration until production SMS work is explicitly started.
- The SMS provider will be selected and configured later.

## 6. Chatting Architecture

### Same-Region Messaging

1. Client sends a message through HTTP.
2. Gateway forwards the request to the business/chat service.
3. The message is validated and saved in the regional database.
4. NATS publishes a message-created event.
5. Gateway delivers the message to online users through WebSocket.
6. Offline users receive push notifications.

### Cross-Region Messaging

1. Sender sends a message.
2. Sender's regional server validates permissions.
3. Message is stored in the sender's regional database.
4. An outgoing event is added to the relay outbox.
5. Relay worker publishes the event through NATS JetStream.
6. Receiver's regional relay worker receives the event.
7. Receiver's regional database stores the delivered message copy.
8. Receiver receives the message through WebSocket or push notification.

Cross-region synchronization should use an outbox/inbox approach rather than global database replication.

## 7. Country-Based Communication Permissions

Same-country communication should be free.

Cross-country communication requires the sender to unlock the destination country's communication access.

Examples:

- Pakistan to Pakistan: Free.
- Pakistan to China: China access required.
- Pakistan to India: India access required.

The backend must validate country permissions before allowing cross-country communication.

Payment and credit details must be maintained securely.

## 8. Database Requirements

MongoDB is the primary database.

Database design should cover:

- Users and authentication (phone number, country code, home country, home region, optional email, email verification status).
- Optional email verification codes (value or hash, expiration, validation state).
- SMS OTP records for future production use (value or hash, purpose, expiration, attempts, validation state).
- Global phone number uniqueness across regions.
- Refresh tokens and user sessions (including revocation / invalidation).
- Regional user records.
- Friend relationships.
- Conversations and groups.
- Messages.
- Country permissions.
- Payments and credits.
- Live rooms.
- Media metadata.
- Cross-region synchronization records.
- Media IDs, metadata, and ownership information.

Redis will be used for caching, presence, viewing state, and in-region WebSocket fan-out.
Distributed WebSocket presence uses namespaced Redis keys with per-connection TTL
(`iuqt:presence:conn:{user_id}:{connection_id}` and `iuqt:presence:user:{user_id}`).
Conversation viewing uses `iuqt:presence:viewing:*` so every API replica can suppress tray push.
Cross-replica real-time delivery uses Redis Pub/Sub channel `iuqt:realtime:fanout`
(`realtime.Fanout`): every user-targeted WebSocket envelope is published so sockets on
other API instances receive the same event. Pub/Sub is best-effort; clients must still
sync history on reconnect. NATS JetStream remains the planned durable/cross-region bus.

Design the database to support regional data ownership and reliable synchronization.

## 9. Real-Time Communication

WebSocket will handle real-time application communication, including:

- New messages.
- Message updates.
- Message revocation.
- User online/offline status.
- Connection management.
- Notifications and other real-time events.

HTTP APIs will handle sending messages, retrieving message history and other business operations.

## 10. Voice, Video and Live Streaming

LiveKit replaces Agora from the previous implementation.

Pakistan / China / Singapore examples below illustrate **logical call types** and participant countries. They are **not** a requirement to stand up a LiveKit project per country, and they are separate from the planned backend regions **CN / SG / ME** (§3).

### 10.1 Logical call types (product)

IUQT calling has two **logical** types. These categories matter for product/billing/permissions and future routing — they do **not** automatically require separate LiveKit projects.

#### A. Local calling

- Users calling within the **same country**.
- Example: Pakistan user calling another Pakistan user.

#### B. International calling

- Users calling users in **different countries**.
- Example: Pakistan user calling a China user.

### 10.2 Architecture principles

- **Go backend region ≠ LiveKit media region.** Hosting the API in Singapore does **not** mean all media must “run through Singapore.”
- A **single** Go backend can connect to **multiple** LiveKit projects/deployments (future).
- **Multiple** Go backends can share the **same** LiveKit project.
- **One** LiveKit project can serve users from **many** countries.
- **Local** and **international** are logical call categories; they do **not** automatically require separate LiveKit projects.
- Future country→LiveKit mapping and routing rules must be **configurable**, not hardcoded.
- Do **not** automatically create one LiveKit project per backend server or per country.
- Do **not** confuse LiveKit **project data region** with **media server location** / edge routing.

### 10.3 Current implementation plan (NOW)

Infrastructure today: one Singapore Go backend, one MongoDB, Redis presence, existing private/group chat + WebSocket (§3).

For the **initial** LiveKit integration:

- Create/use **one LiveKit Cloud project**.
- Use that **same** project for **both** local and international calls.
- Configure **one** Server URL, API Key, and API Secret (held only on the Go backend).
- Go backend generates secure participant tokens.
- LiveKit handles actual audio/video communication.
- Go backend handles authentication, authorization, call lifecycle, and WebSocket call notifications.
- Classify each call as local or international from participant countries for business logic — **but both types use the same LiveKit credentials**.

Do **not** create separate LiveKit projects for different countries now.

Do **not** implement country-specific LiveKit project routing now.

#### NOW — same LiveKit project for all examples

| Caller → callee | Logical type | LiveKit project (NOW) |
|-----------------|--------------|------------------------|
| Pakistan → Pakistan | Local | Current single LiveKit Cloud project |
| Pakistan → China | International | Same project |
| China → China | Local | Same project |
| Singapore → Middle East | International | Same project |

LiveKit Cloud has globally distributed media infrastructure. Exact media routing, availability, and data-residency options must still be checked against LiveKit’s supported deployment options (see §10.6) — hosting the Go API in Singapore alone does not define where media edges terminate.

Responsibility split (NOW):

| Layer | Responsibility |
|-------|----------------|
| Go backend | AuthN/AuthZ, country permissions, call lifecycle, logical local/international classification, mint tokens with the single LiveKit config, WebSocket notifications |
| LiveKit Cloud | Audio/video media for the call |
| Client | Connect using token + server URL returned by the backend; never hold LiveKit API secrets |

LiveKit calling APIs are implemented under `internal/modules/live` (see `docs/LIVEKIT_CALLING_PLAN.md` and `docs/API_DOCUMENTATION.md` §13). Configure `LIVEKIT_URL`, `LIVEKIT_API_KEY`, and `LIVEKIT_API_SECRET` on the backend only.

### 10.4 Future regional expansion plan (LATER)

When IUQT expands with additional backends in **China, Singapore, and Middle East**, evaluate whether **separate** local LiveKit infrastructure is actually required.

Possible future setup (**only if required** — not automatic):

- China local LiveKit, if required.
- Singapore local LiveKit, if required.
- Middle East local LiveKit, if required.
- A separate international LiveKit path, if required.

The number of LiveKit projects/deployments will depend on real needs such as:

- Local media hosting / latency.
- Regulatory / data-residency requirements.
- LiveKit infrastructure availability and options.

If separate configurations become necessary, the Go backend should select the appropriate LiveKit configuration from the participants’ countries and **approved, configurable** calling-routing rules.

Keep this future possibility in mind when designing config shapes later; **do not implement multi-project selection now**.

### 10.5 Corrected earlier assumptions

Earlier notes that implied **separate LiveKit infrastructure for local vs international must exist from day one**, or that **one shared project is definitely insufficient**, are **superseded**.

- **NOW:** one LiveKit Cloud project is the approved plan for both logical call types.
- **LATER:** split only after evaluating CN / SG / ME expansion needs — not one project per country or per backend by default.
- Pakistan/China examples are **illustrative**, not a mandate to provision PK- or CN-specific LiveKit now.
- Backend regions remain **CN / SG / ME** (plus today’s single SG deploy); user countries are a separate dimension.

### 10.6 Unconfirmed decisions (manager / ops approval)

Still open — do not invent answers or lock architecture prematurely:

- Exact LiveKit Cloud plan, project settings, and which LiveKit media / data-residency options meet IUQT requirements.
- Whether self-hosted LiveKit (or a Cloud + self-hosted mix) is needed later for any region (especially China).
- Whether CN / SG / ME expansion actually requires separate local LiveKit deployments.
- Whether international calling needs its own LiveKit project later, or continues on a shared project.
- Concrete configurable routing tables (country pairs → LiveKit config id) when multi-config exists.
- Live streaming rooms: same LiveKit project as 1:1/group calls or separate.
- Credential storage / rotation details for the single project (and later multi-config) on one vs many backends.

Do not create LiveKit projects or credentials from this documentation task. Do not implement LiveKit code until explicitly asked.

## 11. Regional Infrastructure

Each regional deployment should support the required services:

- Gateway.
- Business/chat services.
- Notification worker.
- Cross-region relay worker.
- MongoDB.
- Redis.
- NATS JetStream.
- Media storage.

Services should be designed so they can be independently maintained and scaled when required.

LiveKit does **not** map 1:1 to each backend region. Today one Singapore backend will use **one** LiveKit Cloud project for all calls (§10.3). Future CN / SG / ME backends may share that project or use additional LiveKit deployments only if approved (§10.4).

## 12. Security Requirements

- Secure authentication and authorization.
- Phone number authentication with OTP verification (fixed development OTP `123456` now; real SMS OTP in production — see §5.1 and §5.5).
- Registration OTP and login OTP purposes must remain separate.
- Optional email binding must verify email ownership with an email verification code and stays separate from phone authentication.
- JWT-based authentication (access and refresh tokens) only after successful phone OTP verification.
- Secure refresh token and session storage with logout invalidation.
- Production SMS OTP must support expiration, validation, resend, and attempt limits.
- HTTPS and WSS for public communication.
- Secure internal communication between regions.
- Region-specific database credentials.
- Secure environment configuration.
- Never hardcode passwords, tokens or secrets (including LiveKit API keys / secrets — backend only).
- Validate user permissions on protected operations.

## 13. Development Rules

- Always inspect existing code before making changes.
- Complete only the task requested in the current prompt.
- Develop the project step by step.
- Never implement the entire project in one task.
- Make minimum necessary changes.
- Follow the approved architecture and folder structure.
- Write simple, readable and maintainable Go code.
- Avoid unnecessary abstractions and overengineering.
- Do not add unnecessary dependencies.
- Do not create unnecessary files.
- Never invent missing business requirements.
- Ask for clarification when an important requirement is unclear.
- Preserve existing functionality when modifying code.
- Test each implementation step before moving forward.
- Do not start future tasks without explicit instructions.

After completing each task, report:

1. Files created or modified.
2. What was implemented.
3. How to test the changes.
4. Any remaining issues.

## 14. Important Development Instructions

Before implementing any feature:

1. Read this PROJECT_CONTEXT.md.
2. Read relevant sections of the old architecture reference when necessary.
3. Follow the new technology stack specified here.
4. Understand the existing project structure.
5. Implement only the requested task.

Do not blindly copy the old project's code, technology choices or implementation details.

The goal is to rebuild IUQT from scratch while preserving the intended architecture, workflows and business functionality.

## 15. Requirements Still Requiring Confirmation

- Final regional routing behavior and exceptions for CN / SG / ME backends.
- MongoDB regional database and synchronization design.
- Global identity routing directory storage and implementation.
- SMS provider selection and configuration for production OTP.
- Payment and credit business rules.
- Media storage scaling and CDN/delivery strategy (if needed later).
- Final separation of backend services and deployment processes.
- Flutter API integration details.

### LiveKit (see §10)

**Documented current plan (NOW):** one LiveKit Cloud project; logical local vs international call types; same credentials for both; backend mints tokens; no country-specific LiveKit routing yet.

**Still unconfirmed (LATER / ops):** whether CN / SG / ME need separate local LiveKit; whether international needs its own project; Cloud vs self-hosted mix; media routing / data-residency fit; live streaming vs calls project layout; multi-config routing tables. Details in §10.6.

Do not make permanent architectural decisions about these unresolved points without confirmation.

---

**Project:** IUQT  
**Backend:** Golang  
**Database:** MongoDB  
**Architecture:** Multi-region distributed system  
**Development Approach:** Small, incremental and tested tasks