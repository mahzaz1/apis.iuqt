# IUQT Backend — Push notifications and message tick repair guide

**Audience:** Go backend developer and Cursor  
**Scope:** JPush service, push targeting, socket presence and fallback, delivery confirmations, read receipts and recovery.  
**Source reviewed:** [apis.iuqt — main](https://github.com/mahzaz1/apis.iuqt) snapshot `5d0cb3d0d5ce76a9087ea47a8fd5eefb6150c9df` (17 December 2026).  
**Companion:** `IUQT_FLUTTER_PUSH_AND_TICKS_FIX_GUIDE.md`.

This document is a source-code audit with an implementation plan, not a production test report. Actual deployed environment variables, JPush account features, receipt callbacks, database records and device-level delivery were not available for testing. Verify against the currently deployed commit and current JPush account. Line numbers are from the reviewed snapshot. Never share real AppSecret/master secret, auth tokens or full user registration IDs in reports.

## 1. Executive conclusion: where is the issue?

There are problems on both sides. Do not assign all responsibility to sockets or Flutter alone.

**Push while app closed:** The backend already has JPush REST integration, offline/tray push code, device targeting, and delivery-confirmation components. However, it can suppress native pushes when stale foreground/chat presence says the recipient is viewing the message. There is no reliable per-message ACK fallback for that decision. It also hides errors in important push and delivery-confirmation paths. Flutter currently lacks manufacturer-channel integration, and iOS configuration requires verification. Native notification delivery and server-side decisions both need to succeed.

**Single grey tick while receiver's app is closed:** The backend correctly no longer treats enqueueing a socket packet as actual delivery. It expects Flutter ACK or verified provider delivery. A closed process cannot reliably send a Flutter ACK; the JPush report/callback pipeline must work if the desired two-grey-tick definition includes device-level push delivery. Current confirmation logic and error handling have multiple problems. Sender-side receipt reconciliation is also incomplete.

### Findings and ownership

| ID | Confirmed source finding or verification gap | Owner | Priority |
|---|---|---|---|
| B1 | Real push configuration may silently fall back to a logging/no-op sender; environment unknown. | Backend/DevOps | P0 |
| B2 | Device lookup/push failures are concealed; target ownership and broad token deletion risk. | Backend + Flutter registration | P0 |
| B3 | Native push suppressed by foreground visibility without a durable per-message ACK fallback. | Backend + Flutter lifecycle | P0 |
| B4 | Receipt polling/callback needs exact target validation, exact provider IDs and reliable failure handling. | Backend + JPush console | P0 |
| B5 | Persisted delivery/read transitions and sender recovery need to be authoritative. | Backend + Flutter | P0 |
| B6 | Group status aggregation/history not authoritative for sender. | Backend + Flutter | P0 for groups |
| B7 | Process-local socket hub is not sufficient across replicas if deployed that way. | Backend/DevOps | P1, conditional |
| B8 | Verify push channel settings, APNs environment and actual delivery diagnostics. | Backend + Flutter/DevOps | P0 |

P0 = necessary for correctly repairing the described problem. P1 = conditional/reliability improvement. Do not make unrelated feature refactors.

## 2. Shared product rules (must agree with Flutter)

- **One grey tick (sent):** backend accepted and committed the chat message.
- **Two grey ticks (delivered):** the authenticated recipient app has committed the message to local storage and ACKed the server. Alternatively, if IUQT explicitly defines delivery at device level, a verified provider receipt for the exact recipient/device/message may also set delivered. Choose and document this existing/product-intended meaning on both sides.
- **Two blue ticks (read):** the recipient genuinely viewed the relevant message in active chat and sent authenticated read confirmation.

A JPush request accepted by its REST API is not proof of device delivery. JPush message ID is not the chat message ID. Presence, online internet, queued socket packet and non-expired device token are not delivery evidence either. Provider device receipt is not proof that the whole chat message has been committed to Flutter's database or seen. If the business requires actual app/database receipt instead of provider device receipt, a one-grey tick is legitimate until the receiver reopens/syncs. Never fabricate delivered status to make the UI look correct.

Store monotonic status and timestamps. Sent -> delivered -> read; never regress or change a read time on retry. A read implies delivery, establishing both timestamps consistently when necessary.

## 3. Issue B1 — verify the real JPush sender rather than silent fallback (P0)

**Source:**
- `cmd/api/main.go` 228–247 — creates notification sender, starts provider receipt integration/poller depending on setup.
- `internal/modules/live/notify/fcm.go` 98–112 — sender factory can return logging/no-op behavior if required credentials are missing.
- `internal/config/config.go` around 198–201 — configuration including APNs environment default.
- `internal/modules/live/notify/jpush.go` — provider sender.

**Before:** Application startup and foreground chatting can appear successful even if actual deployed push sender is not connected to JPush. A chat socket delivers data to Flutter, and Flutter can show an alert, misleading the team into believing native push works.

**Change:**
1. At startup, validate enabled push provider, correct JPush app identity and required server credentials, and receipt configuration. Where production requires push, fail readiness or explicitly mark the push subsystem unhealthy when required settings are missing/invalid; never silently replace it with log-only success. Retain intentional no-op only for explicit local/test configurations.
2. Emit a safe startup log: provider name, enabled state, environment/APNs mode, callback/poll availability and configuration present/missing. Redact credentials.
3. Verify the deployed version of the backend and Flutter installed release. Compare JPush application identity across both without exposing secret.
4. Confirm provider authentication and test one visible notification through backend using a known current test RID. Retain provider HTTP code, provider error code and provider message ID. Separately test direct console delivery, so chat suppression and REST integration can be distinguished.
5. Explicitly verify JPush account features for receipt reporting/callbacks; an authenticated push send capability does not prove receipt-query permissions.

**Expected:** Backend log and health status accurately show whether a real native notification was submitted. Failure is visible to developers, not hidden as success.

## 4. Issue B2 — device targeting, registration ownership and errors (P0)

**Source:**
- `internal/modules/live/notify/jpush.go` 74–119, 200–214 — obtains registration IDs, batches requests, error handling and token cleanup.
- `internal/modules/devices/repository/repository.go` 28–70 — device registration/storage.
- Review the existing authenticated device registration/deletion route and migration indexes too.

**Before (confirmed from code):**
- Device lookup errors and empty target lists can be returned as nil/nil. Batch send failures may only be logged while the overall call returns nil error. Some code paths cannot distinguish no target, provider failure and accepted push.
- With multiple 1,000-ID batches, returning only the last provider message ID alongside IDs from other batches is an incorrect receipt association. This is an edge case but a real contract defect.
- Error 1011 and broad message matching can cause deletion of all target tokens. JPush says 1011 indicates no eligible target, not proof every stored RID is individually invalid.
- Device mapping uniqueness is scoped to user ID + device ID. A token index alone does not ensure one RID is owned by only the intended logged-in account. A phone changing accounts can leave an old association.

**Change:**
1. Return typed send outcomes: no registered recipient, registration lookup error, provider accepted (with each exact provider message ID and targeted registration IDs), partial failure, permanent failure or transient failure. Ensure the caller observes each outcome. Do not fail an already accepted chat send simply because notification sending fails.
2. Persist push attempts in an outbox/attempt store or equivalent durable mechanism linked to the chat message, recipient and target RID. Separate send retry state from chat delivery state. Retry transient errors such as temporary provider outages/429 with bounded exponential backoff and jitter; respect provider limits/expiry. Do not retry malformed requests forever.
3. For each batch record exact provider msg_id plus only the RIDs in that accepted batch. Do not associate all target IDs with the final response's msg_id.
4. Replace broad automatic deletion with a documented, precise invalid-token decision. Investigate 1011 against app identity, RID existence, console/channel data and registration refresh. Delete/revoke only a verified invalid mapping, with version/ownership check so a late error cannot delete a newly refreshed registration.
5. Make authenticated registration idempotent. Define ownership of the installation/RID, atomically revoke/reassign stale mappings as appropriate on account replacement and logout, and enforce the agreed uniqueness constraint after cleaning duplicates. Respect the existing single-session/device policy; do not introduce unintended multi-device login. Authorize device changes and never allow one user's old registration to receive another user's private notifications.
6. Confirm registration row after Flutter login/restart: recipient user ID, device ID, current RID, platform, updated timestamp and enabled status. Mask tokens in all diagnostics.

**Expected:** A push goes to the intended active registration, and an invalid/failed push cannot silently look like success or delete unrelated valid registrations.

## 5. Issue B3 — presence suppresses native push without confirmed delivery (P0)

**Source:**
- `internal/websocket/hub.go` 262–283 — recent foreground/chat-view suppression.
- `internal/websocket/client.go` 42–50, 116–154, 485–547 — socket heartbeats, message flow and tray/offline push.
- `internal/modules/chat/handler/handler.go` 36–108, 1115–1185 — corresponding HTTP-send push logic.
- Flutter's existing lifecycle code does not always send explicit chat clear or refresh active visibility.

**Before:** A recipient with fresh reported foreground presence in the same chat is considered safe to suppress native notification. The relevant fresh-presence window is about 30 seconds; socket detection may take longer (heartbeat roughly 54 seconds/60-second pong deadline). Imagine B was reading A's chat, then the operating system suspended or killed the app. The final hidden/disconnected event might never reach the server. A sends a message; server still believes B is viewing it, suppresses tray push and enqueues a socket message which B never receives. There is no per-message fallback after missing ACK. This explains a plausible source-level cause for both symptoms, particularly shortly after backgrounding; it must be confirmed in logs for the actual reported incident.

**Change:**
1. Keep existing socket delivery for realtime chats. Never treat enqueueing a socket event as delivery.
2. Treat presence only as a temporary hint, not proof that the current message arrived. Store explicit foreground/background and current active chat; require freshness and valid connection/session. Support explicit chat-clear semantics agreed with Flutter; don't retain old chat ID when it reports no active chat.
3. For background, offline, stale visibility or different chat, submit appropriate native notification promptly according to the existing notification policy.
4. If the person appears to be actively viewing the exact chat and you initially suppress the notification, record a durable delayed fallback attempt keyed by message + recipient (and by target device if supporting multiple devices). A short 3–5 second ACK grace period is a suggested starting point, not a protocol requirement. If queueing fails, fallback can be immediate.
5. Cancel the fallback only when relevant authenticated delivery/read evidence and policy indicate a notification is unnecessary (e.g., message received while the intended chat is actually visible, or already read). Do not cancel solely because a socket is connected. A background delivery ACK is not necessarily a reason to suppress an unread message's alert. If the chat becomes hidden before confirmation, reevaluate promptly.
6. Make the fallback task idempotent across WS send and HTTP send, retries, restarts and duplicate client messages. Both send entrypoints must invoke the same delivery/push decision behavior. Persist the decision/attempt before relying on asynchronous work.
7. Use an expiry policy for delayed alerts and avoid duplicates with already accepted attempts. Avoid sending old inbox alerts after confirmed read. For call notifications, use call-specific validity/expiry and do not disturb existing call setup; don't reuse a long chat TTL for obsolete call invitations without verifying expected behavior.
8. Add structured logs: message ID, recipient reference, presence state/age, chat visibility, decision to send/suppress, socket queue result, fallback plan, cancel reason, actual JPush send result.

**Expected:** When B minimizes or closes the app unexpectedly, A's message will not be silently lost merely because the server still has stale presence. Native delivery works when OS/vendor settings permit it. When B really is reading, a timely confirmed receipt avoids an unnecessary tray alert.

## 6. Issue B4 — repair the JPush delivery confirmation pipeline (P0)

**Source:**
- `internal/modules/live/notify/jpush.go` 121–165 — native notification + custom message payload, registration_id targeting, priority, chat TTL, APNs production mode and optional callback; 266–309 — VIP status report request/parser.
- `internal/modules/live/notify/callback_handler.go` 25–75 — callback authentication and parsing.
- `internal/modules/live/notify/delivery_confirm.go` 75–96, 140–182 — callback matching and polling.
- `internal/modules/live/notify/pending_delivery.go` 42–100 — pending receipt storage and selection.
- `cmd/api/main.go` 228–247 — wiring.

### 6.1 Provider request and channel configuration (also B8)

**Before:** The backend already sends a visible notification payload and a custom message; don't replace it merely because background push fails. It uses registration_id addressing, default 24-hour TTL, priority 2 and configurable APNs production mode. Third-party channel policy is not explicitly established in this code: do not assume default is invalid; verify actual vendor routing and console settings. Receipt callback is conditional on configuration.

**Change:**
- Retain native visible notification payload for authorized user alerts. Check real submitted JSON against current JPush REST specification: audience, platform, options, notification extras and callback settings. Confirm vendor-compatible payload and channel policy, including `options.third_party_channel` where required for the supported route. Do not guess undocumented values.
- Configure manufacturer channels in JPush console and correct Android client setup with Flutter developer. Verify JPush app matches release package/signing credentials and registration.
- For iOS set APNs production mode to match the signed target build (development/sandbox versus TestFlight/App Store), and configure Apple credentials. Do not assume default false is correct for distribution.
- Keep message/chat identifiers in the existing extras contract. Follow privacy expectations (no sensitive chat previews beyond intended settings); no server secrets in payload.
- Choose TTL appropriate to notification type and retry expiry. Avoid adding a second independent native notification pipeline on top of JPush.

### 6.2 Provider message ID and status parser

**Before:** Response parsing through generic JSON values can convert large numeric msg_id values to float64, losing precision. Pending records may then contain a wrong ID that will never match the receipt. The report request encodes ID as a string whereas provider examples show numeric form; verify the API contract rather than assuming rejection. Missing status may become Go int zero, which can be mistaken for delivered. Returned report items need exact-target checking. The report date is not explicit, risking missed lookups across day boundaries.

**Change:**
- Parse provider ID losslessly using typed string/RawMessage or Decoder.UseNumber, preserving exact decimal digits end-to-end, including retry, callback and DB storage. Use the exact serialization supported by provider request schema.
- Use explicit nullable/pointer status or validated raw fields; absence, null, malformed status and unknown code are not success. Validate status item belongs to the exact requested RID AND exact provider msg_id. Record provider push date and supply documented date if querying older sends; respect provider timezone/date specification.
- Verify the current status API and granted account tier. JPush device-status reports document status 0 as delivered, 1 not delivered, 2 wrong app, 3 not a target, 4 error. Only explicit successful receipt for a known target can advance delivery; do not infer success from report HTTP response or an omitted field. Check vendor-channel report coverage with the account's actual capabilities.
- Add tests for large numeric IDs (above JavaScript's safe integer range), string/numeric encodings, omitted status, wrong RID, mixed results, duplicate response and next-day lookup.

### 6.3 Authenticated callback must correlate exact recipient/message

**Before:** Callback handler checks Basic Auth using configured expected credentials and extracts a limited set of identifiers. Delivery confirmation can fall back to the chat message ID without a matched pending provider attempt when exact association is not found. A missing or wrong recipient can be dangerous for group messages. Provider callback configuration/authorization and actual payload format are not verified by the source.

**Change:**
- Confirm configured live callback publicly reachable over HTTPS, correctly registered in provider's VIP/advanced receipt service if available, and authenticated using the supported actual JPush callback protocol. Do not simply disable current verification to make a callback pass.
- Validate event type, delivered status, exact JPush msg_id, exact targeted RID and recorded recipient/message association. Look up the accepted provider attempt. Never mark delivered using only a supplied chat ID or a user ID in untrusted extras.
- If callback does not contain sufficient verifiable per-device evidence, use it to trigger an authenticated report lookup rather than mark delivered immediately.
- Reject/ignore mismatched, unauthenticated, ambiguous and unknown results; record useful redacted metrics. Make callback replay-safe and idempotent. For groups, update only the confirmed intended member, then derive aggregate status.
- Persist callback/confirmation events before acknowledging HTTP when appropriate for reliable retries.

### 6.4 Polling, expiry and retry

**Before:** Current poller runs frequently (roughly every 5 seconds, up to 40 pending rows serially under a roughly 12-second context), ignores important errors, and pending storage can retain rows for 48 hours without selecting by a true next-due deadline. Reports are not intended for indiscriminate high-frequency polling. Expired/failed records and provider limits need explicit treatment.

**Change:**
- Prefer supported authenticated delivery callbacks as the primary event path when plan/features permit. Use reports as bounded recovery/diagnostic fallback, following quotas and account capability, not a tight indefinite per-message loop.
- Persist pending attempt with `created_at`, `next_check_at`, expiry, attempt count, target mapping and last error. Select only due, unexpired rows; use bounded concurrency and retry with jitter/backoff. Handle 401/403, 429, network errors, unsupported account features and unknown response clearly; alert on persistent configuration errors rather than repeatedly flooding logs/provider.
- Transition terminal pending attempts to confirmed, failed, expired or unavailable; do not mark chat delivered from any of the latter. If storage/reporting features aren't available, explicitly use app-side ACK as the supported delivery evidence and communicate this limitation to the product owner.
- Keep provider msg_id and local chat message ID distinct. Set the message delivered via the same authenticated internal service/repository transition used by genuine app receipt (with internally verified recipient identity), and publish receipt only after DB commit.
- Monitor accepted push vs verified device delivery vs app ACK, by platform/channel. Remove pending receipt only after correct terminal handling and retention policy.

**Expected:** A device-level confirmed push can legitimately produce two grey ticks even with Flutter not executing, if that is the agreed receipt definition and provider account/route supports the evidence. Without available confirmation, the indicator correctly remains sent until the app receives/syncs.

Official references:
- [JPush REST Push API](https://docs.jiguang.cn/en/jpush/server/push/rest_api_v3_push)
- [JPush REST Report API](https://docs.jiguang.cn/en/jpush/server/push/rest_api_v3_report)
- [Manufacturer Android integration](https://docs.jiguang.cn/en/jpush/client/Android/android_3rd_guide)
- [JPush console integration settings](https://docs.jiguang.cn/en/jpush/console/push_setting/integration_set)
- [JPush technical FAQs](https://docs.jiguang.cn/jpush/faq/tech_faq)
- [iOS push FAQ](https://docs.jiguang.cn/en/jpush/client/iOS/ios_faq)

## 7. Issue B5 — authoritative private receipts, reconnect and read behavior (P0)

**Source:**
- `internal/modules/chat/service/service.go` 959–1078 — current authenticated delivery ACK handling.
- `internal/modules/chat/repository/repository.go` 1561–1583 — conditional delivered update; 1588–1625 — private read update.
- `internal/modules/chat/handler/delivery_marker.go` 65–88 — status/event routing.
- Current socket and REST history routes.

**Existing contracts to retain:**
- Recipient REST: `POST /api/v1/chat/conversations/{conversation_id}/delivered`, JSON `message_ids` array.
- Recipient socket: `message.ack_delivered` using existing payload.
- Sender event: `message.delivered` (single message reference) and `message.read` (message ID list), plus existing send/new/ready events.
- Existing history pagination and message IDs. Do not add breaking payload changes without Flutter agreement.

**Before:** Backend already conditionally commits delivered for authorized ACK and avoids incorrectly using socket enqueue as evidence. These are good and should be preserved. Read may transition a sent record to read without ensuring delivered_at in the private path. Live receipt event may be missed while sender is offline; history fetch direction=after for new messages cannot be relied on to reconcile an older already-stored outgoing message's receipt change.

**Change:**
1. Keep one internal receipt write path for verified provider receipt or authenticated client ACK; validate conversation membership and recipient ownership, exact message ID and proper direction. Do not allow sender to ACK on behalf of receiver. For read, additionally require the authenticated client's valid read event; server cannot independently observe the screen, so Flutter must enforce actual visibility.
2. Make sent/delivered/read transitions monotonic and idempotent at database level. Set delivered_at only once; if a legitimate read is first evidence, ensure delivered_at is populated consistently as well as read_at. Never downgrade read on a late provider report. Use transactional updates and avoid duplicate status broadcasts when no state changed.
3. Persist authoritative state and sufficient durable receipt event/outbox information before emitting realtime events to sender. Don't depend on whether sender socket is currently connected to establish receipt success.
4. Provide one agreed additive reconciliation mechanism: e.g., authenticated batched status lookup of existing outgoing message IDs, or cursor-based replay of receipt changes; do not claim this endpoint/replay already exists. Ensure old sent/delivered records update on sender app startup/reconnect even if no newly sent messages exist. Include relevant durable status/timestamps in normal history responses.
5. Return meaningful success to client after the ACK has been accepted/committed (idempotent duplicate is success); respect existing HTTP response contract or coordinate an additive explicit result. Invalid/unauthorized inputs must not silently succeed as if acknowledged.
6. Test concurrent socket/HTTP/provider confirmations; only the valid transition wins, with correct event and timestamps. Confirm one read from authorized recipient can never become blue ticks for unrelated conversation/message.

**Expected:** Sender sees the right status now or after reconnect, including if the sender's own phone was offline during recipient's receipt.

## 8. Issue B6 — group receipts are not a single private receipt (P0 for group chat)

**Source:** `internal/modules/chat/service/service.go` 2175–2203 — outgoing group history forced to sent; `internal/modules/chat/repository/repository.go` 1901–1928 — individual member receipt; existing live per-user receipt event includes member/user ID.

**Before:** Backend stores per-member receipts, but sender's outgoing group history can be returned as sent. A live event for one member cannot represent every member receiving/reading. Flutter similarly needs to use member information rather than treat the next event as global status.

**Change:**
- Agree on group semantics: recommended two grey if all eligible recipients at send time have delivered, two blue if they all read; partial delivery/read visible in message info if supported. Alternatively adopt another explicitly labeled product rule, but apply it consistently.
- Determine eligible recipients at send time (excluding sender) or use equivalent durable membership semantics. Preserve historical meaning when users join/leave. Handle members leaving/removed according to product policy, not a moving live membership count that randomly regresses status.
- Update only the exact verified recipient's group receipt. Compute the authoritative aggregate from persisted member statuses; return it in both existing history and receipt responses, with additive counts/member detail if agreed with Flutter.
- Live events should carry existing member ID and coordinated aggregate status if added. Avoid forcing history to sent or trusting one receipt to mark the whole group delivered. Reconcile group receipts on reconnect as in B5.

**Expected:** A group with some members offline has consistent history, per-member status, and overall tick state after restart.

## 9. Issue B7 — distributed socket delivery (conditional P1)

**Source:** `internal/websocket/hub.go`, `internal/modules/chat/handler/delivery_marker.go` 65–88 and socket wiring.

**Before:** Socket hub is process-local. If production has multiple replicas, recipient/sender connections and message/receipt workers may be on different instances. Shared presence alone does not distribute frames. If deployment is single-instance, this is not proven to be the cause.

**Change:** First confirm deployment topology/load balancer and actual instance IDs in logs. For multiple replicas, implement or verify reliable cross-instance message and receipt fan-out (existing broker/shared infrastructure preferred), durable outbox/replay and idempotency. Ensure push scheduling doesn't duplicate across replicas; use claim/lease or equivalent safe worker coordination. For single-instance keep the existing socket hub, but retain durable receipt state and reconnect reconciliation in any case.

## 10. Complete target flow

1. A sends a message via existing WS or HTTP. Server validates and commits, acknowledges A; one grey tick.
2. Server sends realtime event to B if possible. If B isn't genuinely viewing, submit native JPush alert; if fresh same-chat presence initially suppresses, schedule a durable fallback.
3. Flutter B commits message and sends authenticated delivery ACK whenever able. Alternatively, verified JPush report or callback provides targeted device delivery under agreed product semantics.
4. Server updates only authorized recipient status, commits, emits delivery to sender, and persists recovery data. A shows two grey ticks.
5. If B opens actual chat and sees message, authentic read ACK commits read; sender shows two blue ticks.
6. If either app was offline, missed content and receipt status are reconciled on startup/reconnect. No invalid receipt, no duplicate alert, no downgrade.

## 11. Required production evidence and test checklist

Ask backend developer/DevOps to attach **redacted actual results**, not an AI-generated claim of implementation. Use a new message sent between test accounts A and B and one trace row per scenario.

- [ ] Deployed backend commit and running push provider configuration; enabled/healthy state, environment, masked app identity.
- [ ] Current registered RID for receiving test account (masked), platform/device mapping valid, last refresh, ownership checked.
- [ ] Direct JPush console visible notification test while receiver is active, minimized and normally dismissed; vendor route and permission state.
- [ ] Backend's redacted submitted JSON, JPush HTTP status/error, exact provider msg_id, target association and whether push was actually accepted.
- [ ] Presence age/state/current chat, socket queue result, reason for push/suppression, fallback creation/fire/cancel.
- [ ] Actual JPush receipt capability enabled/available, authenticated callback sample (redacted) or status report for exact provider ID and RID; verify date and status. Record plan limitations instead of inventing confirmation.
- [ ] Database message status and delivered_at/read_at before and after evidence; record recipient member receipt in group.
- [ ] Event published to sender and matching Flutter receipt handling; verify sender reconnect updates existing message.
- [ ] Failed push, no target, 1011, expired token, report 401/403/429, missing status, wrong RID, large provider ID, duplicate callback and temporary lookup errors produce correct failure/retry without false delivered.
- [ ] Account switch on same phone does not expose old-account notifications.

| End-to-end device scenario | Required result |
|---|---|
| Receiver active in same chat | Durable ACK/read when appropriate; no unnecessary native alert. |
| Receiver active elsewhere | Alert + delivered after real ACK; not read. |
| Receiver minimizes immediately after viewing chat | Not lost to stale foreground; fallback when needed. |
| Receiver normally dismisses app; data on | On supported vendor/OS settings, native alert. Two grey only on verified delivery evidence. |
| Receiver explicitly force-stops / notification permission denied | OS restrictions can prevent delivery; cannot fabricate success. |
| Receiver fully offline | No false double tick; delivery eventually only after evidence. |
| Sender offline while message delivered/read | Reconciliation after sender reconnect updates correct existing message. |
| Many missed messages, >20, >50, >400 | Catch-up and ACK batches eventually converge; no abandoned older sent records. |
| Group partly delivered, then all delivered/read | Correct per-member and agreed aggregate status in live events and history. |
| WS send and HTTP send, retries and service restart | One logical message/push decision, no silent loss; state converges. |
| Genuine read arrives before provider delivery report | Both delivery/read timestamps valid; late report does not downgrade. |
| One or more backend instances if applicable | Receipt/fan-out arrives or is restored by reconciliation. |

### Troubleshooting decision table

| Observed evidence | Investigate first |
|---|---|
| No registered RID for B | Flutter registration or backend device mapping. |
| Direct console push fails while B background/normal task dismissal | Flutter native SDK/vendor/OS setup and JPush console. |
| Console push succeeds, no IUQT push attempt | Backend routing, presence suppression/fallback or invalid target lookup. |
| IUQT attempts but provider rejects | Backend payload/credentials/target/config; inspect error. |
| Provider accepts but status does not establish delivery | Device/channel/permissions/provider features; acceptance alone not enough. |
| Verified delivery but DB still sent | Backend confirmation correlation, parser, callback/poll or DB update. |
| DB delivered but A still one tick | Backend event/reconciliation and Flutter monotonic state/UI update. |
| Blue tick while B not viewing | Client read gating and server receipt validation. |

## 12. Cursor implementation instruction

Implement B1–B6 and B8 in coordinated dependency order; B7 only if deployment warrants. Keep existing Go architecture, route names, event contracts, database conventions, auth rules, JPush provider, call functionality, and unaffected modules. Propose only additive schema/API changes needed for durable push/receipts, target ownership and reconciliation; coordinate migration and backward compatibility with Flutter developer first. Do not equate provider acceptance or presence with delivery, disable callback auth, delete all tokens after ambiguous provider errors, or fake successful receipts. Add Go unit/integration tests using a mock provider and the real receipt/data layer where available, then run end-to-end tests with signed apps/console access. Deliver changed-file list, migration/configuration instructions, redacted request/receipt traces, actual test outcomes and outstanding provider limitations.
