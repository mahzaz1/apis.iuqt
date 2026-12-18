# IUQT API — Server Deploy Guide

Canonical deploy instructions for this project. When the user **explicitly** says **deploy**, follow this file end-to-end (or the delta needed for a redeploy).

**Do not deploy** after ordinary code changes. Only deploy when asked. If unclear, ask first: “Should I deploy this to the server?”

---

## 1. Server facts

| Item | Value |
|------|--------|
| Host / IP | `43.163.95.135` |
| SSH user | `ubuntu` |
| SSH key | `docs/iuqq_server1_bytencent.pem` (repo-relative; gitignored) |
| OS | Ubuntu 24.04 LTS (x86_64) |
| Domain | `iuqt.novainpk.com` |
| App listen | `127.0.0.1:8080` (Nginx proxies public HTTP/HTTPS) |
| App dir on server | `/opt/iuqt/api` |
| Binary name | `api` |
| systemd unit | `iuqt-api.service` |

SSH (from repo root; fix permissions first if needed):

```bash
chmod 400 docs/iuqq_server1_bytencent.pem
ssh -i docs/iuqq_server1_bytencent.pem ubuntu@43.163.95.135
```

Absolute key path if needed: `/Users/mac/Documents/Projects/apis.iuqt/docs/iuqq_server1_bytencent.pem`

**Do not** commit the PEM, production `.env`, or secrets into git (`*.pem` is already gitignored).

---

## 2. What “deploy” means

### 2.0 Analyze first — minimal installs only

Before installing **anything** on the server:

1. Check what is already installed (`command -v`, `systemctl`, ports, `/opt/iuqt`).
2. Check what the **current** API binary actually needs at runtime (MongoDB Atlas, Redis, FCM credentials, HTTP listen — not local Mongo/NATS/Docker/Go).
3. Install **only** the gap: missing required packages / dirs / unit / Nginx / cert.
4. Skip heavy or unused stacks. Do not “prepare the whole world.”

| Install | Required now? | Why |
|---------|---------------|-----|
| `nginx` | Yes (for domain) | Reverse proxy to `127.0.0.1:8080` |
| `certbot` + `python3-certbot-nginx` | Yes (for HTTPS) | TLS for `iuqt.novainpk.com` |
| `curl` | Usually already present | Health checks |
| `ufw` | Optional but light | Firewall once Nginx is up |
| Linux `api` binary + `.env` + systemd | Yes | Run the API |
| Go toolchain | **No** | Build on Mac, upload binary |
| Docker / containerd | **No** | Not used for this deploy |
| Local MongoDB | **No** | Atlas remote |
| Redis (`redis-server`) | **Yes** (staging/production) | Presence, conversation viewing, cross-replica WebSocket fan-out. With `APP_ENV=staging\|production` the process **exits** if Redis is unreachable |
| NATS | **No** | Not used by current `cmd/api` |
| Node / npm / fail2ban / build-essential | **No** | Unnecessary / heavier than needed |

If something is not in the “Yes” rows above, **do not install it** unless the user explicitly asks or the running app starts requiring it.

Always:

1. **Analyze** server + app requirements (see table above).
2. **Delete the old local binary**, then build a **fresh** Linux binary from this repo.
3. On the server: **stop the service, delete the old binary**, upload the new one, start again.
4. Install **only missing required** packages/services (never bulk extras).
5. Sync **local `.env` as-is** to `/opt/iuqt/api/.env` (same values as the Mac — do not rewrite env for “production”).
6. Install/update Nginx + TLS for `iuqt.novainpk.com` when DNS points to this IP.
7. Restart the API via systemd and verify health.
8. After a successful deploy, **delete the local `./api` binary** (`rm -f ./api`). Do not leave the build on the Mac.

Never leave or run a stale `api` binary. Each deploy replaces it completely (local + `/opt/iuqt/api/api`).

The local `./api` build is **never committed to git** (`/api` is in `.gitignore`). Build locally → scp to server → delete local build.

Preferred artifact: **compiled binary** (not full source). Go on the server is optional (only if build-on-server is requested).

---

## 3. Local build (always before upload)

From the repo root on the Mac — remove any previous build, then create a new one:

```bash
rm -f ./api
GOOS=linux GOARCH=amd64 go build -o api ./cmd/api
```

Confirm `./api` exists and was just built (fresh file timestamp).

---

## 4. First-time server bootstrap

Run over SSH as `ubuntu` (use `sudo` where needed). Idempotent: skip steps already done.

### 4.1 System packages (minimal)

Only install what is missing. Example required set for domain + HTTPS:

```bash
sudo apt-get update
sudo apt-get install -y nginx certbot python3-certbot-nginx
# curl/ufw: install only if missing — prefer not reinstalling
```

Install **Redis** if missing (`sudo apt-get install -y redis-server` + enable/start) — required for presence.

Do **not** install Go, Docker, NATS, MongoDB, Node, or fail2ban as part of a normal deploy.

### 4.2 App directory

```bash
sudo mkdir -p /opt/iuqt/api
sudo chown ubuntu:ubuntu /opt/iuqt/api
```

### 4.3 `.env` — same as local (do not rewrite)

Deploy the project **as it is**. Use the **local machine `.env` unchanged**.

```bash
scp -i docs/iuqq_server1_bytencent.pem .env ubuntu@43.163.95.135:/opt/iuqt/api/.env
ssh -i docs/iuqq_server1_bytencent.pem ubuntu@43.163.95.135 'chmod 600 /opt/iuqt/api/.env'
```

**Do not** change on deploy:

- `APP_ENV`, JWT secrets, OTP, Mongo, SMTP, TTLs, or any other app config
- Do not generate “production” secrets or rewrite values to be different from local

Infrastructure only (Nginx, systemd, binary path) is server-specific — app config stays identical to local.

### 4.4 systemd unit

File: `/etc/systemd/system/iuqt-api.service`

```ini
[Unit]
Description=IUQT API
After=network.target

[Service]
Type=simple
User=ubuntu
WorkingDirectory=/opt/iuqt/api
EnvironmentFile=/opt/iuqt/api/.env
ExecStart=/opt/iuqt/api/api
Restart=on-failure
RestartSec=5

[Install]
WantedBy=multi-user.target
```

```bash
sudo systemctl daemon-reload
sudo systemctl enable iuqt-api
```

### 4.5 Nginx reverse proxy

File: `/etc/nginx/sites-available/iuqt.novainpk.com`

```nginx
server {
    listen 80;
    server_name iuqt.novainpk.com;

    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        # WebSocket (chat)
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_read_timeout 3600s;
    }
}
```

```bash
sudo ln -sf /etc/nginx/sites-available/iuqt.novainpk.com /etc/nginx/sites-enabled/
sudo nginx -t && sudo systemctl reload nginx
```

### 4.6 DNS prerequisite

`iuqt.novainpk.com` must have an **A record → `43.163.95.135`**.

Check before Certbot:

```bash
dig +short A iuqt.novainpk.com @8.8.8.8
```

If empty or wrong IP: stop TLS setup; tell the user to ask the manager to fix DNS.

### 4.7 TLS (after DNS works)

```bash
sudo certbot --nginx -d iuqt.novainpk.com --non-interactive --agree-tos -m REPLACE_WITH_REAL_EMAIL --redirect
```

Use a real ops email. If Certbot cannot run non-interactively, run interactively once.

### 4.8 Firewall (optional but recommended)

```bash
sudo ufw allow OpenSSH
sudo ufw allow 'Nginx Full'
sudo ufw --force enable
```

---

## 5. Redeploy (routine)

Every time the user says deploy / redeploy:

```bash
# 1) Local — delete old build, create new
cd /Users/mac/Documents/Projects/apis.iuqt
rm -f ./api
GOOS=linux GOARCH=amd64 go build -o api ./cmd/api

# 2) Upload new binary + local .env as-is (no edits)
scp -i docs/iuqq_server1_bytencent.pem \
  ./api ubuntu@43.163.95.135:/opt/iuqt/api/api.new
scp -i docs/iuqq_server1_bytencent.pem \
  .env ubuntu@43.163.95.135:/opt/iuqt/api/.env

# 3) Remote — stop, delete old binary, install new, start
ssh -i docs/iuqq_server1_bytencent.pem ubuntu@43.163.95.135 '
  set -e
  cd /opt/iuqt/api
  chmod 600 .env
  sudo systemctl stop iuqt-api || true
  rm -f api
  mv api.new api
  chmod +x api
  sudo systemctl start iuqt-api
  sudo systemctl --no-pager --full status iuqt-api
'

# 4) After successful deploy — remove local build
rm -f ./api
```

If `/opt/iuqt/api`, systemd, or Nginx are missing, run **§4** first, then redeploy.

---

## 6. Verify

```bash
# On server
curl -sS http://127.0.0.1:8080/api/v1/auth/me
# Expect 401 unauthorized (proves API is up), not connection refused

# From laptop (after DNS + Nginx)
curl -sI https://iuqt.novainpk.com/
dig +short A iuqt.novainpk.com @8.8.8.8
```

Also check:

```bash
sudo journalctl -u iuqt-api -n 50 --no-pager
```

---

## 7. Agent checklist (copy this mentally)

When user says **deploy**:

- [ ] Read this guide
- [ ] **Analyze first**: what is installed vs what this API actually needs; install only the gap
- [ ] Delete old local `./api`, then `GOOS=linux GOARCH=amd64 go build -o api ./cmd/api`
- [ ] Ensure SSH key permissions (`chmod 400` on PEM)
- [ ] Ensure `/opt/iuqt/api`, systemd, Nginx exist (bootstrap **only missing** pieces)
- [ ] Sync local `.env` **as-is** (do not change APP_ENV / secrets / anything)
- [ ] Confirm DNS for `iuqt.novainpk.com` before Certbot / public HTTPS claims
- [ ] Stop service → delete old `/opt/iuqt/api/api` → install new binary → start `iuqt-api`
- [ ] Verify process + local curl + (if DNS ready) public domain
- [ ] Delete local `./api` after successful deploy (`rm -f ./api`)
- [ ] Report URL and any blockers (DNS, Mongo, missing `.env`)

Do **not**:

- Deploy unless the user explicitly asked (code changes ≠ permission to deploy)
- Install unnecessary or heavy packages (Go, Docker, Redis, NATS, local Mongo, Node, etc.) unless required
- Rewrite `.env` for “production” or change local-equivalent config on the server
- Commit the `./api` binary (or any build artifact) to git
- Force-push or commit secrets / PEM / `.env`
- Expose the API on `0.0.0.0:8080` publicly if Nginx is the front door (prefer `127.0.0.1:8080`)
- Change unrelated app code during a deploy unless asked

---

## 8. Related docs

- API documentation: `docs/API_DOCUMENTATION.md`
- Flutter client guide: `docs/FLUTTER_IMPLEMENTATION_GUIDE.md`
- Project context: `docs/PROJECT_CONTEXT.md`
- Architecture reference: `docs/reference/architecture-document-en.md`
- Postman: `postman.json`
