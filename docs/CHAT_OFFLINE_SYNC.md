# IUQT Chat Offline Sync and Reconnection

Local WebSocket delivery is process-scoped. Messages are always persisted in MongoDB first, so offline users catch up through the existing HTTP history API. Redis/NATS are not required for this flow.

## Recommended client synchronization sequence

1. **Open WebSocket**  
   Connect to `GET /api/v1/chat/ws` with a valid access token.  
   Wait for `connection.ready` (includes `connection_id` and sync hints).

2. **Buffer live events**  
   While catching up, keep applying / buffering `message.new` (and related) events.  
   Do not mark messages read automatically during sync.

3. **List conversations**  
   `GET /api/v1/chat/conversations`  
   Sync each conversation the client cares about (at least those with unread activity).

4. **Fetch missed messages per conversation**  
   For each conversation, call:  
   `GET /api/v1/chat/conversations/{conversation_id}/messages?cursor={last_cursor}&limit=20`  

   - `last_cursor` is the opaque `cursor` from the last message the client successfully processed (history item or live `message.new`).  
   - Omit `cursor` only for a cold start (first page is oldest-first).  
   - Follow `next_cursor` while `has_more` is true.

5. **Merge and dedupe**  
   Union history pages with buffered live events.  
   Deduplicate by `message_id` (or `id` on `message.new`).  
   Prefer keeping one copy; ordering within a conversation follows `created_at` then message id.

6. **Advance watermarks**  
   Persist the latest processed `cursor` per conversation.  
   Live `message.new` payloads include `cursor` so the watermark can move forward without another history call.

7. **Delivery / read status**  
   - Reconnect and history sync do **not** mark messages delivered or read.  
   - `delivered` is set only after a successful live `message.new` enqueue to at least one active receiver connection.  
   - Read receipts remain explicit (`message.read` / HTTP `/read`).

## Race between history and live WebSocket

Messages may appear in both:

- the history response (already saved while the client was offline or mid-sync), and  
- a live `message.new` that arrives during the HTTP catch-up window.

This is expected. Clients must dedupe by `message_id`. The server keeps a small per-connection dedupe window for repeated `message.new` on the same socket; that does not replace client-side merge across history + live.

## Multi-device reconnect safety

- Each WebSocket session is a distinct hub entry keyed by connection instance.  
- Disconnect / write failure removes only that connection.  
- Other devices for the same user stay registered and continue receiving live events.

## Future Redis / NATS compatibility

- Catch-up remains HTTP history against the regional MongoDB.  
- Live fan-out can later move to Redis presence + NATS without changing the cursor sync contract.  
- `connection.ready.sync` hints stay valid across that migration.
