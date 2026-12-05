---
title: Mocking Reference
---

# Mocking Reference

[Back to index](index.md)

## Mocking Model

BabelSuite's mock layer combines:

- API surface metadata
- operation metadata
- exchange examples
- fallback behavior
- optional in-memory state transitions

The suite hydration layer also normalizes mock metadata paths and runtime URLs so the UI and runtime can inspect them consistently.

## API Surface Fields

An API surface currently exposes fields such as:

- `id`
- `title`
- `protocol`
- `mockHost`
- `description`
- `operations`

## Operation Fields

Each operation can carry:

- `id`
- `method`
- `name`
- `summary`
- `contractPath`
- `mockPath`
- `mockUrl`
- `curlCommand`
- `dispatcher`
- `mockMetadata`
- `exchanges`

## Mock Metadata Fields

This is what the server returns about each mock. The file that defines it, `mock/<service>/<call>.metadata.yaml`, is described in [Mocking](mocking.md#the-rules-file); there `delayMillis` is `delay`, `parameterConstraints` is `checks` and `fallback` is `otherwise`.

Per-operation mock metadata supports:

- `adapter`
- `dispatcher` (a label echoed in `X-Babelsuite-Dispatcher`; it selects no strategy)
- `dispatcherRules` (a generated description; it is not read)
- `delayMillis`
- `parameterConstraints`
- `fallback`
- `state`
- `metadataPath`
- `resolverUrl`
- `runtimeUrl`

## Parameter Constraints

Each parameter constraint can define:

- `name`
- `source`
- `required`
- `forward`
- `pattern`

## Fallback Modes

Fallback metadata supports:

- static inline fallback bodies
- named example fallbacks
- proxy fallback URLs

Fields include:

- `mode`
- `exampleName`
- `proxyUrl`
- `status`
- `mediaType`
- `body`
- `headers`

## Stateful Mocking

Mock state can define:

- `lookupKeyTemplate`
- `mutationKeyTemplate`
- `defaults`
- `transitions`

Each transition can define:

- `onExample`
- `mutationKeyTemplate`
- `set`
- `delete`
- `increment`

This supports behaviors like create-update-delete flows, sequence state, and request-driven mutations.

## Exchange Example Fields

These are the fields the server returns for an example. In the answers file ([Mocking](mocking.md#the-answers-file)) the same things are written as `dispatch` (the `when` conditions), `requestSchema` and `responseSchema`.

Each exchange example can include:

- `name`
- `sourceArtifact`
- `when`
- `requestHeaders`
- `requestBody`
- `responseStatus`
- `responseMediaType`
- `responseHeaders`
- `responseBody`

Each `when` condition can define:

- `from`
- `param`
- `value`

## gRPC Mocks

A gRPC mock is a rules file with `speaks: grpc` and `contract: api/proto/<file>.proto#<Rpc>`. The rpc is written exactly as the `.proto` spells it. A `contract` without `#<Rpc>`, or naming an rpc the proto does not declare, is a problem the mock step reports, naming the rules file and the proto.

The answers file's `responseSchema.body` is the rpc's response message in protobuf's JSON form: field names as a client sees them (`routeId` for a field written `route_id`), and **every field must be one of the message's**. A field the message lacks is an error naming it when the mock answers, not an empty field.

A `.proto` keeps its fields `lower_snake_case` and lives in `api/proto/`.

## Protocol Endpoints

The backend currently exposes mock routes for:

- `GET /mocks/rest/...`
- `POST /mocks/grpc/{suiteId}/{surfaceId}/{operationId}`
- `POST /mocks/async/{suiteId}/{surfaceId}/{operationId}`
- `GET /mocks/ws/{suiteId}/{surfaceId}/{operationId}`

All of them require the gateway's token (`401` otherwise), and are meant to be called by a suite's gateway rather than directly. gRPC clients are served by the control plane's gRPC front end, which the gateway forwards to.

There is also an internal resolver path rooted under:

- `/internal/mock-data/`

## Defaulting During Hydration

During suite hydration:

- missing mock adapters are derived from protocol
- missing dispatchers are defaulted
- metadata paths are inferred from `mockPath`
- resolver URLs are generated
- runtime URLs are generated
- schema-backed mock references are normalized

## Response Body Annotations

CUE exchange files support three annotations that make response bodies dynamic at serve time. Instead of returning the same hardcoded ID or timestamp on every request, the mock engine generates a fresh value each time.

A list in an example's body is returned as written, every item in order, so an
example can answer with three products or eight samples:

```cue
body: {
    times:    [0.0, 0.0005, 0.001, 0.0022]
    products: [{sku: "sku_1001"}, {sku: "sku_2024"}]
}
```

An annotation inside a list item applies to that item.

---

### `@gen` — generate a value

Attach `@gen` to any `string` field to have the mock engine produce a value at serve time.

```cue
body: {
  returnId: string @gen(kind="int", prefix="ret_", min=1001, max=9999)
  traceId:  string @gen(kind="uuid")
  servedAt: string @gen(kind="timestamp")
}
```

| Parameter | Description |
|-----------|-------------|
| `kind` | What to generate — `uuid`, `timestamp`, `int`, `string`, `pick` or `boolean` |
| `prefix` | String prepended to the generated value (e.g. `"ret_"` → `"ret_4821"`) |
| `min` | Minimum value for `kind="int"` |
| `max` | Maximum value for `kind="int"` |
| `suffix` | String appended to the generated value |
| `length` | Length of a `kind="string"` value (12 when missing) |
| `layout` | Time layout of a `kind="timestamp"` value (RFC 3339 when missing) |
| `options` | The values `kind="pick"` chooses from |

**Supported kinds:**

| Kind | Output example |
|------|---------------|
| `uuid` | `"a3f1c2d4-..."` |
| `timestamp` | `"2026-05-23T08:14:00Z"` |
| `int` | `"4821"` (with optional `prefix`, `min`, `max`) |
| `string` | Random alphanumeric string |
| `pick` | One of `options`, chosen at random |
| `boolean` | `true` or `false` |

**Example — REST response with generated IDs:**

```cue
responseSchema: {
  status: "201"
  mediaType: "application/json"
  body: {
    status:    "approved"
    returnId:  string @gen(kind="int", prefix="ret_", min=1001, max=9999)
    traceId:   string @gen(kind="uuid")
    servedAt:  string @gen(kind="timestamp")
  }
}
```

---

### `@resolve` — read a value from request context

Attach `@resolve` to pull a value from the incoming request or from in-memory mock state at serve time.

```cue
body: {
  previousAttempts: string @resolve(path="state.count")
  profile:          string @resolve(path="request.headers.x-suite-profile", fallback="local.yaml")
}
```

| Parameter | Description |
|-----------|-------------|
| `path` | Dot-separated path into `request` or `state` |
| `fallback` | Value to use when the path resolves to nothing |

**Supported path roots:**

| Root | Description |
|------|-------------|
| `request.headers.<name>` | Value of an incoming request header |
| `request.body.<field>` | Field from the request body |
| `state.<key>` | Value from the operation's in-memory state store |

---

### `@compose` — build a string from mixed static and generated parts

Use `@compose` when the response body is a single string (e.g. XML, plain text) that needs generated values embedded at specific positions.

```cue
body: string @compose(
  "<Response><Id>",
  gen(kind="int", prefix="clm_", min=1001, max=9999),
  "</Id><TraceId>",
  gen(kind="uuid"),
  "</TraceId><ServedAt>",
  gen(kind="timestamp"),
  "</ServedAt></Response>"
)
```

Each argument is either a literal string or a `gen(...)` / `resolve(...)` call. The mock engine concatenates them left to right.

**Example — SOAP response with dynamic claim ID and timestamp:**

```cue
responseSchema: {
  status: "200"
  mediaType: "text/xml; charset=utf-8"
  body: string @compose(
    "<?xml version=\"1.0\"?><Envelope><Body><SubmitClaimResponse>",
    "<ClaimId>clm_", gen(kind="int", min=1001, max=9999), "</ClaimId>",
    "<TraceId>",     gen(kind="uuid"),                    "</TraceId>",
    "<ServedAt>",    gen(kind="timestamp"),               "</ServedAt>",
    "</SubmitClaimResponse></Body></Envelope>"
  )
}
```

---

## Authoring Guidance

- Keep contracts in `api/` and mock artifacts in `mock/`.
- Prefer named exchange examples over giant inline bodies in `suite.star`.
- Use fallback behavior intentionally so the mock surface degrades predictably.
- Use state transitions only when the suite really needs request-driven stateful behavior.
