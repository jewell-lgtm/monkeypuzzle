---
title: "Machines Plugin — self-hosting"
order: 11
section: "Machines Plugin"
label: "Self-hosting"
---
<!-- Generated from docs/self-hosting.md by scripts/sync-docs.mjs — edit the source, then run `pnpm sync-docs`. -->
The [Machines Plugin](/docs/remote-development/) includes an optional server,
`mp-server`, for the [piece registry](/docs/server-tracking/). Deploy it to
see the pieces you publish from different machines in one place.
Remote work over SSH works without the server.
Each developer initially sees only their own pieces through the dashboard,
HTTP API and MCP. PR monitoring is optional and secondary.
It's source-available under FSL-1.1-MIT —
self-hosting and internal use are free.

This guide installs the server on Kubernetes with the official Helm chart in
[`deploy/charts/monkeypuzzle`](https://github.com/jewell-lgtm/monkeypuzzle/blob/main/deploy/charts/monkeypuzzle). A single
`helm install` brings up the registry server and bundled Postgres. Temporal and
the PR-sync worker are disabled by default. Point at external Postgres for production.

> Just kicking the tyres? `cd apps/mp-server && docker compose up --build` runs
> the same stack with Docker Compose. See
> [`apps/mp-server`](https://github.com/jewell-lgtm/monkeypuzzle/blob/main/apps/mp-server). The Helm chart is the supported path for
> a durable, internet-reachable deployment.

## Architecture

| Component | What it is | Chart resource |
| --- | --- | --- |
| **server** (`mp-server serve`) | HTTP: HTML dashboard for humans + MCP endpoint for agents | Deployment + Service (+ Ingress) |
| **worker** (`mp-server worker`) | Optional PR monitor; enable `prSync.enabled` | Deployment when enabled |
| **Postgres** | Durable piece registry, accounts and optional PR cache | StatefulSet (bundled) or external |
| **Temporal** | Optional PR sync workflows | Disabled by default |

The server and worker run the **same image** with different commands.

The default home page is the private piece registry. Publish from the CLI using
[mp tracking](/docs/server-tracking/); agents query MCP `list_pieces`. To enable
secondary PR monitoring, set `prSync.enabled: true` and either
`temporal.enabled: true` or `externalTemporal.hostPort`. The PR view appears at
`/repositories`. Login never initiates a PR sync.

## Prerequisites

- A Kubernetes cluster and `kubectl` context pointing at it.
- [Helm](https://helm.sh) 3.8+ (or 4.x).
- An ingress controller (e.g. Traefik, nginx) and a DNS name pointing at it, if
  you want the server reachable over the internet. **The public URL is required
  for OAuth to work** — WorkOS redirects back to it and MCP clients use it as the
  resource indicator.
- A [WorkOS](https://dashboard.workos.com) account (free tier is fine).

## 1. Configure WorkOS

The server delegates login to WorkOS AuthKit, which brokers GitHub OAuth for both
humans (web) and agents (MCP). In the WorkOS dashboard:

1. **Create an AuthKit application** and add a **GitHub OAuth connection**. Turn
   **"Return GitHub OAuth tokens" ON** — the server needs the user's GitHub token
   to read their repos and PRs.
2. Set the **redirect URI** to `https://<your-host>/auth/callback`.
3. Add a **Resource Indicator** equal to your public base URL
   (`https://<your-host>`), and enable **Dynamic Client Registration** /
   **Client ID Metadata Document** so MCP clients can register.
4. Note your **API key** (`sk_...`), **Client ID** (`client_...`), and **AuthKit
   domain** (`https://<your-app>.authkit.app`).

### (Optional) GitLab login

WorkOS has no built-in GitLab connector, so GitLab sign-in uses a **direct
GitLab OAuth2** leg instead — GitHub keeps using WorkOS unchanged. It is opt-in:
the GitLab login button only appears when both `GITLAB_OAUTH_CLIENT_ID` and
`GITLAB_OAUTH_CLIENT_SECRET` are set.

1. In GitLab (**User settings → Applications**, or a group/instance application),
   create an OAuth application with scopes **`read_api`** and **`read_user`** and
   redirect URI `https://<your-host>/auth/callback`.
2. Provide the credentials via env:

   ```bash
   GITLAB_OAUTH_CLIENT_ID=...        # GitLab application id
   GITLAB_OAUTH_CLIENT_SECRET=...    # GitLab application secret
   GITLAB_BASE_URL=https://gitlab.com  # or your self-managed instance URL
   ```

## 2. Generate server secrets

```bash
# Cookie signing key (>= 16 bytes) and the AES-256-GCM token key (exactly 32 bytes).
openssl rand -base64 32   # -> secrets.sessionSecret
openssl rand -base64 32   # -> secrets.tokenEncryptionKey
```

## 3. Write your values

Create `my-values.yaml` (keep it out of version control — it holds secrets):

```yaml
# Public, internet-reachable URL. Must match the WorkOS redirect/resource.
publicBaseURL: https://mp.example.com
secureCookies: true

image:
  # The server image. Build + push your own (see §6) or use a published tag.
  repository: ghcr.io/jewell-lgtm/monkeypuzzle/mp-server
  tag: "0.1.0"

workos:
  apiKey: sk_live_xxx
  clientId: client_xxx
  authkitDomain: https://your-app.authkit.app

secrets:
  sessionSecret: <openssl rand -base64 32>
  tokenEncryptionKey: <openssl rand -base64 32>

ingress:
  enabled: true
  className: traefik          # or nginx, etc.
  host: mp.example.com
  # tls:
  #   - secretName: mp-tls
  #     hosts: [mp.example.com]
```

Prefer to manage secrets out of band? Create a Kubernetes Secret yourself with the
keys `DATABASE_URL`, `WORKOS_API_KEY`, `WORKOS_CLIENT_ID`, `AUTHKIT_DOMAIN`,
`SESSION_SECRET`, `TOKEN_ENCRYPTION_KEY` and set `existingSecret: <name>` — the
chart will reference it instead of templating one from values.

## 4. Install

```bash
helm install mp deploy/charts/monkeypuzzle \
  --namespace monkeypuzzle --create-namespace \
  -f my-values.yaml

kubectl -n monkeypuzzle rollout status deploy/mp-monkeypuzzle-server
```

The server runs its own database migrations on startup, so there's no separate
migration step. Once the rollout is healthy, open `https://mp.example.com` and
sign in with GitHub.

No ingress? Port-forward instead (OAuth won't complete without a public URL, but
the UI loads):

```bash
kubectl -n monkeypuzzle port-forward svc/mp-monkeypuzzle-server 8080:80
```

## 5. Connect an MCP client

The server is also an MCP endpoint at `https://mp.example.com/mcp`. Point your
agent at it; it discovers auth via
`https://mp.example.com/.well-known/oauth-protected-resource` and registers
dynamically through WorkOS.

## 6. Building the server image

Until a public image is published for your platform you can build and push your
own — the server and worker share one image:

```bash
docker build -f apps/mp-server/Dockerfile -t <registry>/mp-server:<tag> .
docker push <registry>/mp-server:<tag>
# then set image.repository / image.tag in your values
```

## Production notes

For a durable production registry, use managed/external Postgres:

```yaml
postgres:
  enabled: false
externalDatabase:
  url: postgres://user:pass@db.internal:5432/mp?sslmode=require

```

If PR monitoring is enabled, production deployments should also use external
Temporal via `externalTemporal.hostPort`. The optional bundled Temporal is a
single-replica `start-dev` server (in-memory — its
state is lost on restart). Sync workflows are idempotent re-syncs, so a restart
only triggers a re-sync — but it is **not** a production Temporal. App data (pieces, accounts, repos, PRs, encrypted tokens) lives in
Postgres, so persist *that* (the bundled Postgres uses a PVC by default).

### Analytics

The dashboard loads no analytics by default. To use your own
[Umami](https://umami.is) instance, add its script URL and site ID:

```yaml
analytics:
  scriptURL: https://analytics.example.com/script.js
  websiteID: <your Umami site ID>
```

Outside Helm, set `ANALYTICS_SCRIPT_URL` and `ANALYTICS_WEBSITE_ID`. Repository
names, page titles and query strings are removed before anything is sent.

## Upgrading

Chart 0.2.0 makes the registry primary and disables PR monitoring by default.
Existing installations that want to retain PR monitoring must explicitly set
`prSync.enabled: true` and configure bundled or external Temporal.

```bash
helm upgrade mp deploy/charts/monkeypuzzle -n monkeypuzzle -f my-values.yaml
```

Pods roll automatically when the rendered secret changes (a checksum annotation
forces it). New migrations apply on server startup.

## Uninstalling

```bash
helm uninstall mp -n monkeypuzzle
# The Postgres PVC is retained by default; delete it to drop the data:
kubectl -n monkeypuzzle delete pvc -l app.kubernetes.io/instance=mp
```

## Configuration reference

See [`deploy/charts/monkeypuzzle/values.yaml`](https://github.com/jewell-lgtm/monkeypuzzle/blob/main/deploy/charts/monkeypuzzle/values.yaml)
for every value and its default.
