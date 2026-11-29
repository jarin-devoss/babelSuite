---
title: Operations
---

# Operations

[Back to index](index.md)

This page covers health probes, telemetry, and the cache and datastore configuration needed to run BabelSuite in production.

---

## Health Endpoints

The control plane exposes both short and namespaced paths for each probe.

| Endpoint | Description |
|----------|-------------|
| `GET /healthz` | Process liveness — returns `200 OK` if the server is running |
| `GET /readyz` | Full readiness report — fails with `503` if any required subsystem is unhealthy |
| `GET /readyz/{subsystem}` | Check a single subsystem by name |
| `GET /api/v1/system/healthz` | Same as `/healthz`, namespaced under the API prefix |
| `GET /api/v1/system/readyz` | Same as `/readyz`, namespaced under the API prefix |
| `GET /api/v1/system/readyz/{subsystem}` | Single-subsystem check, namespaced |

### Readiness Subsystems

`/readyz` checks each subsystem and returns a JSON report. Required subsystems fail the overall readiness when unhealthy; optional subsystems are reported but do not block.

| Subsystem | Required | Description |
|-----------|----------|-------------|
| `database` | Yes | Primary datastore connectivity |
| `platform` | Yes | Platform settings file readable |
| `profiles` | Yes | Profile store accessible |
| `catalog` | Yes | The suite catalog has been read from the registries once since start. A run launched before then waits for it (up to two minutes) instead of resolving against an empty catalog |
| `agents` | No | At least one registered agent (when agent backends are configured) |
| `cache` | No | Redis connectivity |
| `telemetry` | No | OTLP exporter reachable |
| `launch-suites` | No | How many suites can be launched |

These are the names `/readyz/{subsystem}` accepts.

A registry sync (`POST /api/v1/platform-settings/registries/{registryId}/sync`)
re-reads the catalog without making it unready: the old catalog answers until the
new one is complete, then the two are swapped.

---

## Telemetry

BabelSuite exports OpenTelemetry traces and metrics from both the control plane and the frontend.

### Example Configuration

```bash
OTEL_EXPORTER_OTLP_ENDPOINT=http://otel-collector:4318
OTEL_SERVICE_NAME=babelsuite-control-plane
OTEL_EXPORTER_OTLP_INSECURE=true
OTEL_RESOURCE_ATTRIBUTES=env=production,team=platform
```

### Environment Variables

| Variable | Default | Description |
|----------|---------|-------------|
| `OTEL_EXPORTER_OTLP_ENDPOINT` | — | OTLP collector endpoint (HTTP or gRPC) |
| `OTEL_SERVICE_NAME` | `babelsuite-backend` | Service name reported to the collector |
| `OTEL_EXPORTER_OTLP_INSECURE` | `false` | Skip TLS verification (for local collectors) |
| `OTEL_EXPORTER_OTLP_HEADERS` | — | Additional headers sent with each OTLP request |
| `OTEL_RESOURCE_ATTRIBUTES` | — | Comma-separated `key=value` resource attributes |

!!! note
    If telemetry is not configured, the readiness report marks the `telemetry` subsystem as `disabled` — the server continues to run normally.

---

## Cache Layer

Redis is optional. When present, it accelerates:

- Platform settings and profile reads
- Execution runtime state
- Catalog discovery results
- Coordination fast paths

If Redis is not configured, the control plane falls back to the primary store for all reads. The readiness report reflects the cache state as `disabled` rather than failing.

### Configuration

| Variable | Default | Description |
|----------|---------|-------------|
| `REDIS_ADDR` | *(empty)* | Redis host and port (e.g. `localhost:6379`) — leave blank to disable |
| `REDIS_PASSWORD` | *(empty)* | Redis authentication password |
| `REDIS_DB` | `0` | Redis logical database index |
| `REDIS_PREFIX` | `babelsuite` | Key prefix for all cache entries |

---

## Primary Datastore

MongoDB is the store the server uses.

| Variable | Default | Description |
|----------|---------|-------------|
| `MONGO_URI` | `mongodb://localhost:27017` | MongoDB connection string |
| `MONGO_DB` | `babelsuite` | MongoDB database name |

```bash
MONGO_URI=mongodb://localhost:27017
MONGO_DB=babelsuite
```

To run on PostgreSQL instead, set `DB_DRIVER=postgres` and `POSTGRES_URL=postgres://user:password@host:5432/babelsuite`. The schema is created and migrated at startup, and data is not moved between datastores. The backup commands below are MongoDB's; back up PostgreSQL with `pg_dump`. See [Configuration](configuration.md#datastore).

---

## Middleware Stack

Every API request passes through the shared middleware stack in this order:

```
Recovery → Security Headers → CORS → CSRF → Body Limit (10 MB) →
Request IDs → Auth Session → OTel Trace → Trace Context → HTTP Metrics → Audit
```

| Layer | What it does |
|-------|-------------|
| Recovery | Converts a panic in any handler into a 500 instead of dropping the connection |
| Security Headers | Adds HSTS and related response headers, honouring `TRUSTED_PROXIES` |
| CORS | Enforces the `FRONTEND_URL` origin allowlist |
| Body Limit | Rejects request bodies over 10 MB |
| CSRF | Double-submit cookie check on state-mutating requests (see below) |
| Request IDs | Attaches a unique ID to each request for log correlation |
| Auth Session | Verifies JWT and populates request context |
| OTel Trace | Starts a span and propagates trace context |
| HTTP Metrics | Records request duration and status code |
| Audit | Logs writes and sensitive reads to the audit trail |

---

## CSRF Protection

BabelSuite uses a **double-submit cookie** strategy. On every `GET` response the server issues a random `csrf_token` cookie (SameSite=Strict). Browsers must echo the cookie value back as an `X-CSRF-Token` request header on all state-mutating methods (`POST`, `PUT`, `PATCH`, `DELETE`).

**Exemption:** requests that supply a valid `Authorization: Bearer <token>` header skip the CSRF check. Custom request headers cannot be set by cross-origin HTML forms or embedded resources, so Bearer-authenticated API calls are inherently CSRF-safe.

### Frontend integration

```js
// Read the token once after login (it is already set by the first GET response)
function getCsrfToken() {
  return document.cookie
    .split('; ')
    .find(row => row.startsWith('csrf_token='))
    ?.split('=')[1] ?? '';
}

// Attach it to every mutating fetch
fetch('/api/v1/executions', {
  method: 'POST',
  headers: {
    'Content-Type': 'application/json',
    'X-CSRF-Token': getCsrfToken(),
  },
  body: JSON.stringify(payload),
});
```

### API clients

CLI and programmatic clients authenticate with `Authorization: Bearer <token>` and are fully exempt from the CSRF check — no extra configuration is required.

---

## TLS / HTTPS

BabelSuite does not terminate TLS itself; TLS should be handled by a reverse proxy or load balancer in front of the control plane.

### Recommended nginx configuration

```nginx
server {
    listen 443 ssl http2;
    server_name babelsuite.example.com;

    ssl_certificate     /etc/ssl/certs/babelsuite.crt;
    ssl_certificate_key /etc/ssl/private/babelsuite.key;
    ssl_protocols       TLSv1.2 TLSv1.3;
    ssl_ciphers         HIGH:!aNULL:!MD5;

    location / {
        proxy_pass         http://127.0.0.1:8090;
        proxy_set_header   Host              $host;
        proxy_set_header   X-Real-IP         $remote_addr;
        proxy_set_header   X-Forwarded-For   $proxy_add_x_forwarded_for;
        proxy_set_header   X-Forwarded-Proto $scheme;
    }
}
```

Set `TRUSTED_PROXIES=127.0.0.1` so BabelSuite reads the real client IP and proto from the forwarded headers, which also enables the HSTS response header and marks the CSRF cookie as `Secure`.

### mTLS between control plane and agents

Set the `AGENT_SHARED_SECRET` environment variable on both the control plane and each agent. With it set, requests without a valid shared-secret header are rejected before any processing. **Without it, those routes accept anyone who can reach the server.** For full mTLS, place each component behind a service mesh (e.g. Istio, Linkerd) that handles certificate rotation automatically.

---

## Worker Health

The remote agent process exposes its own liveness probe and a small control API for managing in-progress steps.

| Endpoint | Description |
|----------|-------------|
| `GET /healthz` | Worker liveness check |
| `GET /api/v1/agent/info` | Agent identity and runtime capabilities |
| `POST /api/v1/agent/run` | Start a step |
| `POST /api/v1/agent/jobs/{jobId}/cancel` | Cancel an in-progress step |
| `POST /api/v1/agent/jobs/{jobId}/cleanup` | Clean up resources from a completed step |

---

## Kubernetes Deployment (Helm)

A production-grade Helm chart is included at `helm/babelsuite/`.

### Quick install

```bash
helm install babelsuite ./helm/babelsuite \
  --namespace babelsuite --create-namespace \
  --set secrets.jwtSecret="$(openssl rand -hex 32)" \
  --set secrets.adminEmail="admin@example.com" \
  --set secrets.adminPassword="changeme" \
  --set config.frontendURL="https://babelsuite.example.com" \
  --set mongodb.uri="mongodb://mongo:27017" \
  --set ingress.enabled=true \
  --set ingress.className=nginx \
  --set "ingress.hosts[0].host=babelsuite.example.com" \
  --set "ingress.hosts[0].paths[0].path=/" \
  --set "ingress.hosts[0].paths[0].pathType=Prefix"
```

### Production secrets

Never pass secrets via `--set` in CI. Use an existing Secret instead:

```bash
kubectl create secret generic babelsuite-secrets \
  --from-literal=JWT_SECRET="$(openssl rand -hex 32)" \
  --from-literal=ADMIN_EMAIL=admin@example.com \
  --from-literal=ADMIN_PASSWORD="$(openssl rand -base64 18)" \
  -n babelsuite

helm install babelsuite ./helm/babelsuite \
  --namespace babelsuite \
  --set secrets.existingSecret=babelsuite-secrets \
  --set config.frontendURL=https://babelsuite.example.com \
  --set mongodb.uri=mongodb://mongo:27017
```

### One control plane

BabelSuite runs **one** control plane. An execution runs inside the process that started it, and the step queue and the live event and log streams are in that process's memory. A second replica would not run, take over or stream another one's executions, and it would start runs of its own on the same Docker host. The chart therefore refuses `replicaCount` above 1, and autoscaling, at render time:

```yaml
replicaCount: 1
allowMultipleReplicas: false   # the chart fails to render with more than one replica unless this is true
```

What a restart does is safe: executions are kept in the primary store, and one that was running when its control plane stopped is listed as `Interrupted` (see [Execution Status And Restarts](execution.md#execution-status-and-restarts)). `allowMultipleReplicas: true` is for a deployment that keeps replicas for availability only, with a single one receiving traffic.

### Redis + Telemetry

```yaml
redis:
  enabled: true
  addr: redis:6379

telemetry:
  enabled: true
  endpoint: http://otel-collector:4318
  serviceName: babelsuite
  resourceAttributes: env=production
```

---

## Database Migrations

BabelSuite's MongoDB store creates collections and indexes automatically on startup — no separate migration step is required for MongoDB.

### Backup and restore

```bash
# Backup
mongodump --uri "$MONGO_URI" --db "$MONGO_DB" --out /backup/$(date +%Y%m%d)

# Restore
mongorestore --uri "$MONGO_URI" --db "$MONGO_DB" /backup/20260526/babelsuite
```

Automate backups via a Kubernetes CronJob, a managed-database snapshot schedule, or a dedicated backup tool.

---

## See Also

- [Architecture](architecture.md) — system layers and component relationships
- [Configuration](configuration.md) — all environment variables
- [Agents](agents.md) — worker process lifecycle and endpoints
