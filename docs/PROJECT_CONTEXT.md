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
- Media Storage and Delivery: Cloudinary
- Deployment: Compiled Go binary programs

## 3. Regional Architecture

The system will support multiple geographical regions.

Planned regions from the existing architecture:

- China (CN)
- Singapore (SG)
- Middle East (ME)
- United States (US)
- Latin America (LATAM)

The initial deployment is expected to start with three regions.

Each region will have its own backend deployment, configuration and regional database.

The same Go codebase should be deployable across different regions.

Regional services must communicate securely when cross-region operations are required.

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

- Integrate LiveKit.
- Voice calls.
- Video calls.
- Live streaming rooms.
- Live room management.
- Generate and validate LiveKit access tokens.

### 4.6 Resource Server

- Image uploads through Cloudinary.
- Video uploads through Cloudinary.
- File management.
- Store Cloudinary asset IDs and URLs in MongoDB.
- Generate secure upload signatures when required.
- Manage media access and deletion.
- Retrieve media using Cloudinary URLs.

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
- Cloudinary asset IDs and media URLs.
- Media metadata and ownership information.

Redis will be used for caching, presence and temporary data.
Distributed WebSocket presence uses namespaced Redis keys with per-connection TTL
(`iuqt:presence:conn:{user_id}:{connection_id}` and `iuqt:presence:user:{user_id}`).
Presence tracks online connections across instances; it does not deliver chat messages
across servers (NATS JetStream will handle that later).

NATS JetStream will be used for regional events and cross-region communication.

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

LiveKit will replace Agora from the previous implementation.

The backend will:

- Generate LiveKit access tokens.
- Manage room creation and access.
- Validate room permissions.
- Handle meeting and live-room business logic.
- Manage room lifecycle and user access.

Actual audio/video media transmission will be handled by LiveKit.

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
- Never hardcode passwords, tokens or secrets.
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

- Exact initial deployment regions.
- Final regional routing behavior and exceptions.
- MongoDB regional database and synchronization design.
- Global identity routing directory storage and implementation.
- SMS provider selection and configuration for production OTP.
- Payment and credit business rules.
- Cloudinary deployment, account configuration, and media delivery details.
- Final separation of backend services and deployment processes.
- LiveKit deployment and configuration.
- Flutter API integration details.

Do not make permanent architectural decisions about these unresolved points without confirmation.

---

**Project:** IUQT  
**Backend:** Golang  
**Database:** MongoDB  
**Architecture:** Multi-region distributed system  
**Development Approach:** Small, incremental and tested tasks