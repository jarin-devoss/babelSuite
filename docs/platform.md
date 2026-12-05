---
title: Platform Settings
---

# Platform Settings

[Back to index](index.md)

Platform settings define the physical execution environment for the control plane — where suites run, where packages come from, how secrets are sourced, and how notifications are delivered. All settings are stored in `configuration.yaml` and can be managed from the **Settings** section of the UI without restarting the server.

## API

| Method | Path | Description |
|--------|------|-------------|
| `GET` | `/api/v1/platform-settings` | Read current settings — requires admin session; [secrets](#secrets-in-the-settings-file) are never returned |
| `PUT` | `/api/v1/platform-settings` | Replace settings — requires admin session |
| `POST` | `/api/v1/platform-settings/registries/{registryId}/sync` | Trigger a registry catalog sync |
| `GET` | `/api/v1/platform-settings/plugins` | List all registered Lua plugins — admin only |
| `POST` | `/api/v1/platform-settings/plugins` | Register a new plugin — admin only |
| `PUT` | `/api/v1/platform-settings/plugins/{name}` | Update an existing plugin in-place — admin only |
| `DELETE` | `/api/v1/platform-settings/plugins/{name}` | Remove a plugin — admin only |
| `GET` | `/api/v1/platform-settings/plugins/{name}/check` | Static health check: validates trigger path and CUE schema |
| `POST` | `/api/v1/platform-settings/plugins/{name}/validate` | Validate a step config object against the plugin's CUE schema |

## Secrets In The Settings File

These fields hold secrets:

- `registries[].secret`
- `notifications.smtp.password`
- `agents[].tlsKey` and `agents[].serviceAccountToken`
- the `value` of a global override marked `sensitive`

**The API never returns them**, to any user. On save, a blank secret field means "unchanged" and the stored value is kept, so saving what the settings page shows does not wipe a password. To clear one, remove its entry or edit the settings file. Two cases need the value typed again: unmarking a `sensitive` override, and renaming a registry or agent id.

**They need not be in the file at all.** A secret field may name where the server finds the secret:

| Value | The secret is |
|-------|---------------|
| `${env:BABELSUITE_SECRET_ZOT_TOKEN}` | the server's environment variable of that name |
| `${file:/run/secrets/zot}` | the content of that file, without a trailing newline |

**Only what the operator of the server provides can be named.** A variable must start with `BABELSUITE_SECRET_`, and a file must be under `BABELSUITE_SECRET_DIR` (default `/run/secrets`), with no link leading out of it. An admin of the app chooses where a secret is sent, so without this rule they could read the server's own variables and files, such as `JWT_SECRET`.

A reference is shown as written, since it is only a name. It is resolved when the secret is used. A reference that is not allowed, a variable that is not set, or a file that cannot be read is an error that names the field: saving is refused, and the server does not start with such a settings file.

The settings file, the profile store and the agent runtime file are written readable by their owner only (`0600`). At start the server tightens one that is not, and logs that it did. A read-only mount is reported and left alone.

## Secrets In A Run's Output

A run replaces every secret value it holds with `********` before it records or streams anything: step logs, events, error messages, collected report contents and the resolved view of the suite. The values are:

- a profile's resolved `secretRefs`
- a global override marked `sensitive`
- the settings secrets listed above, including those read from `${env:...}` or `${file:...}`

A value of fewer than 4 characters is not replaced, and a value of several lines is replaced line by line. Only the value as stored is recognised: a step that prints it encoded (base64, URL-escaped) or one character at a time still shows it. A plain `env:` value is not a secret and is never replaced.

## Settings Sections

### Agents

Execution agents are the backends where suite steps run. The control plane routes work to agents based on the selected backend and routing tags.

| Field | Description |
|-------|-------------|
| `agentId` | Unique identifier for this agent |
| `name` | Display name |
| `type` | `local`, `remote-agent`, `remote-docker`, or `kubernetes` |
| `enabled` | Whether this agent accepts work |
| `default` | Whether this agent is used when no backend is specified — at most one enabled agent may be the default |
| `routingTags` | Tags this agent carries. A launch that names no backend goes to one carrying every tag in its profile's [`agent.tags`](profiles.md#agenttags) |
| `dockerSocket` | Docker socket path for `local` type |
| `hostUrl` | Base URL for remote agent connections |
| `tlsCert` / `tlsKey` | Stored, but no backend uses them yet |
| `kubeconfigPath` | Path to kubeconfig for `kubernetes` type |
| `targetNamespace` | Kubernetes namespace to dispatch step pods into |
| `serviceAccountToken` | Stored, but no backend uses it yet |
| `allowedDevices` | A `kubernetes` agent's allow list for [`services.<name>.devices`](profiles.md#servicesnamedevices) (`gpu`, `/dev/ttyUSB0`, ...): a device not listed is refused at boot, before a pod is created. Unset allows none |
| `apisixSidecar` | APISIX gateway sidecar configuration — required for all agents |

The `apisixSidecar` object:

| Field | Description |
|-------|-------------|
| `image` | APISIX container image (e.g. `apache/apisix:3.9.0-debian`) |
| `configMountPath` | Path of the file APISIX reads its routes from — the generated `apisix.yaml` is mounted onto this exact path, so it must be a file (default `/usr/local/apisix/conf/apisix.yaml`) |
| `listenPort` | Recorded with the sidecar settings; the sidecar listens on 9080 inside its container |

The sidecar runs in standalone mode with no Admin API, so there is no admin port to set. A settings file from an earlier version that still has `adminPort` or `capabilities` loads: the keys are ignored and dropped on the next save. The protocols the gateway serves are the ones its built-in plugins serve (HTTP family, WebSocket, gRPC, TCP, UDP, and publishing to Kafka, RocketMQ, MQTT and NATS); see [Mock Traffic](architecture.md#mock-traffic).

Runtime-populated fields (read-only):

| Field | Description |
|-------|-------------|
| `status` | Current agent status |
| `registeredAt` | When the agent last registered with the control plane |
| `lastHeartbeatAt` | Most recent heartbeat timestamp |
| `runtimeCapabilities` | Capabilities reported by the agent at registration |

### Registries

OCI registry entries drive the catalog. The control plane scans registered registries for suite packages and reusable modules.

| Field | Description |
|-------|-------------|
| `registryId` | Unique identifier |
| `name` | Display name |
| `provider` | `zot`, `ghcr`, `ecr`, `harbor`, `jfrog`, or `generic` |
| `registryUrl` | Base URL (e.g. `http://localhost:5000`) |
| `username` | Registry username |
| `secret` | Password or access token — stored on disk, never returned by the API |
| `repositoryScope` | Repository path prefix to include (e.g. `core-platform/*`, `*` for all) |
| `region` | Cloud region, required for ECR |
| `allowLocalNetwork` | Allow the URL to resolve to a private IP — needed for local development registries |
| `syncStatus` | `Indexed` or `Pending` |
| `lastSyncedAt` | Timestamp of the most recent successful sync |

### Secrets

The secrets section configures how the control plane sources runtime secrets and what global values are injected into every suite run.

| Field | Description |
|-------|-------------|
| `provider` | `none` or `vault`. `aws-secrets-manager` is not resolved yet |
| `vaultAddress` | Vault server URL |
| `vaultNamespace` | Vault namespace |
| `vaultRole` | Not used yet: Vault is reached with the `BABELSUITE_VAULT_TOKEN` or `VAULT_TOKEN` environment variable |
| | A profile's Vault reference can read any path that token can, and any signed-in user can edit profiles: give the token a policy for the paths runs need, and no more |
| `awsRegion` | Not used yet |
| `secretPrefix` | Path prefix for secret lookups (e.g. `kv/platform`) |
| `globalOverrides` | List of key-value pairs injected into every execution as environment variables |

Global override fields:

| Field | Description |
|-------|-------------|
| `key` | Environment variable name |
| `value` | Value to inject |
| `description` | Human-readable note |
| `sensitive` | Mask in logs and the UI when `true` |

### Notifications

The notifications section configures outbound channels used by cron job reports. Changes take effect on the next scheduled run — no server restart required.

#### SMTP

| Field | Description |
|-------|-------------|
| `smtp.host` | SMTP server hostname (e.g. `smtp.sendgrid.net`) |
| `smtp.port` | SMTP port — `587` for STARTTLS, `465` for TLS |
| `smtp.username` | SMTP authentication username |
| `smtp.password` | SMTP password — stored on disk, never returned by the API. Sending an empty password on update preserves the existing value. |
| `smtp.from` | Sender address in the `From:` header (e.g. `BabelSuite <no-reply@example.com>`) |

Configure SMTP from the UI at **Settings → Notifications**, or edit `configuration.yaml` directly. See [Cron Jobs](cron-jobs.md) for how SMTP is used.

### Plugins

Lua plugins extend the suite runtime with custom verification steps that run inside the APISIX sidecar. Plugins are stored in `configuration.yaml` alongside the rest of the platform settings and are available to all suites without any package or image pull.

| Field | Description |
|-------|-------------|
| `name` | Unique identifier — used as the load target in `suite.star` (e.g. `@plugins/spice-sim`) |
| `trigger` | Read-only. Derived from `name` as `/_babelsuite/plugins/<name>/start`; not declared by a plugin package, and ignored if sent. |
| `version` | Semantic version string stored as-is — e.g. `1.0.0`. Not auto-bumped by the API. |
| `kind` | Must be `plugin` |
| `variants` | List of variant names the plugin registers as APISIX Lua extensions |
| `operations` | Optional list of allowed operation names — the suite call must match one |
| `lua` | Full Lua source. Bind-mounted into the sidecar's plugin directory and loaded by name as a native plugin |
| `schema` | Optional CUE schema; step config is validated against it before dispatch |
| `star` | Optional Starlark snippet that re-exports the plugin's call signatures to `suite.star` |
| `deprecated` | When `true`, the plugin is flagged in health checks but still dispatched |

#### Plugin response contract

The Lua plugin's HTTP handler must return a JSON body. BabelSuite reads the following fields:

| Field | Type | Description |
|-------|------|-------------|
| `passed` | bool | Whether the step should be considered successful |
| `findings` | array | List of finding objects, each with `label`, `severity` and `detail` |
| `summary` | string | One-line summary emitted as a log line at the level specified by `level` |
| `level` | string | Log level for the summary line: `info`, `debug`, `warn`, or `error`. Defaults to `info` if omitted. |
| `stderr` | string | Optional raw stderr from the plugin process, shown in the execution log |
| `attributes` | object | Optional string map recorded on the step's OpenTelemetry span, prefixed `runner.plugin.` — see [Plugins](plugins.md#reporting-to-the-trace) |

`findings` is read as an array. An empty one may be sent as either `[]` or `{}`,
because Lua's `cjson` serialises an empty table as an object; both are accepted
as "no findings".

#### APISIX sidecar lifecycle

Each unique (suite, profile) pair gets one long-lived APISIX sidecar container. The sidecar starts the first time the pair is executed and remains up across all subsequent executions of the same combination. Plugin Lua is written to a file and bind-mounted into the sidecar's plugin directory, and the generated `apisix.yaml` names each plugin — the sidecar is recreated automatically when its configuration, plugin code or image changes.

The sidecar runs in standalone mode: `deployment.role: data_plane` with `config_provider: yaml`. No etcd is involved.

## UI Pages

| Route | Description |
|-------|-------------|
| `/settings` | Settings overview |
| `/settings/general` | Platform mode and description |
| `/settings/agents` | Add, edit, and remove execution agents |
| `/settings/registries` | Add, edit, remove, and sync OCI registries |
| `/settings/secrets` | Configure secrets provider and global overrides |
| `/settings/notifications` | Configure SMTP for cron job email reports |
| `/settings/plugins` | Register, edit, and remove Lua plugins |

All settings pages are admin-only.

## File Storage

Platform settings are stored in the file referenced by `PLATFORM_SETTINGS_FILE` (default: `configuration.yaml`). The file is read at request time — writes from the UI take effect immediately without a server restart. File operations are mutex-protected for concurrent safety.
