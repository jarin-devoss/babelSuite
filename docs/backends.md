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
| A step calls the suite's mocks | yes | yes, where pods resolve `host.docker.internal` (Docker Desktop, kind) | only when the agent runs on the control plane's host: the gateway listens on loopback |
| `traffic.*` or `security.*` aimed at a service of the suite | yes | no: the gateway cannot reach a pod | no: the service is on the agent's host |
| Reports from `.export()` | collected | collected | not collected, so an enforced `junit` or `ctrf` export fails the step |
| [Stateful mock state](mocking.md#stateful-mocking) | one per run | shared by every run of the suite | shared by every run of the suite |
| Profile `memory` and `cpu` | container limits | pod limits | container limits on the agent |
| Profile `devices` | Docker device mappings | pod resource limits | the agent's Docker |

See [Agents](agents.md) for setting up Kubernetes and remote backends, and [deployment mode](configuration.md#mode) for which of them a run may land on.
