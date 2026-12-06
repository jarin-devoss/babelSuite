---
title: Mocking
---

# Mocking

[Back to index](index.md)

## What The Mocking Layer Does

BabelSuite's mocking service resolves suite-defined API surfaces and returns mock responses for REST, gRPC, and async operations.

For each incoming mock request, the service locates:

1. the target suite and API surface
2. the matching operation
3. the best-matching example or schema-backed example

## Mock Endpoints

| Endpoint | Purpose |
|----------|---------|
| `GET /mocks/rest/...` | REST mock handler |
| `POST /mocks/grpc/{suiteId}/{surfaceId}/{operationId}` | gRPC mock handler (the HTTP form; gRPC clients are served by the gRPC front end) |
| `POST /mocks/async/{suiteId}/{surfaceId}/{operationId}` | Async mock handler, which the TCP and UDP plugins and the publisher call |
| `GET /mocks/ws/{suiteId}/{surfaceId}/{operationId}` | WebSocket mock handler |
| `/internal/mock-data/` | Internal metadata resolver |

These are the gateway's back end, not an address for a test to call: every one answers `401` unless the request carries the gateway's token. Call the suite's gateway (`BABELSUITE_GATEWAY_URL`, or a mock by its node's name); see [Mock Traffic](architecture.md#mock-traffic) for how each protocol is served.

## Reaching A Mock By Name

A step reaches a mock by the name of its node: `mock.api(name="stripe-mock")`
answers at `http://stripe-mock:9080`. The gateway answers to the host each
surface declares (the `servers` URL of its contract) and to the name of every
mock node of the suite, so any of those names reaches the suite's mocks.

When several surfaces serve the same path, the name decides. A mock node named
like one surface's own host reaches only that surface. In `electronics-lab` the
SPICE, Verilog and control simulators all serve `POST /simulate`; their nodes are
called `spice-service`, `verilog-service` and `control-service`, the hosts their
contracts declare, so each name reaches its own simulator and not whichever was
registered first.

A suite imported with `suite.run` has its mocks on the same gateway, on their
own hosts; see [Dependencies](dependencies.md#mocks-of-an-imported-suite).

## The Rules File

Each mocked call has a rules file, `mock/<service>/<call>.metadata.yaml`, next to the file that holds its answers:

```yaml
# How one mocked call answers. The answers are in create-return.cue.
babelsuite: mock/v1
call: create-return            # its operationId in the contract
contract: api/openapi/returns.yaml   # the file under api/ that defines it
service: returns-api           # the mock service it belongs to
speaks: rest                   # rest, soap, grpc or async
answers: create-return.cue     # the answers, next to this file
runtimeUrl: /mocks/rest/returns-control-plane/returns-api/returns?scenario=approved
delay: 120ms
checks:                        # what a request must have
  - query: scenario
    required: true
    pattern: ^(approved|manual-review)$
  - header: x-suite-profile
    forward: true
otherwise:                     # when no answer matches
  mode: static
  status: '422'
  mediaType: application/json
  body: '{"code": "UNKNOWN_RETURN_SCENARIO"}'
state:
  mutationKeyTemplate: "return:{{ response.body.returnId }}"
  defaults:
    status: created
  transitions:
    - onExample: approved-standard
      set:
        status: approved
```

| Key | Meaning |
|---|---|
| `babelsuite` | **Required, and first.** The file's version, `mock/v1` |
| `call` | **Required.** The operation's name in its contract: an OpenAPI `operationId`, matched exactly |
| `contract` | **Required.** The file under `api/` that defines the call, so a mock is matched to that file and no other. For a `.proto` it names the rpc exactly as the proto spells it, `api/proto/fleet_control.proto#AssignRoute`; for a `.wsdl`, the service, `api/wsdl/claims.wsdl#claimsService`. The rpc is never derived from `call`: a proto that renames an rpc stops its mock with an error naming both files |
| `service` | **Required.** The mock service the call belongs to |
| `speaks` | The protocol adapter: `rest`, `soap` (a SOAP call is an HTTP POST with an XML body, answered on the same route), `grpc` or `async`. It follows the contract: a `.wsdl` is `soap`, a `.proto` is `grpc`, an OpenAPI file is `rest`. Taken from the service's protocol when missing |
| `answers` | The file of answers, a bare file name in the same folder |
| `runtimeUrl` | The address the call is answered at |
| `delay` | Simulated latency, such as `120ms` or `2s` |
| `checks` | What a request must have. Each names one field, as `query:`, `header:` or `path:`, and may add `required`, `forward` and `pattern` |
| `otherwise` | What to return when no example matches: `mode`, `exampleName`, `proxyUrl`, `status`, `mediaType`, `body`, `headers` (a list of `name` and `value`) |
| `state` | Stateful behavior: `lookupKeyTemplate`, `mutationKeyTemplate`, `defaults` and `transitions` (`onExample`, `mutationKeyTemplate`, `set`, `delete`, `increment`) |

The file is read strictly. A file that does not start with `babelsuite: mock/v1`, that lacks `call` or `service`, or that carries a key not in the table is an error naming the file, not a mock that quietly goes missing. The suite's own folder names its suite, and the server fills in the file's path and the engine's internal resolver address, so neither is written in the file; the suite page still shows them.

The `dispatcher` an operation echoes in `X-Babelsuite-Dispatcher` (`apisix` unless set) selects nothing: the answer is chosen by the examples' `dispatch:` conditions, then `otherwise`. There are no `script`, `sequence` or `random` strategies; use `state` for an answer that changes from call to call.

For the complete field reference of what the server returns about a mock, see [Mocking Reference](mocking-reference.md).

## The Answers File

`mock/<service>/<call>.cue` holds a mock's answers. It is CUE, written the way `cue fmt` writes it (a test keeps every shipped file that way), so it keeps `@gen`, `@compose`, `@template` and `@resolve`, which are CUE attributes. Its `examples` are named; each says when it answers and what it answers with:

```cue
examples: {
	rain: {
		dispatch: [{
			from:  "query"
			param: "city"
			value: "london"
		}]
		requestSchema: {}
		responseSchema: {
			status:    "200"
			mediaType: "application/json"
			body: forecast: "rain"
		}
	}
}
```

- `dispatch` — which request this example answers: a list of `from` (`query`, `header`, `path` or `body`), `param` and `value`
- `requestSchema` — what a request is expected to look like: `headers` and `body`
  - The `headers` an example lists are a **sample** of what a request looks like. A request without them is still answered. To require a header, use `checks:` in the rules file (`header: x-suite-profile`, `required: true`), which answers a `400` naming it; to choose the example by a header, use `dispatch` with `from: "header"`.
  - A body field a call must have is written as CUE writes a required field, `returnId!: string`; a request without it is refused with a `400` naming the field. A field with a value (`reason: "damaged"`) is an example of what a request looks like, not a requirement, and an optional field (`note?: string`) is left out. The answers file is CUE only: a JSON file is read as CUE, not as a JSON Schema.
- `responseSchema` — the answer: `status`, `mediaType`, `headers` and `body`

The file holds only `examples`. What the call is (its contract, protocol, address) is in its rules file, once; a test refuses an answers file that repeats it.

## Fallback Modes

When no example matches the incoming request, `otherwise` in the [rules file](#the-rules-file) controls the response (the server's JSON calls it `fallback`):

| Mode | Behavior |
|------|---------|
| `static` | Return an inline body defined in the rules file |
| `example` | Return a named example from the operation's exchange list |
| `proxy` | Forward the request to an upstream URL |

This keeps a suite useful even when the exact request scenario isn't covered by an example.

## Stateful Mocking

Operations can declare state rules to enable request-driven in-memory mutations:

```yaml
state:
  lookupKeyTemplate: "order-{orderId}"
  mutationKeyTemplate: "order-{orderId}"
  defaults:
    status: pending
  transitions:
    - onExample: confirm-order
      set:
        status: confirmed
    - onExample: cancel-order
      set:
        status: cancelled
```

This supports create-update-delete flows, sequence state, and other stateful patterns without a real database.

### Whose state a request uses

State is kept **per run**. Two runs of the same suite, even on the same profile and at the same time, each start from the mock's `defaults`: one run's requests never change what the other sees, and `reset_mocks=` in one run clears only that run's state. A run's state is dropped when the run ends.

The mock engine learns which run a request belongs to in one of two ways:

- **The request goes through the suite's gateway.** On Docker the sidecar joins the run's network, so a step calls `$BABELSUITE_GATEWAY_URL` (or `http://<suite>.mock.internal:9080`) and the gateway tells the engine which network the request arrived on. Nothing in the suite has to change.
- **The request names its run**, with `X-Babelsuite-Execution: $BABELSUITE_EXECUTION_ID`, for a caller that reaches the engine directly.

A request that does neither (a call from the host, a run on a Kubernetes or remote-agent backend, a header naming a run that does not exist) uses the state **shared by every run of the suite**, as before. The response says which it used:

| `X-Babelsuite-State-Scope` | Meaning |
|---|---|
| `execution` | this run's own state |
| `suite` | the state shared by every run of the suite; concurrent runs can see each other's changes |

The header is absent when the operation keeps no state. `reset_mocks=` in a run with no scope of its own clears the shared state.

## Where Mock Data Lives In A Suite

```text
my-suite/
  api/
    openapi/   # OpenAPI contracts (*.yaml)
    proto/     # Protobuf contracts (*.proto), fields in lower_snake_case
    wsdl/      # SOAP contracts (*.wsdl)
  mock/
    <service>/
      <call>.metadata.yaml   # the rules file
      <call>.cue             # the answers
```

A mock's files are named after its operation, which the contract defines by exactly that name: an OpenAPI `operationId`, a `.proto` rpc, or a `.wsdl` service. Nothing else lives under `mock/`, and every `.proto` in `api/` is the contract of a gRPC mock.

The suite hydration layer normalizes metadata paths and generates resolver and runtime URLs so the UI and runtime can reference them consistently.

!!! tip "Authoring guidance"
    - Keep large mock definitions in `mock/` rather than inline in `suite.star`.
    - Use named exchange examples instead of giant inline response bodies.
    - Define fallback behavior explicitly so the mock surface degrades predictably.
    - Use state transitions only when the suite genuinely needs request-driven stateful behavior.

## Related Pages

- [Mocking Reference](mocking-reference.md) — complete field reference for surfaces, operations, state, exchanges, and parameters
- [Suites](suites.md) — suite structure and how mocks fit into the topology
- [Suite Authoring Reference](suite-authoring.md) — mock folder layout and authoring patterns
