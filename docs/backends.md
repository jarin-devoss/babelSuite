---
title: Backends
---

# Backends

[Back to index](index.md)

A run uses one backend, chosen at launch. The suite file is the same on each, but what they can do is not. A step that a backend cannot do fails and says so; it is not simulated.

| | Local Docker | Kubernetes | Remote agent |
|---|---|---|---|
| `service.run`, `task.run`, `test.run` | containers on the control plane's host | pods | containers on the agent's host |
| `mock.api`, `plugin`, `security.*`, `traffic.*`, `log.*` | the control plane | the control plane | the control plane |
| A step calls the suite's mocks | yes | yes, where pods resolve `host.docker.internal` (Docker Desktop, kind) | yes, with `AGENT_SHARED_SECRET` set (see [below](#mocks-from-a-remote-agent)) |
| `traffic.*` or `security.*` aimed at a service of the suite | yes | no: the gateway cannot reach a pod | no: the service is on the agent's host |
| Reports from `.export()` | collected | collected | collected, uploaded by the agent before the step is marked done |
| [Stateful mock state](mocking.md#stateful-mocking) | one per run | shared by every run of the suite | shared by every run of the suite |
| Profile `memory` and `cpu` | container limits | pod limits | container limits on the agent |
| Profile `devices` | Docker device mappings, allowed by `BABELSUITE_LOCAL_DEVICES` | pod resource limits, allowed by `allowedDevices` | the agent's Docker, allowed by `AGENT_DEVICES` |

A profile can be edited by any signed-in user, so none of the three backends allows a device until its operator lists it; see [`services.<name>.devices`](profiles.md#servicesnamedevices).

## Mocks From A Remote Agent

For a run of a suite that has mocks, the agent starts a gateway for them on its own Docker, on the run's network. Steps reach it as they do on the local backend: by a mock's name or host, and at `BABELSUITE_GATEWAY_URL`. It answers only the mocks, publishes no port and is removed with the run. Load, security and plugin steps do not go to the agent; they run on the control plane against its own gateway.

The gateway never holds the mock engine's own secret. Instead, the agent runs a relay on its own host: the gateway calls it exactly as it would call the engine directly, with a token the agent made for this run alone, and the agent forwards the call over the same authenticated connection it already uses for registration, claims and reports — to a control-plane route scoped to this run, this agent, and this run's own suite (or one it imports). A gRPC mock's framing runs on the agent too, the same way, so no gRPC bytes cross the network either. Nothing a stray container on the agent's Docker could reach answers for another run, and nothing that crosses the network between the agent and the control plane carries a secret good for more than this one run.

It needs:

- **`AGENT_SHARED_SECRET`** on the control plane and the agent. Without it the control plane relays nothing, and the step is given the control plane's own gateway address instead, which it may not reach — the step's log says so.
- **A network path from containers on the agent's host to the control plane**: its HTTP(S) port, over `AGENT_CONTROL_PLANE_URL`. No separate gRPC port is needed from the agent's host, unlike on the control plane's own gateway.
- **The gateway image**, which the agent's Docker pulls if it does not have it.
- **A certificate the agent trusts**, when `AGENT_CONTROL_PLANE_URL` is `https`: checked by default, as for any Go client; add a private CA with [`AGENT_CA_FILE`](agents.md#starting-a-remote-agent). Left `http`, the agent logs once that this connection, and so the mocks relayed over it, are not encrypted.

See [Agents](agents.md) for setting up Kubernetes and remote backends, and [deployment mode](configuration.md#mode) for which of them a run may land on.

## Reports From A Remote Agent

The agent collects a step's `.export()`s the same way the local backend does, and uploads each one to the control plane before it tells it the step is done — so the report is there in time for `enforce=` to gate on, and shows in the execution view like any other. The same limits apply as on the local backend: one file is at most 10 MB, and a step's exports together are at most 50 MB.

An agent from before this existed does not upload anything, and every export falls back to not collected, the same as before.
