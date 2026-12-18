# Staging deploy — Android FCM delivery test

Flutter contract: see `docs/FCM_FLUTTER_REQUIREMENTS.md`.

## Required env (staging)

```bash
APP_ENV=staging
# FCM_REQUIRED and REDIS_REQUIRED default to true for staging; leave unset or set true
REDIS_ADDR=127.0.0.1:6379
FCM_PROJECT_ID=iuqt-chat
# Prefer an absolute path on the server so cwd does not matter:
FCM_CREDENTIALS_FILE=/absolute/path/to/iuqt-chat-firebase-adminsdk-fbsvc-410406e761.json
PUSH_CHAT_DEBOUNCE=2s
PUSH_NOTIFY_WORKER_INTERVAL=500ms
PUSH_NOTIFY_MAX_ATTEMPTS=8
OPS_HEALTH_TOKEN=<staging-secret>
```

`FCM_PROJECT_ID` must match `project_id` inside the service-account JSON (`iuqt-chat`).

Startup must log:

```text
push: FCM ready provider=fcm project=iuqt-chat credentials=… (APP_ENV=staging fcm_required=true)
push queue: debounce=2s poll=500ms max_attempts=8 worker=…
realtime fanout: redis pub/sub enabled for cross-replica WS delivery
ops: push-notify-health enabled (X-Ops-Token)
```

With Redis up, all user-targeted WebSocket events (`message.new`, receipts, friends, groups, calls, `notification.clear`) fan out across API replicas. Staging with multiple API processes **requires** Redis.


If credentials are missing/invalid, the process **exits** with a clear error (config load or `push provider:`) — no LoggingPush.

## Preflight checklist

1. Copy the service-account JSON onto the staging host (restrict permissions, e.g. `chmod 600`).
2. Set `FCM_*` as above; do not rely on a relative `./` path unless the process cwd is guaranteed.
3. Deploy/restart API; confirm boot log shows `FCM ready`.
4. On the Android test device, register an FCM token:

```http
POST /api/v1/devices
Authorization: Bearer <access_token>
{ "device_id": "<stable-id>", "token": "<FCM_TOKEN>", "platform": "android" }
```

`platform` must be exactly `android` (empty platform is not assumed Android).

5. Trigger events (message while recipient offline/minimized, friend request, incoming call, etc.) and verify FCM delivery on the device.

## Device registration note

`POST /api/v1/devices` already rejects platforms other than `android` / `ios`. Rows with empty platform should be re-registered with `platform: "android"` before the data-only `new_message` path is used.
