// LLM judge plugin config schema.
// Grades a text output against a list of criteria using a model, or checks
// that it is JSON matching a schema (conforms).
//
// The text comes from one of three places, tried in this order: `output`
// inline; the answer of an A2A agent at `agent_url` to `prompt`; or the
// response body of a `target` URL. One of them is required, except for
// compare, which takes output_a and output_b.

output?:   string
target?:   string

// An agent that speaks the A2A protocol (JSON-RPC message/send). The step
// sends it prompt and grades its final answer; a task still running is
// polled with tasks/get until it ends or timeout_ms passes.
agent_url?:     string
agent_api_key?: string
prompt?:        string

// compare grades two candidates instead of one.
output_a?: string
output_b?: string
prefer?:   "a" | "b" | *"a"

// consistency: how many times to re-grade, and the score spread allowed.
rounds?:     int & >=2 | *3
max_spread?: >=0.0 & <=1.0 | *0.0

// conforms: the JSON schema the text must match, as a string. No model is
// called unless criteria are listed too.
output_schema?: string

// Each criterion is answered yes/no independently. The score is the fraction
// answered yes, so criteria should be small and separately checkable.
// Required by every operation but conforms.
criteria?: [...string]

model_url?: string
model:      string | *"gpt-4o-mini"
api_key?:   string

// The API model_url speaks: chat completions ("openai", also Ollama, vLLM and
// most local servers), the Responses API, the Anthropic Messages API, or
// chat completions with Azure's api-key header.
provider?: "openai" | "openai-responses" | "anthropic" | "azure" | *"openai"

// The most tokens (prompt plus completion) the step may spend; a grade that
// would go over it stops and fails. Needs an endpoint that reports usage.
token_budget?: int & >0
// The longest reply each call may produce. Anthropic requires one and gets
// 1024 when this is not set.
max_output_tokens?: int & >0

// Minimum fraction of criteria that must pass, 0.0–1.0.
threshold: >=0.0 & <=1.0 | *1.0

timeout_ms: int & >0 | *30000
severity:   "warn" | "critical" | *"critical"

// Constrain the model's decoding to a JSON object via `response_format`.
// Leave this on: prompt instructions alone do not stop a model wrapping its
// answer in prose or truncating it mid-object. Set false only for an endpoint
// that rejects the field.
structured: bool | *true
