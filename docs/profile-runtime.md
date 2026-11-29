---
title: Profile Runtime Reference
---

# Profile Runtime Reference

[Back to index](index.md)

## Two Profile Layers

BabelSuite currently has two profile representations:

1. workspace profile files under `profiles/*.yaml`
2. managed profile records in the file named by `PROFILES_FILE` (default
   `babelsuite-profiles.yaml`), or the profile store API

Workspace files drive suite discovery, runtime env overlays, and inline `secretRefs`. Managed profiles support UI/API management, inheritance, defaults, and secret references.

## Workspace Profile Shape

The common checked-in profile shape looks like this:

```yaml
name: Local Debug
description: Verbose logs, local secrets, and relaxed timeouts.
default: true
runtime:
  suite: payment-suite
  repository: localhost:5000/core-platform/payment-suite
  profileFile: local.yaml
modules:
  - postgres
  - kafka
observability:
  logs: structured
  traces: enabled
  metrics: enabled
secretRefs:
  - key: DB_PASSWORD
    provider: Vault
    ref: kv/payment-suite/staging-db-password
env:
  PAYMENTS_API_BASE_URL: https://payments.staging.company.test
services:
  payment_gateway:
    env:
      API_PORT: 8080
```

Workspace suite discovery currently uses these fields directly:

- `name`
- `description`
- `default`
- `runtime.repository`
- `runtime.profileFile`
- `modules`

Profile loading and execution also consume optional `env`, `services.<step>.env`, `services.<step>.devices`, `services.<step>.memory`, `services.<step>.cpu`, `network.mode`, `agent.tags`, and `secretRefs` blocks from the same YAML body. `agent.tags` is read when the run is launched, before secrets are resolved, because it decides which backend runs it.

A name under `services:` must be the id or name of a step that starts a container, or the run stops at boot. See [Where A Value Goes](profiles.md#where-a-value-goes) for that rule and for which value wins when a key is set twice.

## Managed Profile Record Shape

Managed profiles stored through the API expose fields such as:

- `id`
- `name`
- `fileName`
- `description`
- `scope`
- `yaml`
- `secretRefs`
- `default`
- `extendsId`
- `launchable`
- `updatedAt`

The managed YAML payload is validated as YAML and can carry fields like:

- `secretRefs`
- `env`
- `services` (per-node `env:` and `devices:`)
- `network`

Example:

```yaml
network:
  mode: execution   # isolated Docker bridge — containers reach each other by node name

secretRefs:
  - key: API_TOKEN
    provider: Vault
    ref: kv/service/api-token

env:
  LOG_LEVEL: debug
  TELEMETRY_PROFILE: verbose

services:
  api:
    env:
      API_PORT: 8080
      API_MODE: strict
  seed-job:
    devices: ["gpu"]          # NVIDIA GPU attached to this step
  capture:
    devices: ["/dev/video0"]  # specific /dev path
  model-server:
    memory: 2Gi               # raises this step's 512 MB default ceiling
```

## Defaults And Selection

At launch time:

- the explicitly chosen profile wins
- otherwise the default profile is used when one exists
- otherwise the first available profile is used

## Dependency Profile Runtime

The clearest runtime profile flow today is on imported nested suites.

When a dependency manifest selects a child profile:

```yaml
dependencies:
  auth-module:
    ref: localhost:5000/core-platform/identity-broker
    version: 1.2.0
    profile: local.yaml
```

the resolver:

- verifies that `local.yaml` exists in the child suite
- reads `profiles/local.yaml` from that suite
- applies child `env:` and `services.<step>.env:` to imported nodes
- sets the imported node `runtimeProfile`
- adds `x-suite-profile` for imported mock nodes

## Current Runtime Metadata Fields

Execution step payloads can carry:

- `profile`
- `runtimeProfile`
- `env`
- `headers`

This is especially important for nested suites, where the imported runtime overlay is resolved before the step reaches the selected backend.

## Validation Rules

Managed profile records enforce:

- `name` is required
- `fileName` is required
- `fileName` must end in `.yaml` or `.yml`
- `yaml` is required and must parse
- file names must be unique within a suite
- `extendsId` must point at an existing profile when set
- secret refs need `key`, `provider`, and `ref`

## Practical Guidance

- Use workspace profiles for package-owned defaults, runtime env, and inline `secretRefs` that should travel with the suite.
- Use managed profiles for operator-managed overlays, inheritance, and UI-edited secret bindings.
- Use dependency `profile` when importing a suite that needs its own internal launch context.
- Keep profile file names stable, because they become runtime selectors and dependency references.
