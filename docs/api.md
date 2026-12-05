---
title: API
---

# API

[Back to index](index.md)

## Route Groups

The control plane API is grouped by responsibility.

## System

- `GET /healthz`
- `GET /readyz`
- `GET /readyz/{subsystem}`
- `GET /api/v1/system/healthz`
- `GET /api/v1/system/readyz`
- `GET /api/v1/system/readyz/{subsystem}`

## Authentication

- `GET /api/v1/auth/config`
- `POST /api/v1/auth/sign-up`
- `POST /api/v1/auth/sign-in`
- `POST /api/v1/auth/change-password`
- `POST /api/v1/auth/sign-out`
- `POST /api/v1/auth/refresh`
- `POST /api/v1/auth/forgot-password`
- `POST /api/v1/auth/reset-password`
- `GET /api/v1/auth/me`
- `GET /api/v1/auth/sso/providers`
- `GET /api/v1/auth/oidc/login`
- `GET /api/v1/auth/oidc/callback`
- `GET /api/v1/auth/oidc/exchange`

The `oidc/*` routes work when [single sign-on](auth.md#oidc-single-sign-on) is
configured, and answer `404` otherwise.

## Catalog

- `GET /api/v1/catalog/packages`
- `GET /api/v1/catalog/packages/{packageId}`
- `GET /api/v1/catalog/favorites`
- `POST /api/v1/catalog/favorites/{packageId}`
- `DELETE /api/v1/catalog/favorites/{packageId}`

## Suites

- `GET /api/v1/suites`
- `GET /api/v1/suites/{suiteId}`
- `POST /api/v1/suites`

!!! note
    `POST /api/v1/suites` validates `suiteStar` with no module resolver, so a
    suite that `load()`s an OCI module or a `@plugins/*` entry is rejected at
    registration. Suites using those must come from a registry instead.

## Profiles

- `GET /api/v1/profiles/suites`
- `GET /api/v1/profiles/suites/{suiteId}`
- `POST /api/v1/profiles/suites/{suiteId}`
- `PUT /api/v1/profiles/suites/{suiteId}/{profileId}`
- `DELETE /api/v1/profiles/suites/{suiteId}/{profileId}`
- `POST /api/v1/profiles/suites/{suiteId}/{profileId}/default`

## Executions

- `GET /api/v1/executions/launch-suites`
- `GET /api/v1/executions/resolve-ref`
- `GET /api/v1/executions/overview`
- `GET /api/v1/executions`
- `POST /api/v1/executions`
- `GET /api/v1/executions/{executionId}`
- `GET /api/v1/executions/{executionId}/events`
- `GET /api/v1/executions/{executionId}/logs`
- `GET /api/v1/executions/{executionId}/logs/snapshot`

## Engine

- `GET /api/v1/engine/overview`
- `GET /api/v1/engine/overview/stream`

## Platform Settings

- `GET /api/v1/platform-settings`
- `PUT /api/v1/platform-settings`
- `POST /api/v1/platform-settings/registries/{registryId}/sync`

## Plugins

- `GET /api/v1/platform-settings/plugins`
- `POST /api/v1/platform-settings/plugins`
- `PUT /api/v1/platform-settings/plugins/{name}`
- `DELETE /api/v1/platform-settings/plugins/{name}`
- `GET /api/v1/platform-settings/plugins/{name}/check`
- `POST /api/v1/platform-settings/plugins/{name}/validate`

## Environments

The frontend route is `/environments`, but the backing API currently uses `/api/v1/sandboxes`:

- `GET /api/v1/sandboxes`
- `GET /api/v1/sandboxes/events`
- `POST /api/v1/sandboxes/reap-all`
- `POST /api/v1/sandboxes/{sandboxId}/reap`

The inventory is read from the control plane host's Docker. It lists the resources labelled `babelsuite.managed=true` and groups them by `babelsuite.run_id`:

| Resources | `babelsuite.run_id` | Also labelled |
|-----------|---------------------|---------------|
| A run's step containers and execution network | the execution id | `babelsuite.suite`, `babelsuite.profile`, `babelsuite.orchestrator_pid` |
| A suite's shared APISIX sidecar | `sidecar-<suite>-<profile>` | `babelsuite.suite`, `babelsuite.profile` |

The run's network also lists the suite's sidecar as an attached endpoint, from the start of the run until it ends. A run whose containers still run after the process in `babelsuite.orchestrator_pid` has died — a control plane that crashed or was killed — is reported as a **Zombie**, and reaping it removes its containers and network. Sidecars carry no pid: a restarted control plane reuses a running sidecar, so it is never a zombie, and reaping one only removes it until the suite's next run starts it again.

Every enabled Kubernetes and remote-agent backend is listed too, each environment naming its backend (`backend`, `backendLabel`, `backendKind`):

| Backend | Listed | Reaped by |
|---------|--------|-----------|
| Kubernetes | the namespace's pods, headless Service and workspace claim labelled `babelsuite.execution` | deleting them, as when an execution ends |
| Remote agent | the agent's `GET /api/v1/agent/inventory`, from its own Docker | the agent's `POST /api/v1/agent/executions/{executionId}/reap` |

Their environment ids are `<backend>:<run>`. Neither has a pid to check, so one is a **Zombie** when the control plane does not own the run: it is not running it, and did not finish it in the last two minutes. An execution restored after a restart is not owned — nothing resumes it. A backend that cannot be reached adds a warning to the inventory rather than failing it.

## Agent Registry And Control Plane

- `GET /api/v1/agents`
- `POST /api/v1/agents/register`
- `POST /api/v1/agents/{agentId}/heartbeat`
- `DELETE /api/v1/agents/{agentId}`
- `POST /api/v1/agent-control/claims/next`
- `POST /api/v1/agent-control/jobs/{jobId}/lease`
- `POST /api/v1/agent-control/jobs/{jobId}/state`
- `POST /api/v1/agent-control/jobs/{jobId}/logs`
- `POST /api/v1/agent-control/jobs/{jobId}/artifacts`: one declared export's result, sent before the step is marked done. A file is at most 10 MB, and a step's exports together at most 50 MB — the same limits as the local backend's.
- `POST /api/v1/agent-control/jobs/{jobId}/complete`
- `ANY /api/v1/agent-control/executions/{executionId}/engine/{rest...}`: the mock engine's own mock routes (`/mocks/rest/`, `/mocks/grpc/`, `/mocks/async/`, `/mocks/ws/`, `/internal/mock-data/`), relayed for an agent. The caller must hold `AGENT_SHARED_SECRET`, and the control plane then checks that the run is live, is this agent's, and that the suite is the run's own or one it imports.
- `GET /api/v1/agent-control/executions/{executionId}/mock-gateway`: what an agent needs to [serve a run's mocks](backends.md#mocks-from-a-remote-agent) next to its steps: the gateway image and configuration, the routes, and what the agent's own gRPC front end needs to frame a call. It carries **no** secret of the mock engine's: the agent relays every mock call through the route below. It answers `403` when the control plane has no `AGENT_SHARED_SECRET`, and `404` for a run that is over or has no mocks.

## Worker Runtime

The standalone worker process exposes:

- `GET /healthz`
- `GET /api/v1/agent/info`
- `POST /api/v1/agent/run`
- `POST /api/v1/agent/jobs/{jobId}/cancel`
- `POST /api/v1/agent/jobs/{jobId}/cleanup`

## Cron Jobs

| Method | Path | Description |
|--------|------|-------------|
| `GET` | `/api/v1/cron-jobs` | List all cron jobs |
| `POST` | `/api/v1/cron-jobs` | Create a cron job |
| `GET` | `/api/v1/cron-jobs/{id}` | Get a single cron job |
| `PUT` | `/api/v1/cron-jobs/{id}` | Update a cron job |
| `DELETE` | `/api/v1/cron-jobs/{id}` | Delete a cron job |

## Mocks

- `/internal/mock-data/`
- `/mocks/rest/`
- `POST /mocks/grpc/{suiteId}/{surfaceId}/{operationId}`
- `POST /mocks/async/{suiteId}/{surfaceId}/{operationId}`
- `GET /mocks/ws/{suiteId}/{surfaceId}/{operationId}`

These are the suite gateway's back end. They are not session-authenticated: each requires the gateway's token (see `MOCK_SHARED_SECRET`) and answers `401` without it. A test reaches a mock through the gateway.

## Authentication Requirement

Most application routes are protected. Streaming routes allow session lookup from the query token so the browser can connect to SSE endpoints.

## Every Route

Every HTTP route the code registers, generated from those registrations. The Connect (gRPC) services have paths of their own and are not listed. The sections above say what the main routes do.
<!-- generated:routes -->

### Control plane

| Method | Path |
|--------|------|
| `GET` | `/` |
| `POST` | `/api/v1/agent-control/claims/next` |
| `ANY` | `/api/v1/agent-control/executions/{executionId}/engine/{rest...}` |
| `GET` | `/api/v1/agent-control/executions/{executionId}/mock-gateway` |
| `POST` | `/api/v1/agent-control/jobs/{jobId}/artifacts` |
| `POST` | `/api/v1/agent-control/jobs/{jobId}/complete` |
| `POST` | `/api/v1/agent-control/jobs/{jobId}/lease` |
| `POST` | `/api/v1/agent-control/jobs/{jobId}/logs` |
| `POST` | `/api/v1/agent-control/jobs/{jobId}/state` |
| `GET` | `/api/v1/agents` |
| `POST` | `/api/v1/agents/register` |
| `DELETE` | `/api/v1/agents/{agentId}` |
| `POST` | `/api/v1/agents/{agentId}/heartbeat` |
| `POST` | `/api/v1/auth/change-password` |
| `GET` | `/api/v1/auth/config` |
| `POST` | `/api/v1/auth/forgot-password` |
| `GET` | `/api/v1/auth/me` |
| `GET` | `/api/v1/auth/oidc/callback` |
| `GET` | `/api/v1/auth/oidc/exchange` |
| `GET` | `/api/v1/auth/oidc/login` |
| `POST` | `/api/v1/auth/refresh` |
| `POST` | `/api/v1/auth/reset-password` |
| `POST` | `/api/v1/auth/sign-in` |
| `POST` | `/api/v1/auth/sign-out` |
| `POST` | `/api/v1/auth/sign-up` |
| `GET` | `/api/v1/auth/sso/providers` |
| `GET` | `/api/v1/catalog/favorites` |
| `DELETE` | `/api/v1/catalog/favorites/{packageId}` |
| `POST` | `/api/v1/catalog/favorites/{packageId}` |
| `GET` | `/api/v1/catalog/packages` |
| `GET` | `/api/v1/catalog/packages/{packageId}` |
| `GET` | `/api/v1/cron-jobs` |
| `POST` | `/api/v1/cron-jobs` |
| `DELETE` | `/api/v1/cron-jobs/{id}` |
| `GET` | `/api/v1/cron-jobs/{id}` |
| `PUT` | `/api/v1/cron-jobs/{id}` |
| `GET` | `/api/v1/engine/overview` |
| `GET` | `/api/v1/engine/overview/stream` |
| `GET` | `/api/v1/executions` |
| `POST` | `/api/v1/executions` |
| `GET` | `/api/v1/executions/backends` |
| `GET` | `/api/v1/executions/launch-suites` |
| `GET` | `/api/v1/executions/overview` |
| `GET` | `/api/v1/executions/resolve-ref` |
| `GET` | `/api/v1/executions/{executionId}` |
| `GET` | `/api/v1/executions/{executionId}/events` |
| `GET` | `/api/v1/executions/{executionId}/logs` |
| `GET` | `/api/v1/executions/{executionId}/logs/snapshot` |
| `GET` | `/api/v1/platform-settings` |
| `PUT` | `/api/v1/platform-settings` |
| `GET` | `/api/v1/platform-settings/plugins` |
| `POST` | `/api/v1/platform-settings/plugins` |
| `DELETE` | `/api/v1/platform-settings/plugins/{name}` |
| `PUT` | `/api/v1/platform-settings/plugins/{name}` |
| `GET` | `/api/v1/platform-settings/plugins/{name}/check` |
| `POST` | `/api/v1/platform-settings/plugins/{name}/validate` |
| `POST` | `/api/v1/platform-settings/registries/{registryId}/sync` |
| `GET` | `/api/v1/profiles/suites` |
| `GET` | `/api/v1/profiles/suites/{suiteId}` |
| `POST` | `/api/v1/profiles/suites/{suiteId}` |
| `DELETE` | `/api/v1/profiles/suites/{suiteId}/{profileId}` |
| `PUT` | `/api/v1/profiles/suites/{suiteId}/{profileId}` |
| `POST` | `/api/v1/profiles/suites/{suiteId}/{profileId}/default` |
| `GET` | `/api/v1/sandboxes` |
| `GET` | `/api/v1/sandboxes/events` |
| `POST` | `/api/v1/sandboxes/reap-all` |
| `POST` | `/api/v1/sandboxes/{sandboxId}/reap` |
| `GET` | `/api/v1/suites` |
| `POST` | `/api/v1/suites` |
| `GET` | `/api/v1/suites/{suiteId}` |
| `GET` | `/api/v1/system/healthz` |
| `GET` | `/api/v1/system/readyz` |
| `GET` | `/api/v1/system/readyz/{subsystem}` |
| `POST` | `/api/v1/telemetry/metrics` |
| `POST` | `/api/v1/telemetry/traces` |
| `GET` | `/auth/config` |
| `POST` | `/auth/forgot-password` |
| `POST` | `/auth/login` |
| `POST` | `/auth/logout` |
| `GET` | `/auth/me` |
| `GET` | `/auth/oidc/callback` |
| `GET` | `/auth/oidc/exchange` |
| `GET` | `/auth/oidc/login` |
| `POST` | `/auth/register` |
| `POST` | `/auth/reset-password` |
| `GET` | `/auth/sso/providers` |
| `GET` | `/healthz` |
| `ANY` | `/internal/mock-data/` |
| `POST` | `/mocks/async/{suiteId}/{surfaceId}/{operationId}` |
| `POST` | `/mocks/grpc/{suiteId}/{surfaceId}/{operationId}` |
| `ANY` | `/mocks/rest/` |
| `GET` | `/mocks/ws/{suiteId}/{surfaceId}/{operationId}` |
| `GET` | `/readyz` |
| `GET` | `/readyz/{subsystem}` |

### Remote agent

| Method | Path |
|--------|------|
| `POST` | `/api/v1/agent/executions/{executionId}/reap` |
| `GET` | `/api/v1/agent/info` |
| `GET` | `/api/v1/agent/inventory` |
| `POST` | `/api/v1/agent/jobs/{jobId}/cancel` |
| `POST` | `/api/v1/agent/jobs/{jobId}/cleanup` |
| `POST` | `/api/v1/agent/run` |
| `GET` | `/healthz` |

<!-- /generated:routes -->
