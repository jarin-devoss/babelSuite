---
title: Suite Authoring Reference
---

# Suite Authoring Reference

[Back to index](index.md)

## Authoring Model

A suite is a filesystem package rooted at one folder under `examples/oci-suites/<suite-id>/`.

At startup, BabelSuite reads:

- `suite.star` for the topology graph
- `README.md` for title and description
- `metadata.yaml` for optional suite labels and tags
- `profiles/*.yaml` for launchable profile options
- `dependencies.yaml` and `dependencies.lock.yaml` for nested suite manifests
- recognized content folders such as `api/`, `mock/`, `tasks/`, `tests/`, and `resources/`; `traffic/` is recognized when present but is no longer required

## Recommended Package Layout

```text
my-suite/
  README.md
  metadata.yaml
  suite.star
  pre-hook.star      # optional readiness gate, runs before suite.star
  dependencies.yaml
  dependencies.lock.yaml
  profiles/
    local.yaml
    staging.yaml
  api/
  mock/
  tasks/
  tests/
  resources/
  traffic/           # only needed for advanced plan files
    certs/
    data/
```

## Recognized Root Files

| File | Required | Purpose |
|------|----------|---------|
| `suite.star` | Yes | Topology entrypoint |
| `pre-hook.star` | No | Readiness gate that runs before `suite.star` |
| `README.md` | No | Title and description |
| `metadata.yaml` | To publish | Who the suite is and where it is published |
| `dependencies.yaml` | No | Nested suite dependency manifest |
| `dependencies.lock.yaml` | No | Resolved dependency lock file |

### metadata.yaml

```yaml
babelsuite: suite/v1
id: plugin-span-demo
title: Plugin Span Demo
repository: localhost:5000/qa/plugin-span-demo
owner: Platform Engineering
version: v1.0.0
tags: [v1.0.0, latest]
description: Two plugin steps that report span attributes from their Lua response.
```

| Key | Meaning |
|---|---|
| `babelsuite` | **Required, and first.** The file's version, `suite/v1` (a module's `module.yaml` starts `module/v1`) |
| `id` | **Required.** The suite's name |
| `repository` | **Required.** Where the suite is published, such as `localhost:5000/team/name` |
| `tags` | **Required.** The tags it is published under |
| `title`, `owner`, `version`, `description` | Shown for the suite in the catalog |
| `labels` | Optional labels, a map of text to text |

The file is read strictly: a file that does not start with `babelsuite: suite/v1`, misses a required key, or carries a key not in the table is an error naming the file.

## Recognized Folders

| Folder | Role | Purpose |
|--------|------|---------|
| `profiles/` | Configuration | Launch profiles and runtime metadata |
| `api/` | Contracts | Schemas and compatibility surface definitions |
| `mock/` | Mocking | Mock metadata, examples, and schema-backed artifacts |
| `services/` | Unused | Accepted in a package but read by nothing — a service is whatever `service.run(image=...)` starts |
| `tasks/` | Operations | One-shot jobs, migrations, and seed scripts |
| `tests/` | Verification | Smoke, regression, browser, and protocol assertions |
| `traffic/` | Performance | Advanced traffic plans and workload definitions (optional) |
| `resources/` | Assets | Passive data, certificates, and large static blobs |

Compatibility folders still load for older suites:

- `scripts/`
- `scenarios/`
- `fixtures/`
- `certs/`

## How `suite.star` Is Parsed

`suite.star` is evaluated by a real Starlark interpreter, so loops, conditionals
and functions all work, and a node is registered whenever a runtime family
function is called:

```python
for region in REGIONS:
    test.run(name="smoke-" + region, file="smoke.py", image="python:3.12", after=[api])
```

Assigning the call to a variable is the normal style — the variable name becomes
the node's default id and is how `after=[...]` refers to it — but the call is
what creates the node.

See [Runtime Library](runtime-library.md#how-the-parser-works) for the detail,
including how `env.get()` reads the active profile.

### `load()` statements

`load()` lines are required at the top of each suite:

```python
load("@babelsuite/runtime", "service", "task", "test", "traffic", "suite")
load("@babelsuite/kafka", "kafka")
```

They are real imports — the bound names are what the file calls, and an
unresolvable module or plugin is an error. The workspace loader also reads the
paths to populate the suite's contracts/module references.

## Canonical Example

```python
load("@babelsuite/postgres", "pg")
load("@babelsuite/runtime", "service", "mock", "task", "test", "traffic", "security")

db       = service.run(image="postgres:16")
stripe   = mock.api(name="stripe-mock", after=[db])
migrate  = task.run(file="migrate.py", image="python:3.12", after=[db])
api      = service.run(image="payments-api:latest", env={"STRIPE_BASE_URL": "http://stripe-mock:9080"}, after=[db, stripe, migrate])
baseline = traffic.baseline(target="http://api:8080", after=[api])
smoke    = test.run(file="go/smoke_test.go", image="golang:1.24", after=[baseline])
```

## Pre-Hook

A suite may ship a `pre-hook.star` next to `suite.star`. When present, its steps run to completion **before any `suite.star` step starts** — use it to verify the environment is ready, or to let a user set up whatever their suite assumes exists.

It is written exactly like `suite.star` and has the same runtime surface:

```python
load("@babelsuite/runtime", "task")

environment_ready = task.run(
    name="environment-ready",
    image="busybox",
    commands=[
        "test -w /tmp || (echo 'workspace is not writable' && exit 1)",
    ],
)
```

Behaviour:

- **No file, no change.** A suite without `pre-hook.star` resolves and runs exactly as before.
- **The gate blocks everything.** Every `suite.star` step that would otherwise start immediately waits on the pre-hook's final steps, so the whole suite is gated transitively.
- **A failed gate skips the suite.** If any pre-hook step fails, the suite steps are reported as skipped rather than run against an environment that was never ready.
- **Steps are namespaced.** Pre-hook step ids are prefixed `pre-hook/`, so they can never collide with a `suite.star` step of the same name.
- **No suite imports.** `suite.run(...)` is rejected inside a pre-hook; it is a readiness gate, not a composition point.
- **Nested suites keep their own gate.** When a suite is imported as a dependency, its pre-hook travels with it and runs before its steps.

Because pre-hook steps are ordinary topology nodes, they stream logs, report status, and appear in the topology view like any other step.

## Recognized Topology Families

| Family | Preferred calls |
|--------|-----------------|
| `service` | `service.run` — starts a container from `image=` (required) and keeps it running |
| `mock` | `mock.api` — a fake API answered from `api/` and `mock/`; no container |
| `task` | `task.run` |
| `test` | `test.run` |
| `traffic` | `traffic.smoke`, `traffic.baseline`, `traffic.stress`, `traffic.spike`, `traffic.soak`, `traffic.scalability`, `traffic.step`, `traffic.wave`, `traffic.staged`, `traffic.constant_throughput`, `traffic.constant_pacing`, `traffic.open_model` |
| `security` | `security.probe`, `security.fuzz`, `security.auth`, `security.flood`, `security.headers`, `security.verbs`, `security.graphql`, `security.cors` |
| `log` | `log.info`, `log.warn`, `log.error`, `log.debug` |
| `suite` | `suite.run` |
| `plugin` | loaded via `load("@plugins/<name>", "<operation>")` — user-registered Lua plugins; `traffic.*` and `security.*` are built-in plugins using the same mechanism — see [Plugins](plugins.md) |


For the full runtime surface and per-family argument reference, see [Runtime Library Reference](runtime-library.md).

## Dependency Ordering

Use `after=[db, api]` to declare which nodes a given node depends on. The resolver builds a DAG from those edges and produces a topologically sorted execution order.

```python
db    = service.run(image="postgres:16")
seed  = task.run(file="seed.sh", image="bash:5.2", after=[db])
api   = service.run(image="payments-api:latest", after=[db, seed])
tests = test.run(file="smoke.py", image="python:3.12", after=[api])
```

You can also define explicit success/failure rules on runnable nodes:

```python
seed = task.run(
    file="seed.sh",
    image="bash:5.2",
    expect_exit=0,
    expect_logs="Task completed successfully",
    fail_on_logs="FATAL ERROR",
)
```

Supported controls:

- `expect_exit=<int>`
- `expect_logs="..."`
- `expect_logs=["...", "..."]`
- `fail_on_logs="..."`
- `fail_on_logs=["...", "..."]`
- `continue_on_failure=True`
- `reset_mocks=[billing_mock]`

For rollback or contingency branches, use `on_failure=[node]`:

```python
primary = task.run(file="deploy.sh", image="bash:5.2")
rollback = task.run(file="rollback.sh", image="bash:5.2", on_failure=[primary])
```

To clear stateful mocks before a verification step, use `reset_mocks=[...]` on the test node:

```python
billing_mock = mock.api()
clean_test = test.run(file="verify_billing.py", image="python:3.12", reset_mocks=[billing_mock], after=[billing_mock])
```

Declare the reports a step leaves behind with `.export()`, one call per file:

```python
smoke = test.run(file="go/smoke_test.go", image="golang:1.24", after=[api]) \
  .export("coverage/*.xml", name="go-coverage", on="always", format="cobertura") \
  .export("reports/junit.xml", name="go-tests", format="junit") \
  .export("logs/crash.dump", name="crash-debug", on="failure")
```

Use `format="junit"` or `"ctrf"` when you want the execution view to show pass/fail counts instead of only a raw export label. Use `format="cobertura"` for coverage reports.

A `junit` or `ctrf` report also decides its step: the step fails when the report is missing, empty, unreadable, lists no tests, or lists failures, even if the test command exited 0. Add `enforce=False` to its `.export()` to show it without gating the step. See [Artifact Exports](runtime-library.md#artifact-exports).

Resolver rules:

- duplicate `after` entries are deduplicated automatically
- every dependency target must exist in the graph
- dependency cycles are rejected
- final order is topologically sorted; nodes at the same level run in source order
- a hard failure stops unrelated branches, but any activated `on_failure=[...]` branch can still run

## File Resolution Rules

- `task.run(file="seed.sh")` resolves to `tasks/seed.sh`
- `task.run(file="db/migrate.py")` resolves to `tasks/db/migrate.py`
- `test.run(file="go/smoke_test.go")` resolves to `tests/go/smoke_test.go`
- `traffic.baseline(plan="checkout.star")` resolves to `traffic/checkout.star` (only when `plan=` is specified)

## Naming Advice

Assignment names become execution event sources, live log sources, and dependency targets in `after=[...]` arrays. For nested suites they also become namespace prefixes such as `payments-module/checkout-smoke`.

Good names:

- `db`
- `payment_gateway`
- `seed_routes`
- `checkout_smoke`

Avoid generic names such as `step1`, `thing`, `main`, or `node`.

## Workspace Metadata Extraction

| Source | Extracted value |
|--------|-----------------|
| `README.md` first non-empty line | Suite title |
| `README.md` second non-empty line | Suite description |
| `profiles/*.yaml` | Launch profile list |
| `load("...")` in `suite.star` | Contracts / module references |

## Sharing Data Between Steps

Every step container in an execution has two injected paths:

| Variable | Scope | Use for |
|----------|-------|---------|
| `BABELSUITE_WORKSPACE_DIR` | Shared across all steps in the same execution | Passing files from one step to the next |
| `BABELSUITE_ARTIFACTS_DIR` | Per step only — harvested after the step exits | Exporting reports, coverage, and logs to the UI |

Writing to `$BABELSUITE_WORKSPACE_DIR` in a `task.run` step makes those files available to any downstream step in the same execution without any `.export()` configuration:

```python
seed = task.run(
    file  = "seed.sh",         # writes $BABELSUITE_WORKSPACE_DIR/seed.json
    image = "bash:5.2",
    after = [db],
)

verify = test.run(
    file  = "verify.py",       # reads $BABELSUITE_WORKSPACE_DIR/seed.json
    image = "python:3.12",
    after = [seed],
)
```

Use `BABELSUITE_ARTIFACTS_DIR` with `.export()` when you want BabelSuite to store and display the file in the execution UI (JUnit reports, coverage, crash dumps). Use `BABELSUITE_WORKSPACE_DIR` when you only need the next step to consume it.

## Profile-Controlled Hardware, Memory and Networking

Hardware requirements (`devices:`), per-step memory ceilings (`memory:`) and network topology (`network.mode:`) are declared in the **profile YAML**, not in `suite.star`. This keeps the suite portable across environments.

```yaml
# perf.yaml
network:
  mode: execution   # containers reach each other by node name

services:
  seed-job:
    devices: ["gpu"]          # GPU attached to this step in perf runs only
  capture:
    devices: ["/dev/video0"]  # USB camera for hardware tests
  model-server:
    memory: 2Gi               # raises this step above the 512 MB default
```

The same `suite.star` runs with no GPU on a laptop (`local.yaml` omits `devices:`) and with GPU on a cluster (`perf.yaml` adds it). See [Profiles](profiles.md) for the full reference.

## Lua Plugins

Registered Lua plugins are loaded with `load("@plugins/<name>", "<operation>")`. Each exported name is a function that creates a topology node backed by the plugin's APISIX handler.

```python
load("@plugins/spice-sim",   "transient", "dc_sweep")
load("@plugins/verilog-sim", "simulate")
load("@plugins/control-sim", "monitor")

spice_mock = mock.api(name="spice-service")

rc_filter = transient(
    name        = "rc-filter-step-response",
    netlist     = "...",
    probe_node  = "2",
    max_rise_ms = 3.0,
    after       = [spice_mock],
)
```

Plugin nodes behave like any other topology node: they accept `after=`, `on_failure=`, `continue_on_failure=`, `expect_logs=` and `fail_on_logs=`, which the engine applies and never sends to the plugin. A plugin step passes when the plugin's reply says `passed`; findings at `warn` level never block it. See the [response contract](plugins.md#plugin-response-contract). The backend dispatches them to the APISIX sidecar at the plugin's registered trigger path and reads the `passed`, `findings`, `summary`, `level`, `stderr` and `attributes` fields from the JSON response.

Plugin variants (e.g. `transient`, `dc_sweep`) correspond to the `operations` list in the plugin definition. If a plugin defines `operations`, a step that requests an unlisted operation is rejected before dispatch.

Plugins must be registered in platform settings before a suite that references them can run. See [Platform Settings — Plugins](platform.md#plugins) for the registration API and field reference.

## Authoring Tips

- keep `suite.star` focused on orchestration instead of large inline data blobs
- put contract files under `api/` and mock definitions under `mock/`
- keep bootstrap logic under `tasks/` instead of baking it into service start commands
- keep verification logic under `tests/`
- keep large static assets under `resources/`
- use profiles for launch-time differences instead of duplicating whole suites
- use `suite.run(ref="...")` for reusing entire subsystems; use modules for smaller building blocks
- use `BABELSUITE_WORKSPACE_DIR` to pass files between steps; use `BABELSUITE_ARTIFACTS_DIR` with `.export()` to surface files in the UI
