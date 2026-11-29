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
| A step calls the suite's mocks | yes | yes, where pods resolve `host.docker.internal` (Docker Desktop, kind) | only when the agent reaches the control plane host's loopback (see [below](#mocks-from-a-remote-agent)) |
| `traffic.*` or `security.*` aimed at a service of the suite | yes | no: the gateway cannot reach a pod | no: the service is on the agent's host |
| Reports from `.export()` | collected | collected | not collected, so an enforced `junit` or `ctrf` export fails the step |
| [Stateful mock state](mocking.md#stateful-mocking) | one per run | shared by every run of the suite | shared by every run of the suite |
| Profile `memory` and `cpu` | container limits | pod limits | container limits on the agent |
| Profile `devices` | Docker device mappings | pod resource limits | the agent's Docker |

## Mocks From A Remote Agent

A suite's gateway listens on the control plane host's loopback only. The agent hands steps that address with the host from its `AGENT_CONTROL_PLANE_URL` in place of `127.0.0.1`, so a step reaches the mocks when that host leads to the loopback:

- a VM behind NAT, such as VirtualBox's `10.0.2.2`
- an agent in Docker Desktop reaching its host as `host.docker.internal`

An agent on another machine across a network does not reach them.

See [Agents](agents.md) for setting up Kubernetes and remote backends, and [deployment mode](configuration.md#mode) for which of them a run may land on.
