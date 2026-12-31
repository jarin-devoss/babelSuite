---
title: Modules
---

# Modules

Modules are reusable building blocks that your suite imports and calls to set up infrastructure — a Kafka broker, a Postgres cluster, a Redis cache. Think of them like npm packages or Go libraries, but for topology: each module exposes a small set of Starlark helpers that return nodes you can wire into your dependency graph.

There are two distinct things called "modules" in BabelSuite:

| Kind | What it is | Where it lives |
|------|-----------|----------------|
| **Runtime primitives** | Built-in topology nodes (`service`, `task`, `test`, `traffic`, `suite`) | Bundled — always available |
| **OCI module packages** | Reusable Starlark packages published to an OCI registry | `examples/oci-modules/` or any registry |

This page covers OCI module packages. For the built-in runtime primitives, see [Runtime Library](runtime-library.md).

**Modules vs Plugins:** both are loaded with `load()` but solve different problems. Modules spin up infrastructure your services need while they run (a Kafka broker, a Postgres cluster). Plugins run Lua code inside the APISIX sidecar — this includes the built-in `traffic.*` and `security.*` nodes as well as user-registered plugins for custom checks. Modules can load and re-export plugins internally, bundling infrastructure setup and verification helpers in one package. See [Plugins](plugins.md) for details.

---

## How Modules Work

A module is a Starlark package with a public entrypoint (`module.star`) that exports helper functions. You load it with a `load()` statement at the top of your `suite.star`:

```python
load("@babelsuite/kafka",    "kafka", "create_topic")
load("@babelsuite/postgres", "pg",    "connect")
```

The workspace loader resolves the `@babelsuite/kafka` path against your configured registries, pulls the OCI artifact, and makes the exported symbols available in your suite file. The helpers return topology nodes — the same kind that `service.run(...)` or `task.run(...)` return — so you wire them into your graph with `after=[]` like anything else.

---

## Available Modules

| Module path | Package | Status |
|-------------|---------|--------|
| `@babelsuite/runtime` | built-in | Always available — core topology primitives |
| `@babelsuite/kafka` | [`examples/oci-modules/kafka`](https://github.com/jarin-devoss/babelSuite/tree/main/examples/oci-modules/kafka) | Available |
| `@babelsuite/postgres` | [`examples/oci-modules/postgres`](https://github.com/jarin-devoss/babelSuite/tree/main/examples/oci-modules/postgres) | Available |
| `@babelsuite/redis` | [`examples/oci-modules/redis`](https://github.com/jarin-devoss/babelSuite/tree/main/examples/oci-modules/redis) | Available |
| `@babelsuite/mongodb` | [`examples/oci-modules/mongodb`](https://github.com/jarin-devoss/babelSuite/tree/main/examples/oci-modules/mongodb) | Available |
| `@babelsuite/playwright` | [`examples/oci-modules/playwright`](https://github.com/jarin-devoss/babelSuite/tree/main/examples/oci-modules/playwright) | Available |
| `@babelsuite/mock-model` | [`examples/oci-modules/mock-model`](https://github.com/jarin-devoss/babelSuite/tree/main/examples/oci-modules/mock-model) | Available (registry only) |
| `@babelsuite/agent-harness` | [`examples/oci-modules/agent-harness`](https://github.com/jarin-devoss/babelSuite/tree/main/examples/oci-modules/agent-harness) | Available (registry only) |

---

## Kafka Module

**Import path:** `@babelsuite/kafka`  
**Source:** [`examples/oci-modules/kafka`](https://github.com/jarin-devoss/babelSuite/tree/main/examples/oci-modules/kafka)

The Kafka module starts a broker cluster as a topology node and exposes admin helpers for managing topics and consumer group offsets. It wraps the infrastructure concerns so your suite file stays focused on what topics it needs, not how to spin up Kafka.

### Package layout

```
kafka/
  module.star     # public entrypoint — re-exports all symbols
  cluster.star    # broker lifecycle node
  admin.star      # topic and group admin helpers
  usage.star      # runnable examples
  module.yaml     # OCI metadata
  README.md
```

### Exported symbols

| Symbol | Returns | Description |
|--------|---------|-------------|
| `kafka(name, image, port, after, env)` | node | Start a Kafka broker. KRaft mode — no ZooKeeper required. |
| `create_topic(broker, topic, partitions, replication_factor, configs, after)` | node | Create a topic if it doesn't exist. Waits for the broker to be ready before running. |
| `delete_topic(broker, topic, after)` | node | Delete a topic. |
| `set_group_offset(broker, group, topic, offset, partition, after)` | node | Reset a consumer group's offset on a specific partition. |
| `disconnect(broker, after)` | node | Gracefully stop the broker. |

`kafka()` starts one broker in KRaft mode, its own controller. With a single
broker, Kafka's internal topics cannot keep their default three replicas, and
without them no consumer group can commit an offset, so `kafka()` sets:

| Setting | Value |
|---------|-------|
| `KAFKA_OFFSETS_TOPIC_REPLICATION_FACTOR` | `1` |
| `KAFKA_TRANSACTION_STATE_LOG_REPLICATION_FACTOR` | `1` |
| `KAFKA_TRANSACTION_STATE_LOG_MIN_ISR` | `1` |
| `KAFKA_GROUP_INITIAL_REBALANCE_DELAY_MS` | `0` |

Anything passed in `env=` replaces the module's value for that key. The image
defaults to `apache/kafka:3.9.0`; `image=` on `kafka()` and on each admin helper
pins another.


### Example

```python
load("@babelsuite/runtime", "service", "task")
load("@babelsuite/kafka",   "kafka", "create_topic")

broker         = kafka()
orders_topic   = create_topic(broker, "orders",   partitions=3)
payments_topic = create_topic(broker, "payments", partitions=1)

worker = service.run(image="orders-worker:latest", after=[orders_topic, payments_topic])
```

The worker only starts once both topics exist. BabelSuite runs `kafka()`, then the two `create_topic` calls in parallel (they don't depend on each other), then the worker.

---

## Postgres Module

**Import path:** `@babelsuite/postgres`  
**Source:** [`examples/oci-modules/postgres`](https://github.com/jarin-devoss/babelSuite/tree/main/examples/oci-modules/postgres)

The Postgres module starts a cluster node and exposes query helpers that run against it. You use it when a suite needs a real database rather than a mock — migrations, seed data, and tests can all call the same helpers without duplicating connection logic.

### Package layout

```
postgres/
  module.star     # public entrypoint
  cluster.star    # cluster lifecycle node
  query.star      # query execution helpers
  usage.star      # runnable examples
  module.yaml     # OCI metadata
  README.md
```

### Exported symbols

| Symbol | Returns | Description |
|--------|---------|-------------|
| `pg(name, image, database, username, password, port, after, env)` | node | Start a Postgres cluster. The helpers (`connect`, `query`, `insert`, …) use the port, database, user and password given here, read from `db.env`; a `POSTGRES_URL` in a step's env still wins. |
| `connect(db, after)` | node | Probe the cluster with `SELECT 1` until it responds (up to 30 retries). |
| `query(db, sql, name, after)` | node | Execute a raw SQL statement with `psql`. Fails on error. |
| `insert(db, table, values, after)` | node | Insert a single row from a dict of column→value pairs. |
| `select(db, table, columns, where, after)` | node | Run a `SELECT` with an optional `WHERE` clause. |
| `delete(db, table, where, after)` | node | Run a `DELETE` with a `WHERE` clause. |
| `upsert(db, table, values, conflict_columns, after)` | node | `INSERT … ON CONFLICT … DO UPDATE SET`. |

### Example

```python
load("@babelsuite/runtime",  "task", "service")
load("@babelsuite/postgres", "pg", "connect", "insert")

db   = pg()
conn = connect(db)

seed = insert(
    db,
    table="merchants",
    values={"id": "m1", "name": "Acme"},
    after=[conn],
)

app = service.run(image="merchant-api:latest", after=[seed])
```

The app only starts after the seed data is in place. The `pg()` → `connect()` → `insert()` chain runs in strict order; `service.run(...)` waits on the final insert node.

---

## Redis Module

**Import path:** `@babelsuite/redis`  
**Source:** [`examples/oci-modules/redis`](https://github.com/jarin-devoss/babelSuite/tree/main/examples/oci-modules/redis)

The Redis module starts a cache node and exposes key management helpers. Use it for feature flags, session tokens, rate-limit counters, or any workload that needs a seeded in-memory store before the application starts.

### Package layout

```
redis/
  module.star     # public entrypoint — re-exports all symbols
  cluster.star    # cache lifecycle node
  commands.star   # key/db management helpers
  usage.star      # runnable examples
  module.yaml     # OCI metadata
```

### Exported symbols

| Symbol | Returns | Description |
|--------|---------|-------------|
| `redis(name, image, port, password, max_memory, max_memory_policy, persistence, databases, after, env)` | node | Start a Redis cache. The options are given to `redis-server` as arguments (`--port`, `--requirepass`, `--maxmemory`, `--maxmemory-policy`, `--databases`). Set `persistence=True` for AOF + RDB. The helpers read the port and password from `cache.env`. |
| `wait_ready(cache, after)` | node | Poll `PING` until the cache responds with `PONG`. |
| `set_key(cache, key, value, ttl_seconds, after)` | node | `SET key value [EX ttl]`. |
| `set_keys(cache, mapping, ttl_seconds, after)` | node | Set multiple keys from a dict in one task. |
| `delete_key(cache, key, after)` | node | `DEL key`. |
| `flush_db(cache, db, after)` | node | `FLUSHDB` on a specific logical database number. |
| `flush_all(cache, after)` | node | `FLUSHALL` — wipes every database. |

### Example

```python
load("@babelsuite/redis",   "redis", "set_keys", "flush_db", "wait_ready")
load("@babelsuite/runtime", "service")

cache = redis(name="cache", password="s3cr3t", max_memory="512mb")
ready = wait_ready(cache)
flush = flush_db(cache, db=0, after=[ready])

seed = set_keys(
    cache,
    mapping={"checkout_v2": "true", "promo_engine": "true"},
    after=[flush],
)

app = service.run(image="feature-api:latest", env={"REDIS_URL": "redis://:s3cr3t@cache:6379"}, after=[seed])
```

---

## MongoDB Module

**Import path:** `@babelsuite/mongodb`  
**Source:** [`examples/oci-modules/mongodb`](https://github.com/jarin-devoss/babelSuite/tree/main/examples/oci-modules/mongodb)

The MongoDB module starts a cluster node and exposes collection and document helpers. Use it for suites that need a real document store — schema creation, index building, seed data, and migration scripts all run as topology nodes wired with `after=[]`.

### Package layout

```
mongodb/
  module.star       # public entrypoint — re-exports all symbols
  cluster.star      # cluster lifecycle node
  collections.star  # collection, index, and document helpers
  usage.star        # runnable examples
  module.yaml       # OCI metadata
```

### Exported symbols

| Symbol | Returns | Description |
|--------|---------|-------------|
| `mongodb(name, image, port, username, password, replica_set, wired_tiger_cache_gb, after, env)` | node | Start a MongoDB service. `port`, `replica_set` and `wired_tiger_cache_gb` are given to `mongod` as arguments. `username` and `password` go together. With `replica_set`, a `<name>-rs-init` task initiates the set (with credentials, the members authenticate each other with a generated keyfile), and the helpers wait for a primary. The helpers authenticate with the credentials. |
| `create_collection(cluster, db, collection, after)` | node | Create a collection if it doesn't exist. |
| `create_index(cluster, db, collection, keys, unique, after)` | node | Create an index. `keys` is a dict of field→direction (e.g. `{"sku": 1}`). |
| `insert_documents(cluster, db, collection, documents, after)` | node | Insert a list of documents. |
| `drop_collection(cluster, db, collection, after)` | node | Drop a collection and all its documents. |
| `run_script(cluster, db, script_path, after)` | node | Execute a `mongosh` JS script for complex migrations. |

### Example

```python
load("@babelsuite/mongodb", "mongodb", "create_collection", "create_index", "insert_documents")
load("@babelsuite/runtime", "service")

db   = mongodb(name="mongo", username="root", password="secret")
col  = create_collection(cluster=db, db="catalog", collection="products")
idx  = create_index(cluster=db, db="catalog", collection="products", keys={"sku": 1}, unique=True, after=[col])
seed = insert_documents(
    cluster=db, db="catalog", collection="products",
    documents=[{"sku": "SKU-001", "name": "Widget A", "price": 9.99}],
    after=[idx],
)

app = service.run(image="catalog-api:latest", env={"MONGO_URI": "mongodb://root:secret@mongo:27017"}, after=[seed])
```

---

## Playwright Module

**Import path:** `@babelsuite/playwright`  
**Source:** [`examples/oci-modules/playwright`](https://github.com/jarin-devoss/babelSuite/tree/main/examples/oci-modules/playwright)

The Playwright module runs browser tests, accessibility audits, and visual regression checks as topology nodes. Each helper spawns test runs across a configurable matrix of browsers and devices and returns a list of nodes — one per combination — that you wire into the rest of the graph with `after=[]`.

### Package layout

```
playwright/
  module.star   # public entrypoint — re-exports all symbols
  runner.star   # browser test, a11y, and visual diff helpers
  usage.star    # runnable examples
  module.yaml   # OCI metadata
```

### Exported symbols

| Symbol | Returns | Description |
|--------|---------|-------------|
| `browser_test(spec, base_url, browsers, devices, after, env, collect_traces, collect_video, image, playwright_version)` | list of nodes | Run a Playwright spec across a browser × device matrix. Returns one node per combination. Supported browsers: `chromium`, `firefox`, `webkit`. Supported devices: `desktop`, `mobile`, `tablet`. The spec is run by `npx playwright test` with the JUnit reporter (the report is exported), with `@playwright/test` installed at the image's version, so the step needs the npm registry once. A spec is a `@playwright/test` spec: it must `import { test } from "@playwright/test"`. To keep more files, call `.export()` on the returned nodes. |
| `a11y_audit(url, after, wcag_level, fail_on_critical)` | node | WCAG accessibility audit using axe-core. `wcag_level` can be `A`, `AA`, or `AAA`. Exports JUnit and JSON reports. |
| `visual_diff(spec, base_url, browsers, threshold, after)` | list of nodes | Screenshot snapshot comparison. Fails if pixel diff exceeds `threshold` (default `0.01` = 1%). Exports snapshots on every run, diffs on failure only. |

### Example

```python
load("@babelsuite/playwright", "browser_test", "a11y_audit")
load("@babelsuite/runtime",   "service")

ui = service.run(name="storefront-ui", image="storefront-ui:latest")

checkout_nodes = browser_test(
    spec     = "checkout.spec.ts",
    base_url = "http://storefront-ui:3000",
    browsers = ["chromium", "firefox"],
    devices  = ["desktop", "mobile"],
    after    = [ui],
)

a11y_audit(
    url            = "http://storefront-ui:3000/checkout",
    after          = checkout_nodes,
    wcag_level     = "AA",
    fail_on_critical = True,
)
```

`browser_test` returns one node per browser/device combination, so downstream `after=checkout_nodes` waits for the full matrix to finish.

---

## Mock Model Module

**Import path:** `@babelsuite/mock-model`  
**Source:** [`examples/oci-modules/mock-model`](https://github.com/jarin-devoss/babelSuite/tree/main/examples/oci-modules/mock-model)

A fake model server for testing AI applications, agents and the AI plugins
without a real model or an API key. A `mock.api` answers by what a request
says, field by field. A model's request is a whole conversation, so this
server answers by what the *conversation* says: the last user message, the
system prompt, whether a tool result has just come back, which turn it is. It
speaks three APIs, chosen by the request's path, streamed or not as the
request asks:

| Path | API |
|------|-----|
| `/v1/chat/completions` (any path ending so, Azure's included) | OpenAI chat completions |
| `/v1/responses` | OpenAI Responses |
| `/v1/messages` | Anthropic Messages (`/v1/messages/count_tokens` is answered too) |

It also keeps a log of every request, which `expect_model_requests` reads, so
a suite can check what the application under test actually sent to the model.

### Package layout

```
mock-model/
  module.star    # public entrypoint — re-exports all symbols
  model.star     # the helpers, and the checks of rules and expectations
  _server.star   # the Python programs the steps run (private to the module)
  module.yaml    # OCI metadata
```

### Exported symbols

| Symbol | Returns | Description |
|--------|---------|-------------|
| `mock_model(name, rules, port, fallback, after, image)` | node | Starts the server as a `service.run` named `name` (default `mock-model`) and returns a `<name>-ready` step that waits until it answers. Put that step in `after=` of whatever calls the model. With no rule matching, the server answers HTTP 404 naming the last user message, or `fallback` as text when it is set |
| `mock_model_url(model, api, port)` | string | The endpoint for a client: `api` is `chat` (default), `responses` or `anthropic`. `model` is the step `mock_model` returned, or its name |
| `expect_model_requests(model, expect, name, port, after, image)` | node | A test step that reads the request log and checks each expectation. Every expectation is a case in an exported JUnit report |

**Rules.** The first rule whose conditions all hold gives the reply. Every
condition is optional; text compares ignore case, and a list of strings needs
all of them.

| Condition | Holds when |
|-----------|------------|
| `contains` | the last user message contains the text |
| `anywhere` | the system prompt or any message contains it |
| `system` | the system prompt contains it |
| `model`, `api` | the request names this model; it came in on this API (`chat`, `responses`, `anthropic`) |
| `after_tool` | a tool result came back since the model last spoke (`True`), or a result of the named tool |
| `turn` | this is the model's n-th reply in the conversation (`1` = no reply yet) |
| `tool_offered` | the request offers the named tool |
| `stream` | the request asks for a stream (`True`) or not |

`times` limits how often a rule may answer. `reply` holds `text`, or `json`
(any value, sent as its JSON text), and `tool_calls` (each a `name` and
`arguments`, which may be a dict). `status` with `error` answers an HTTP error
instead, `delay_ms` waits first, and `usage` (`input`, `output`) sets the
token counts. Without `usage`, the counts are estimated at four characters to
a token. A misspelled key fails the suite when it loads.

**Expectations** take the same conditions, plus `count` (exactly), `min`,
`max`, `rule` (the index of the rule that answered), `unmatched = True` (no
rule answered), and `label` (the test case's name). An expectation with no
`count`, `min` or `max` wants at least one matching request.

The server also answers `GET /_requests` (the log), `POST /_reset` (clears the
log and the `times` counts), `GET /_rules` and `GET /health`.

### Example

```python
load("@babelsuite/runtime",    "test")
load("@babelsuite/mock-model", "mock_model", "mock_model_url", "expect_model_requests")

model = mock_model(name = "llm", rules = [
    {"contains": "refund", "turn": 1,
     "reply": {"tool_calls": [{"name": "issue_refund", "arguments": {"order_id": 1001}}]}},
    {"after_tool": "issue_refund", "reply": {"text": "Your refund is on its way."}},
])

app_tests = test.run(
    name  = "support-bot-tests",
    image = "support-bot-tests:1.4.0",
    env   = {"OPENAI_BASE_URL": "http://llm:8080/v1"},
    after = [model],
)

sent = expect_model_requests(model = model, after = [app_tests], expect = [
    {"label": "the bot offered the refund tool", "tool_offered": "issue_refund"},
    {"label": "it sent the tool result back", "after_tool": "issue_refund", "count": 1},
    {"label": "no request went unanswered", "unmatched": True, "count": 0},
])
```

The `skill-eval` and `llm-judge` plugins can use it the same way, with
`model_url = mock_model_url(model, api = "anthropic")` and the matching
`provider`. See the
[`ai-agent-loop`](https://github.com/jarin-devoss/babelSuite/tree/main/examples/oci-suites/ai-agent-loop)
example.

---

## Agent Harness Module

**Import path:** `@babelsuite/agent-harness`  
**Source:** [`examples/oci-modules/agent-harness`](https://github.com/jarin-devoss/babelSuite/tree/main/examples/oci-modules/agent-harness)

Runs a real agent harness, Claude Code or the Codex CLI, on one prompt in a
`test.run` step, with your skills installed the way that harness discovers
them. Then it checks the transcript. `skill-eval` tests a skill as a tool
description and a block of instructions. This module tests it inside the
program that will actually load it.

### Package layout

```
agent-harness/
  module.star    # public entrypoint — re-exports all symbols
  harness.star   # claude_code, codex, and how skills are installed
  _check.star    # the transcript check the step runs (private to the module)
  module.yaml    # OCI metadata
```

### Exported symbols

| Symbol | Returns | Description |
|--------|---------|-------------|
| `claude_code(name, prompt, skills, expect_skills, forbid_skills, expect_text, forbid_text, max_turns, model, base_url, api_key, allowed_tools, extra_args, timeout_s, version, image, install, env, after)` | node | Runs `claude -p` with a stream-JSON transcript. Skills go to `~/.claude/skills/<name>/SKILL.md`. `allowed_tools` defaults to `Skill`, `Read`, `Glob`, `Grep`. `base_url` sets `ANTHROPIC_BASE_URL` |
| `codex(name, prompt, skills, ..., base_url, api_key, wire_api, sandbox, extra_args, timeout_s, version, image, install, env, after)` | node | Runs `codex exec --json`. Skills go to `~/.codex/skills/<name>/SKILL.md`. Codex does not read `OPENAI_BASE_URL`, so `base_url` becomes a model provider of its own, speaking `wire_api` (`responses` by default, or `chat`) |

A skill is a dict: `name` (lowercase letters, digits and hyphens),
`description`, `instructions` (the body of `SKILL.md`), and `files`, a dict of
extra files the skill refers to, by path inside its folder. The step checks:

- that the harness finished;
- that every skill in `expect_skills` was loaded and none in `forbid_skills`
  was. A skill counts as loaded when the `Skill` tool was called with its
  name, or when a tool or command touched `skills/<name>/`;
- that the final answer contains every `expect_text` and none of
  `forbid_text` (case is ignored);
- that the run took at most `max_turns` turns.

Each check is a case in an exported JUnit report. The transcript is exported
too, and the step's log names the tools used, the turns and the tokens.

The key comes from the step's environment: `ANTHROPIC_API_KEY`, or
`OPENAI_API_KEY` for Codex, set as a profile secret for the step. `api_key=`
passes a literal, which is meant for a fake model. The harness is installed
from npm on every run (`version`, default `latest`; pin it for repeatable
runs). Pass a prebuilt `image` with `install = False` to skip that.
`timeout_s` (default `600`) stops a harness that cannot reach its model, which
otherwise retries for a long time.

### Example

```python
load("@babelsuite/agent-harness", "claude_code")

refund = claude_code(
    name          = "refund-skill",
    prompt        = "Order 1001 arrived smashed. What happens now?",
    skills        = [{
        "name":         "refund-policy",
        "description":  "How refunds work: when to refund and what to tell the customer.",
        "instructions": "Refunds reach the original card within 5 business days.",
    }],
    expect_skills = ["refund-policy"],
    expect_text   = ["5 business days"],
)
```

Pointed at a `mock-model` server with `base_url` and rules that answer the
harness, the same step runs with no key and no real model. The `harness`
profile of `ai-agent-loop` does that.

---

## Module Metadata

Every OCI module package carries a `module.yaml` file that says who it is and where it is published:

```yaml
babelsuite: module/v1
id: stdlib-kafka
title: "@babelsuite/kafka"
repository: localhost:5000/babelsuite/kafka
provider: BabelSuite
version: 1.2.3
entrypoint: module.star
tags: [1.2.3, 1.2.2, latest]
description: Kafka broker cluster and admin helpers for BabelSuite suite topologies.
pullCommand: load("@babelsuite/kafka", ...)
forkCommand: babelctl fork localhost:5000/babelsuite/kafka:1.2.3 ./stdlib-kafka
```

The first line, `babelsuite: module/v1`, is required, and it is what tells a module's file from a suite's (`babelsuite: suite/v1`). The push script (`scripts/push-to-zot.py`) reads `repository` and `tags` to know where to publish, and refuses a file that does not start with that line. The catalog builds a module's `load(...)` and fork commands from its repository and version itself, so `pullCommand` and `forkCommand` are for people reading the file. A module is *loaded* by a suite, not run, so `pullCommand` is the `load(...)` line a suite writes; `forkCommand` copies the module's files to a local folder.

---

## Writing Your Own Module

A minimal module has two files:

**`module.star`** — re-exports your public helpers:

```python
load("cluster.star", _cluster = "cluster")
load("admin.star",   _create  = "create_topic")

kafka        = _cluster
create_topic = _create
```

**`module.yaml`** — where the module is published:

```yaml
babelsuite: module/v1
id: my-module
title: "@myorg/my-module"
repository: ghcr.io/myorg/my-module
version: 0.1.0
entrypoint: module.star
tags: [0.1.0]
```

Push the directory as an OCI artifact to any compatible registry (Zot, GHCR, ECR), add the registry to your platform settings, and any suite in the workspace can load it with `load("@myorg/my-module", ...)`.

---

## Layer Summary

| Layer | Purpose |
|-------|---------|
| Runtime library | Built-in topology primitives: `service`, `task`, `test`, `log`, `suite` |
| Built-in plugins | `traffic.*` and `security.*` — Lua code (`babelsuite-traffic-cannon`, `babelsuite-attack-scanner`) running inside the APISIX sidecar; no container |
| OCI module | Reusable Starlark helpers for specific infrastructure (Kafka, Postgres, Redis, MongoDB, Playwright, …) |
| User plugin | Custom Lua verification steps registered in `configuration.yaml` — same sidecar dispatch as built-in plugins |
| Suite | Runnable topology — assembles all of the above into a full environment |
| Suite dependency | Larger compositions of multiple suites via `suite.run(ref="...")` |

Modules sit between the runtime library and individual suites. They keep infrastructure setup out of your suite file and make it reusable across many suites without copy-paste.
