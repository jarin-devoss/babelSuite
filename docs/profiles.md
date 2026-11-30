---
title: Profiles
---

# Profiles

[Back to index](index.md)

## What Profiles Do

Profiles are the launch-time configuration layer for a suite. They allow the same suite topology to run differently across environments such as local development, CI, staging, canary, or event-specific scenarios.

A profile can:

- set environment variables for the run
- select module hints and observability settings
- override individual service env vars — including `devices:` for hardware passthrough, `memory:` for a per-step memory ceiling and `cpu:` for a per-step CPU limit
- name the execution network mode (`network.mode`; `execution` is the only one)
- declare secret-backed env vars with `secretRefs`, whose values are [hidden in a run's output](platform.md#secrets-in-a-runs-output)
- inherit from another profile via `extendsId`
- require agents with particular routing tags via `agent.tags`

![Profiles and configuration for the notification-hub suite: a default local debug profile and a CI profile](images/profiles.png)

## Profile Sources

BabelSuite has two profile representations:

| Source | Location | Purpose |
|--------|----------|---------|
| **Workspace files** | `examples/oci-suites/<suite>/profiles/*.yaml` | Package-owned defaults, runtime overlays, and inline `secretRefs` that travel with the suite |
| **Managed records** | `babelsuite-profiles.yaml` / profiles API | Operator-managed overlays, secret bindings, UI-editable |

Workspace files drive the initial profile list for each suite. Managed records support creation, updates, deletion, and default selection through the UI and API.

## Workspace Profile Shape

The `local.yaml` of the `identity-broker` example:

```yaml
name: Local Debug
description: Debug logs, hour-long sessions, a local signing key.
default: true

env:
  LOG_LEVEL: debug

services:
  broker-api:
    env:
      SESSION_TTL_SECONDS: "3600"   # only broker-api reads it
    secretRefs:
      - key: JWT_SIGNING_KEY
        provider: Local Secret
        ref: secrets://developer/jwt-signing-key
```

Workspace suite discovery uses `name`, `description` and `default`, and `runtime.repository`, `runtime.profileFile` and `modules` when a profile has them. A key nothing reads is ignored. Profile loading and execution also consume optional `env`, `services.<step>.env`, and `secretRefs` blocks from the same YAML body.

### Where a `Local` secret comes from

A reference with the `Local` provider takes, in this order, a global override of the platform settings whose key matches, or a variable of the server named `BABELSUITE_SECRET_` followed by the key, by the whole `ref`, or by the last part of the `ref`, upper-cased with `/ - . :` as `_`. For `key: JWT_SIGNING_KEY`, `ref: secrets://developer/jwt-signing-key`, that is `BABELSUITE_SECRET_JWT_SIGNING_KEY`, `BABELSUITE_SECRET_DEVELOPER_JWT_SIGNING_KEY` or `BABELSUITE_SECRET_JWT_SIGNING_KEY`. Nothing else is read: any signed-in user can edit a profile, so a reference never reaches the server's own variables.

## Where A Value Goes

Each value lives in one place, and what it does decides the place:

| The value is | Put it in |
|--------------|-----------|
| read by `suite.star` to decide which steps exist, or passed to a builtin or plugin | the profile's `env:`, read with `env.get()` |
| read by several containers | the profile's `env:`, which reaches every container |
| read by one container, and different per profile | the profile's `services.<step>.env` |
| the same in every profile | `env=` in `suite.star` |
| a secret several containers read | `secretRefs`, which reaches every container |
| a secret one container reads | `services.<step>.secretRefs` |

When one key is set in more than one place, the later of these wins:

1. the profile's `env:` (with the platform's global overrides)
2. the step's `env=` in `suite.star`
3. the profile's `services.<step>.env`
4. secrets

A profile that `extendsId` another overrides its parent key by key at each level.

`<step>` is the id or name of a step that starts a container: `service.run`, `task.run` or `test.run`. A name under `services:` that is none of them, such as a misspelling, a mock or a log step, stops the run when it boots with an error naming it. This covers `env`, `secretRefs`, `devices`, `memory` and `cpu` alike. An imported suite's profile is checked against its own steps.

Two limits to know about:

- A module helper that reads `node.env` (a Postgres port, say) sees only the step's `env=` from `suite.star`, never the profile's `services:`. A value such a helper must know belongs in `env=`.
- A top-level `secretRefs` entry reaches every container of the run. To give a secret to one step only, put it under `services.<step>.secretRefs`: the same `key`, `provider` and `ref`. It wins over a top-level entry with the same key, for that step.

## Managed Profile Record Fields

Profiles stored via the API expose:

| Field | Description |
|-------|-------------|
| `id` | Record identifier |
| `name` | Display name |
| `fileName` | YAML filename (must end in `.yaml` or `.yml`) |
| `description` | Optional description |
| `scope` | Suite scope this profile belongs to |
| `yaml` | The profile YAML payload (validated on write) |
| `secretRefs` | Resolved secret references (`key`, `provider`, `ref`) exposed to the UI/API |
| `default` | Whether this is the default profile for the suite |
| `extendsId` | ID of a parent profile to inherit from |
| `launchable` | Whether this profile appears in the launch UI |
| `updatedAt` | Last modified timestamp |

The `yaml` payload supports:

```yaml
# Execution-scoped Docker network — all containers reachable by node name
network:
  mode: execution   # the only mode; the key can be left out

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
      API_MODE: strict
  seed-job:
    # Hardware devices attached to this step's container
    devices: ["gpu"]           # nvidia GPU (all)
    # devices: ["gpu:2"]       # exactly 2 GPUs
    # devices: ["/dev/ttyUSB0"] # USB serial device
    memory: 2Gi                # container memory ceiling for this step
    cpu: "1.5"                 # CPU limit in cores, or "500m"; unset is unlimited
```

### `network.mode`

Every run gets one isolated Docker bridge network, created when the execution starts and removed when it finishes. Every container joins it and is reachable by its node `name` as hostname — e.g. `redis:6379`, `payment-gateway:8080`. `execution` (or leaving the key out) is the only mode.

`host` and `none` are refused: saving a profile with one fails, and a run whose profile has one does not start. A profile-wide mode cannot work, because the shipped modules and the suite's gateway reach other steps by name on that network (`connect()` dials `<db name>:5432`), so a suite with a service could not run without it.

When suites are composed, a service name that more than one of them declares
gets a single publisher rather than being shared — see
[Runtime Library](runtime-library.md#service-names-when-suites-are-composed).

### `services.<name>.devices`

Hardware devices to pass through into the step's container. The profile controls which hardware each step gets; `suite.star` stays portable.

| Value | Docker | Kubernetes |
|-------|--------|-----------|
| `"gpu"` | nvidia `DeviceRequest` (all GPUs) | `nvidia.com/gpu: 1` limit + toleration |
| `"gpu:N"` | N GPUs | `nvidia.com/gpu: N` |
| `"/dev/foo"` | `DeviceMapping` bind | `smarter-devices/foo: 1` |

A profile is editable by any signed-in user, so the backend a step lands on decides whether a device is actually given, not the profile: the local Docker backend allows only what [`BABELSUITE_LOCAL_DEVICES`](configuration.md) lists, a remote agent only what its own [`AGENT_DEVICES`](agents.md#starting-a-remote-agent) lists, and a Kubernetes backend only what its [`allowedDevices`](configuration.md#agents) names. None of the three allows anything until its operator lists it; a step asking for a device its backend does not allow fails at boot, naming the device and the setting.

Different profiles can assign different hardware to the same node:

```yaml
# local.yaml — no GPU
services:
  seed-job:
    env:
      BATCH_SIZE: "100"

# perf.yaml — GPU for large batch
services:
  seed-job:
    devices: ["gpu"]
    env:
      BATCH_SIZE: "50000"
```

### `services.<name>.memory`

Container memory ceiling for one step. Step containers default to 512 MB, which
is ample for a script but not for a step that hosts a process with a large
working set — a model server, a JVM, an in-memory fixture. Raising it per step
keeps that default, and the protection it gives, for every other step.

Values use the same quantity grammar as Kubernetes, so the Docker and
Kubernetes backends agree on what a profile means. The suffixes are
**case-sensitive**.

| Value | Meaning |
|-------|---------|
| `2Gi`, `512Mi`, `1Ki` | Binary units — 1024-based |
| `2G`, `512M`, `2k` | Decimal units — 1000-based (note the lower-case `k`) |
| `1.5Gi` | Fractions are allowed |
| `2147483648` | A plain byte count |
| omitted, zero, negative, or unparseable | Default ceiling, currently 512 MB |

`2GB`, `512MB` and an upper-case `2K` are **not** valid suffixes and are
ignored, leaving the step on the default. Values below the 6 MB floor Docker
enforces fail the step with a named error rather than an opaque daemon
rejection.

```yaml
# local.yaml — only the model server gets more
services:
  ollama:
    memory: 2Gi
```

It is a ceiling, not a reservation: the step consumes only what it touches, and
is OOM-killed if it exceeds this. A step whose process dies with
`signal: killed` part-way through start-up is the signature of this limit being
too low.

Like `devices:`, the entry may be keyed by either the node id or the node name.

### `services.<name>.cpu`

CPU limit for one step. Unset means **no limit** — the step can use whatever
the host or node has, which is the default on every backend. Set it when one
step must not starve the others sharing a host: a load generator, a model
server, a build.

Values use the Kubernetes CPU grammar, so both backends read them the same way:

| Value | Meaning |
|-------|---------|
| `2`, `1.5` | Cores — fractions allowed |
| `500m` | Millicores — thousandths of a core |
| omitted, zero, negative, or unparseable | No limit |

| Backend | Applied as |
|---------|-----------|
| Docker | `NanoCPUs` — the container gets that many cores' worth of time |
| Kubernetes | `limits.cpu`; the request stays at `100m`, or drops to the limit if it is lower |
| Remote agent | Carried in the step request; the agent applies it with its own runner |

```yaml
# local.yaml — keep the model server off every core
services:
  ollama:
    memory: 2Gi
    cpu: "2"
```

A CPU limit throttles rather than kills, so one set too low shows up as a step
that is slow or times out, not one that fails outright.

### `agent.tags`

Routing tags a backend must carry to run this profile. The agents that run
suites list their `routingTags` in platform settings; when a launch does not
name a backend, it goes to an enabled backend carrying **every** tag here —
the default one if it qualifies.

```yaml
# peak.yaml — needs a GPU, so only a GPU-tagged agent may run it
agent:
  tags: [gpu-enabled]
services:
  seed-policies:
    devices: ["gpu"]
```

| Situation | Result |
|-----------|--------|
| No `agent.tags` | The default backend, as before |
| Tags, and a backend carries them all | That backend; the default first if it qualifies |
| Tags no enabled backend carries | The launch is refused with `422`, naming the tags |
| A backend named at launch | Used as asked; if it lacks tags, the run starts with a warning saying which |

Tags compare case-insensitively. A profile inheriting through `extendsId` that
sets its own `agent.tags` replaces its parent's rather than adding to them, so
it can move a run to a different kind of agent.

## Default Selection

At launch time:

1. The explicitly chosen profile wins.
2. Otherwise the profile marked `default: true` is used.
3. Otherwise the first available profile is used.

The backend is chosen next: the one named at launch, or else one carrying the
profile's [`agent.tags`](#agenttags).

## Suite Dependency Profiles

Nested suite dependencies can declare their own runtime profile in `dependencies.yaml`:

```yaml
dependencies:
  auth-module:
    ref: localhost:5000/core-platform/identity-broker
    version: 1.2.0
    profile: canary.yaml
```

That selected profile travels with the imported suite's resolved topology and step specs. The resolver reads the child suite's `profiles/canary.yaml` and applies its `env:` and per-service `services.<step>.env:` overlays to imported nodes before execution.

## Managed Profile Endpoints

| Method | Endpoint | Action |
|--------|----------|--------|
| `GET` | `/api/v1/profiles/suites` | List suite profile summaries |
| `GET` | `/api/v1/profiles/suites/:suiteId` | Get profiles for one suite |
| `POST` | `/api/v1/profiles/suites/:suiteId` | Create a profile |
| `PUT` | `/api/v1/profiles/suites/:suiteId/:profileId` | Update a profile |
| `DELETE` | `/api/v1/profiles/suites/:suiteId/:profileId` | Delete a profile |
| `POST` | `/api/v1/profiles/suites/:suiteId/:profileId/default` | Mark as default |

See [API](api.md) for the full route reference.

## Related Pages

- [Profile Runtime Reference](profile-runtime.md) - workspace vs managed profiles in depth, runtime overlays, dependency profile flow
- [Suites](suites.md) - how profiles relate to suite packages and launch options
- [Dependency Manifests](dependencies.md) - how dependency `profile` and `inputs` travel with nested suites
