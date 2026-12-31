// Skill evaluation plugin config schema.
// Tests an AI agent's skills against a model endpoint: does it pick the right
// skill (trigger, monitor), pick it every time (consistency), call it with the
// right arguments (arguments), call several in the right order (sequence),
// answer in time (latency), answer well when following it (outcome), answer
// better than it does without it (uplift), finish a whole multi-turn task
// (trajectory), and answer in a JSON schema a program can parse (structured).
//
// plugin.star flattens the suite's skill and case dicts into the parallel
// lists below; entry i of every skill_* list describes the same skill, and
// entry i of every case_* list the same case.

model_url: string
model:     string | *"gpt-4o-mini"
api_key?:  string

// The API model_url speaks. "openai" is chat completions, which Ollama, vLLM
// and most local servers also serve; "openai-responses" is the Responses API;
// "anthropic" is the Messages API; "azure" is chat completions with Azure's
// api-key header (put the deployment and api-version in model_url).
provider?: "openai" | "openai-responses" | "anthropic" | "azure" | *"openai"

// Optional system prompt placed before every case. For outcome it is followed
// by the expected skill's instructions.
system?: string

// Skill names are sent as tool names, which endpoints restrict to this shape.
// The list may be empty when mcp_url supplies the tools, and for structured.
skill_names:        [...=~"^[A-Za-z0-9_-]{1,64}$"]
skill_descriptions: [...string]
skill_instructions: [...string]
// JSON schema of each skill's arguments, as a string. Empty means no arguments.
skill_parameters:   [...string]

case_prompts: [string, ...string]
// The skill a case should trigger; null means the model should call none.
case_expects: [...(string | null)]
// Expected arguments per case as [key, value] pairs. Objects match on the
// listed keys only; numbers compare by value. For structured, the expected
// values of the answer's top-level keys.
case_args:     [...[...[string, _]]]
// Criteria the answer must meet, graded yes/no by the judge model.
case_criteria: [...[...string]]
// sequence and trajectory: every skill the model should call, in order. Empty
// means the case's expect alone, or no call at all.
case_sequences?: [...[...string]]
// trajectory: what each tool returns when the agent calls it, as
// [tool name, result text] pairs.
case_results?: [...[...[string, string]]]
// trajectory: tools the agent must never call in this case.
case_forbids?: [...[...string]]
// structured: the JSON schema each case's answer must match, as a string.
// Empty falls back to output_schema.
case_schemas?: [...string]
// sequence and trajectory. "exact" wants those calls and nothing else;
// "in_order" allows other calls around and between them.
sequence_match?: "exact" | "in_order" | *"exact"

// arguments and trajectory: also check each call against the skill's
// parameter schema — required keys, types, enums, nested objects and arrays.
check_schema?: bool | *true

// uplift only: how many more criteria the answer must meet with the skill's
// instructions loaded than without them.
min_gain?: int & >=0 | *1

// consistency only: how many times each case is asked, and how hot.
samples?:     int & >=1 | *5
temperature?: number & >=0 & <=2 | *0.7

// latency only: the longest a single answer may take.
max_latency_ms?: int & >0 | *5000

// trajectory only: how many model replies one case may take before it counts
// as stuck in a loop.
max_turns?: int & >=1 | *6

// structured only: the JSON schema of the answer (a string), and whether to ask
// the endpoint to enforce it while decoding. The answer is checked either way.
output_schema?: string
strict?:        bool | *false

// Tools from an MCP server (Streamable HTTP), offered beside the skills. For
// trajectory their calls run on that server. mcp_tools is an allow-list.
mcp_url?:     string
mcp_api_key?: string
mcp_tools?:   [...string]

// outcome, uplift, and any operation with criteria. Each defaults to its
// agent counterpart.
judge_url?:      string
judge_model?:    string
judge_api_key?:  string
judge_provider?: "openai" | "openai-responses" | "anthropic" | "azure"

// The most tokens (prompt plus completion, agent plus judge) the step may
// spend. When it runs out the step stops, and the cases it did not reach
// count as failed. Needs an endpoint that reports usage.
token_budget?: int & >0
// The longest reply each call may produce. Anthropic requires one and gets
// 1024 when this is not set.
max_output_tokens?: int & >0

// Minimum fraction of cases that must pass, 0.0–1.0.
threshold: >=0.0 & <=1.0 | *1.0

timeout_ms: int & >0 | *30000
severity:   "warn" | "critical" | *"critical"

// Constrain the judge's decoding to a JSON object. Set false only for an
// endpoint that rejects the field.
structured: bool | *true
