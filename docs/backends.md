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

It needs:

- **`AGENT_SHARED_SECRET`** on the control plane and the agent. The gateway holds the secret of the mock engine, which the control plane only gives to an agent that proves its own.
- **A network path from containers on the agent's host to the control plane**: its HTTP port, and its gRPC mock port (`8095`) for gRPC mocks. The addresses come from `AGENT_CONTROL_PLANE_URL`. An `https` URL means the engine is dialled on its own plain port of that host. Set [`AGENT_MOCK_ENGINE_ADDR` or `AGENT_MOCK_GRPC_ADDR`](agents.md#starting-a-remote-agent) where that is wrong. The Helm chart's Service exposes only the HTTP port, so expose `8095` as well for gRPC mocks.
- **The gateway image**, which the agent's Docker pulls if it does not have it.

!!! warning "The gateway calls the mock engine over plain HTTP"
    The mocked requests, their responses and the engine's secret cross the network between the agent and the control plane unencrypted, whatever `AGENT_CONTROL_PLANE_URL` says. Keep the two on a private network or a VPN.

Without `AGENT_SHARED_SECRET` no gateway is started, and the step's log says so. The step is given the control plane's gateway address instead, with the host from `AGENT_CONTROL_PLANE_URL` in place of `127.0.0.1`. That gateway listens on the loopback only, so it is reached from a VM behind NAT, such as VirtualBox's `10.0.2.2`, or from Docker Desktop's `host.docker.internal`, and not across a network.

See [Agents](agents.md) for setting up Kubernetes and remote backends, and [deployment mode](configuration.md#mode) for which of them a run may land on.

## Reports From A Remote Agent

The agent collects a step's `.export()`s the same way the local backend does, and uploads each one to the control plane before it tells it the step is done — so the report is there in time for `enforce=` to gate on, and shows in the execution view like any other. The same limits apply as on the local backend: one file is at most 10 MB, and a step's exports together are at most 50 MB.

An agent from before this existed does not upload anything, and every export falls back to not collected, the same as before.
