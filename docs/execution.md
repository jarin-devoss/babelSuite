---
title: Execution
---

# Execution

[Back to index](index.md)

## Launch Model

An execution is one run of a suite under:

- one selected profile
- one selected (or auto-detected) backend
- one resolved flat topology

```
POST /api/v1/executions
  { suiteId, profile, backend? }
       │
       ▼
 resolve topology
       │
       ▼
 select backend
       │
       ▼
 convert nodes → step specs
       │
       ▼
 dispatch to backend ──► stream events + logs over SSE
```

The execution service keeps:

- execution summaries (for the overview list)
- detailed execution records (per-run metadata)
- step snapshots (per-step status and progress)
- events (timestamped status transitions)
- log lines (per-step output)

## Launchable Suites

The launch API exposes suites as `LaunchSuite` objects, each with:

- suite identity (id, title, repository)
- profile options available for that suite
- backend options from platform settings

This ensures the UI shows only suites that can actually be launched.

## Backends

The execution service resolves the backend from platform settings:

| Kind | Description |
|------|-------------|
| `local` | Runs steps via the local Docker daemon |
| `kubernetes` | Dispatches steps to a configured Kubernetes cluster |
| `remote-agent` | Routes work to a registered remote worker process |

If platform settings are missing or empty, the service falls back to a local binding automatically.

## Step Spec

Each topology node becomes a step spec that carries:

- execution and suite metadata
- selected profile and runtime profile
- env vars and request headers
- backend identity
- source suite identity (for imported nested-suite nodes)
- dependency alias, resolved ref, and digest
- step index and total step count
- full node definition

## Execution Status And Restarts

An execution is `Booting` while it runs and ends `Healthy`, `Failed` or `Interrupted`.

**Interrupted** means the control plane that was running the execution stopped before it finished: it crashed, was killed, or was shut down. Nothing resumes the run, so it is over; its unfinished steps are recorded as failed (the one that was running) or skipped (the ones that had not started), and an event says why.

How it is decided:

- Every control plane process has an id and keeps a short *lease* on each execution it runs, renewed every few seconds in the primary store.
- On start, and every few seconds after, a control plane ends every unfinished execution whose lease has expired and that it does not own itself. A control plane shutting down in an orderly way ends its own the same moment.
- Executions, their events and logs are kept in the primary store with the workspace that started them, so a restarted control plane lists them again for the same workspace.

Only one control plane runs on a store at a time. Another one started on it stands by, and reads the saved executions only when it takes over: see [Operations](operations.md#one-running-control-plane-and-standbys).

On start the control plane also removes what runs it no longer drives left on its Docker host (containers, networks, volumes) and the workspace directories of finished runs. Set `BABELSUITE_REAP_ON_START=false` to turn that off. A run whose control plane is alive is never touched; see [Zombie Detection](environments.md#zombie-detection).

Two heavy steps do not run in one suite's sidecar at the same time: a `traffic.*` step and a `security.flood` step on the same suite and profile take turns, and the one that waits says whom it waits for.

## Execution Workspace

Every execution gets a host directory that is bind-mounted into every container in that run at a fixed path. It is created before the first step starts and removed when the execution environment is reaped.

Inside each container two paths are available:

| Path | Purpose |
|------|---------|
| `$BABELSUITE_WORKSPACE_DIR` | Shared volume — readable and writable by every step in the same execution |
| `$BABELSUITE_ARTIFACTS_DIR` | Kubernetes backend only. On Docker, `.export()` paths are read from the workspace mount after the step exits |

The workspace is isolated per execution. Two concurrent runs never share one. Files written by one step are immediately visible to any downstream step in the same run without any artifact export configuration.

## Live Streams

Executions expose two SSE endpoints:

| Endpoint | Content |
|----------|---------|
| `GET /api/v1/executions/:id/events` | Status change events per step |
| `GET /api/v1/executions/:id/logs` | Log line stream per step |

The live execution page subscribes to both streams so the UI updates without polling.

![Live execution: logs streaming from a booting payment suite, with the topology panel grouping steps into waves and counters for healthy, running, failed, skipped and pending steps](images/live-execution.png)

!!! note
    The web app reads these streams with `fetch`, which sends the session cookie. A client that can send neither a header nor a cookie can pass the session token as a query parameter (`?token=...`).

### Topology Graph

The **Graph** button draws the same dependency graph the engine executes, read down the page: each wave is a row below the one it waits for. A wave too wide for the screen wraps onto further rows, with a suite's steps kept together, so there is only ever down to scroll. Clicking a node filters the logs to that step; `Ctrl`/`⌘` + scroll zooms, dragging or the arrow keys pan, and the mini-map in the corner jumps to any part of a long graph.

![The topology graph of a suite that imports others, each imported suite's nodes under its own name](images/topology-graph-composite.png)

## Execution Overview

The engine maintains a rolling in-memory overview of recent and active executions:

- `GET /api/v1/engine/overview` — current snapshot
- `GET /api/v1/engine/overview/stream` — SSE stream of overview updates

The home dashboard uses the SSE stream to display live execution status.

![Executions and runs: three healthy runs with their profile, trigger, duration and step counts](images/executions.png)

## Remote Agents

When the selected backend is `remote-agent`, the coordinator assigns work to registered workers:

1. Control plane queues the step as a pending assignment
2. Worker polls `POST /agent-control/claims/next` to claim work
3. Worker extends leases via `POST /agent-control/jobs/:id/lease`
4. Worker streams state and logs back to the control plane
5. Worker marks the job complete via `POST /agent-control/jobs/:id/complete`

See [Agents](agents.md) for the full worker lifecycle and payload reference.

## Environment Inventory

While executions run, Docker resources (containers, networks, volumes) are tracked on the environments page at `/environments`. The backend API path for this is `/api/v1/sandboxes`.

See [Environments](environments.md) for the inventory model and cleanup operations.

## Health And Readiness

The control plane exposes readiness checks around execution dependencies:

- `database` — primary store availability
- `cache` — Redis availability (optional)
- `platform` — platform settings readable
- `profiles` — profile store available
- `catalog` — the suite catalog has been read once
- `agents` — at least one registered agent, when agent backends are configured

See [Operations](operations.md) for the full health endpoint reference.

## Related Pages

- [Agents](agents.md) — remote worker lifecycle and coordination API
- [Environments](environments.md) — runtime resource inventory and cleanup
- [Operations](operations.md) — health/readiness endpoints and telemetry
- [Suites](suites.md) — suite topology and how it maps to step specs
