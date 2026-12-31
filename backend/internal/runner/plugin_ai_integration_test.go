//go:build integration

package runner

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// ---- skill-eval and llm-judge ----------------------------------------------
//
// Stub model servers speak each API the plugins support, so the request each
// plugin builds and the reply it reads are both exercised in the real sidecar.

func readJSON(t *testing.T, r *http.Request) map[string]any {
	t.Helper()
	data, _ := io.ReadAll(r.Body)
	var body map[string]any
	if err := json.Unmarshal(data, &body); err != nil {
		t.Errorf("request body is not JSON: %v: %s", err, data)
	}
	return body
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}

func messagesOf(body map[string]any) []map[string]any {
	var out []map[string]any
	list, _ := body["messages"].([]any)
	for _, m := range list {
		if mm, ok := m.(map[string]any); ok {
			out = append(out, mm)
		}
	}
	return out
}

func isJudgeCall(body map[string]any) bool {
	for _, m := range messagesOf(body) {
		if s, _ := m["content"].(string); strings.Contains(s, "You grade text against criteria") {
			return true
		}
	}
	s, _ := body["system"].(string)
	instructions, _ := body["instructions"].(string)
	return strings.Contains(s, "You grade text") || strings.Contains(instructions, "You grade text")
}

// chatToolCall is a chat-completions reply that calls one tool.
func chatToolCall(id, name, args string, tokens int) map[string]any {
	return map[string]any{
		"choices": []any{map[string]any{"message": map[string]any{
			"role": "assistant", "content": nil,
			"tool_calls": []any{map[string]any{"id": id, "type": "function",
				"function": map[string]any{"name": name, "arguments": args}}},
		}}},
		"usage": map[string]any{"prompt_tokens": tokens, "completion_tokens": 10},
	}
}

func chatText(text string, tokens int) map[string]any {
	return map[string]any{
		"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": text}}},
		"usage":   map[string]any{"prompt_tokens": tokens, "completion_tokens": 5},
	}
}

const allYes = `{"verdicts":[{"criterion":"confirms the refund","verdict":"yes","reason":"it does"}]}`

func refundSkills() map[string]any {
	return map[string]any{
		"skill_names":        []any{"issue_refund", "lookup_order"},
		"skill_descriptions": []any{"Refund a damaged order.", "Look an order up."},
		"skill_instructions": []any{"", ""},
		"skill_parameters": []any{
			`{"type":"object","properties":{"order_id":{"type":"integer"}},"required":["order_id"]}`,
			`{"type":"object","properties":{"order_id":{"type":"integer"}},"required":["order_id"]}`,
		},
	}
}

func merge(maps ...map[string]any) map[string]any {
	out := map[string]any{}
	for _, m := range maps {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

func TestIntegrationPluginSkillEvalTrajectoryRunsTheWholeLoop(t *testing.T) {
	var sawResult atomic.Bool
	model := stub(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := readJSON(t, r)
		if isJudgeCall(body) {
			writeJSON(w, chatText(allYes, 20))
			return
		}
		msgs := messagesOf(body)
		last := msgs[len(msgs)-1]
		if last["role"] == "tool" {
			if last["tool_call_id"] == "c1" && last["content"] == "refund queued" {
				sawResult.Store(true)
			}
			writeJSON(w, chatText("Your refund for order 1001 is queued.", 40))
			return
		}
		writeJSON(w, chatToolCall("c1", "issue_refund", `{"order_id":1001}`, 30))
	}))

	run := runPlugin(t, "skill-eval", "trajectory", merge(refundSkills(), map[string]any{
		"model_url":      model + "/v1/chat/completions",
		"case_prompts":   []any{"Order 1001 arrived smashed."},
		"case_expects":   []any{"issue_refund"},
		"case_args":      []any{[]any{[]any{"order_id", 1001}}},
		"case_criteria":  []any{[]any{"confirms the refund"}},
		"case_sequences": []any{[]any{}},
		"case_results":   []any{[]any{[]any{"issue_refund", "refund queued"}}},
		"case_forbids":   []any{[]any{"lookup_order"}},
		"threshold":      1.0, "timeout_ms": 10000, "severity": "critical", "structured": true,
	}))
	if !run.Passed() {
		t.Fatalf("trajectory should pass: %v\n%s", run.Err, strings.Join(run.Log.texts(), "\n"))
	}
	if !sawResult.Load() {
		t.Error("the canned tool result never reached the model as a tool message")
	}
}

func TestIntegrationPluginSkillEvalTrajectoryCatchesForbiddenCallsAndLoops(t *testing.T) {
	model := stub(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, chatToolCall("", "lookup_order", `{"order_id":"1001"}`, 30))
	}))
	run := runPlugin(t, "skill-eval", "trajectory", merge(refundSkills(), map[string]any{
		"model_url":     model + "/v1/chat/completions",
		"case_prompts":  []any{"Refund order 1001."},
		"case_expects":  []any{"issue_refund"},
		"case_args":     []any{[]any{}},
		"case_criteria": []any{[]any{}},
		"case_forbids":  []any{[]any{"lookup_order"}},
		"max_turns":     3,
		"threshold":     1.0, "timeout_ms": 10000, "severity": "critical", "structured": true,
	}))
	if run.Passed() {
		t.Fatal("an agent stuck calling a forbidden tool must fail")
	}
	for _, label := range []string{"skill.loop_limit", "skill.forbidden_call", "skill.missed", "skill.schema_violation"} {
		if !run.HasFinding(label, "") {
			t.Errorf("missing finding %s; got %v", label, run.Findings())
		}
	}
}

func TestIntegrationPluginSkillEvalSpeaksAnthropicMessages(t *testing.T) {
	var headersOK atomic.Bool
	model := stub(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := readJSON(t, r)
		tools, _ := body["tools"].([]any)
		first, _ := tools[0].(map[string]any)
		headersOK.Store(r.URL.Path == "/v1/messages" && r.Header.Get("x-api-key") == "k" &&
			r.Header.Get("anthropic-version") != "" && body["max_tokens"] != nil && first["input_schema"] != nil)
		writeJSON(w, map[string]any{
			"content": []any{map[string]any{"type": "tool_use", "id": "t1", "name": "issue_refund",
				"input": map[string]any{"order_id": 1001}}},
			"usage": map[string]any{"input_tokens": 12, "output_tokens": 8},
		})
	}))
	run := runPlugin(t, "skill-eval", "trigger", merge(refundSkills(), map[string]any{
		"model_url": model + "/v1/messages", "provider": "anthropic", "api_key": "k",
		"case_prompts": []any{"Order 1001 arrived smashed."}, "case_expects": []any{"issue_refund"},
		"case_args": []any{[]any{}}, "case_criteria": []any{[]any{}},
		"threshold": 1.0, "timeout_ms": 10000, "severity": "critical", "structured": true,
	}))
	if !run.Passed() {
		t.Fatalf("trigger over the Messages API should pass: %v\n%s", run.Err, strings.Join(run.Log.texts(), "\n"))
	}
	if !headersOK.Load() {
		t.Error("the request was not in Messages API form (path, x-api-key, anthropic-version, max_tokens, input_schema)")
	}
}

func TestIntegrationPluginSkillEvalStopsAtTheTokenBudget(t *testing.T) {
	var calls atomic.Int64
	model := stub(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		writeJSON(w, chatToolCall("c", "issue_refund", `{"order_id":1}`, 600))
	}))
	run := runPlugin(t, "skill-eval", "trigger", merge(refundSkills(), map[string]any{
		"model_url":    model + "/v1/chat/completions",
		"case_prompts": []any{"refund 1", "refund 2", "refund 3"}, "case_expects": []any{"issue_refund", "issue_refund", "issue_refund"},
		"case_args": []any{[]any{}, []any{}, []any{}}, "case_criteria": []any{[]any{}, []any{}, []any{}},
		"token_budget": 1000,
		"threshold":    0.5, "timeout_ms": 10000, "severity": "critical", "structured": true,
	}))
	if run.Passed() {
		t.Fatal("a step over its token budget must fail")
	}
	if !run.HasFinding("skill.over_budget", "") {
		t.Errorf("missing skill.over_budget; got %v", run.Findings())
	}
	if n := calls.Load(); n != 2 {
		t.Errorf("the model was called %d times; the budget should stop it after 2", n)
	}
}

func TestIntegrationPluginSkillEvalStructuredOverResponses(t *testing.T) {
	var formatOK atomic.Bool
	model := stub(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := readJSON(t, r)
		text, _ := body["text"].(map[string]any)
		format, _ := text["format"].(map[string]any)
		formatOK.Store(r.URL.Path == "/v1/responses" && format["type"] == "json_schema" && format["strict"] == true)
		writeJSON(w, map[string]any{
			"output": []any{map[string]any{"type": "message", "content": []any{
				map[string]any{"type": "output_text", "text": `{"sku":"A1","qty":"two"}`}}}},
			"usage": map[string]any{"input_tokens": 9, "output_tokens": 7},
		})
	}))
	run := runPlugin(t, "skill-eval", "structured", map[string]any{
		"model_url": model + "/v1/responses", "provider": "openai-responses", "strict": true,
		"skill_names": []any{}, "skill_descriptions": []any{}, "skill_instructions": []any{}, "skill_parameters": []any{},
		"output_schema": `{"type":"object","properties":{"sku":{"type":"string"},"qty":{"type":"integer","minimum":1}},"required":["sku","qty","note"],"additionalProperties":false}`,
		"case_prompts":  []any{"Order two of A1, as JSON."}, "case_expects": []any{nil},
		"case_args": []any{[]any{[]any{"sku", "A1"}}}, "case_criteria": []any{[]any{}},
		"threshold": 1.0, "timeout_ms": 10000, "severity": "critical", "structured": true,
	})
	if run.Passed() {
		t.Fatal("an answer that breaks its schema must fail")
	}
	findings := strings.Join(run.Findings(), "\n")
	for _, want := range []string{"note is required but missing", "qty should be integer"} {
		if !strings.Contains(findings, want) {
			t.Errorf("findings do not say %q:\n%s", want, findings)
		}
	}
	if !formatOK.Load() {
		t.Error("the request did not ask the Responses API for a strict json_schema format")
	}
}

// mcpStub is a Streamable HTTP MCP server with one tool. It issues a session
// id at initialize, answers tools/list as an event stream, and records the
// tools/call it receives.
func mcpStub(t *testing.T, called *atomic.Value) string {
	return stub(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		msg := readJSON(t, r)
		method, _ := msg["method"].(string)
		id := msg["id"]
		if method != "initialize" && r.Header.Get("Mcp-Session-Id") != "s-1" {
			http.Error(w, "missing session", http.StatusBadRequest)
			return
		}
		switch method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "s-1")
			writeJSON(w, map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{
				"protocolVersion": "2025-06-18", "capabilities": map[string]any{"tools": map[string]any{}},
				"serverInfo": map[string]any{"name": "orders", "version": "1"}}})
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			reply, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{
				"tools": []any{
					map[string]any{"name": "get_order", "description": "Fetch an order by id.",
						"inputSchema": map[string]any{"type": "object", "properties": map[string]any{
							"order_id": map[string]any{"type": "integer"}}, "required": []any{"order_id"}}},
					map[string]any{"name": "delete_order", "description": "Delete an order.",
						"inputSchema": map[string]any{"type": "object"}},
				}}})
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprintf(w, "event: message\ndata: %s\n\n", reply)
		case "tools/call":
			params, _ := msg["params"].(map[string]any)
			called.Store(params)
			writeJSON(w, map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{
				"content": []any{map[string]any{"type": "text", "text": "order 7: shipped"}}}})
		default:
			writeJSON(w, map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": -32601, "message": "no " + method}})
		}
	}))
}

func TestIntegrationPluginSkillEvalUsesMCPTools(t *testing.T) {
	var called atomic.Value
	mcp := mcpStub(t, &called)
	var offered sync.Map
	model := stub(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := readJSON(t, r)
		tools, _ := body["tools"].([]any)
		for _, tool := range tools {
			fn, _ := tool.(map[string]any)["function"].(map[string]any)
			offered.Store(fn["name"], true)
		}
		msgs := messagesOf(body)
		if last := msgs[len(msgs)-1]; last["role"] == "tool" {
			writeJSON(w, chatText("Order 7 has "+fmt.Sprint(last["content"]), 20))
			return
		}
		writeJSON(w, chatToolCall("m1", "get_order", `{"order_id":7}`, 20))
	}))
	run := runPlugin(t, "skill-eval", "trajectory", map[string]any{
		"model_url": model + "/v1/chat/completions", "mcp_url": mcp + "/mcp", "mcp_tools": []any{"get_order"},
		"skill_names": []any{}, "skill_descriptions": []any{}, "skill_instructions": []any{}, "skill_parameters": []any{},
		"case_prompts": []any{"Where is order 7?"}, "case_expects": []any{"get_order"},
		"case_args": []any{[]any{[]any{"order_id", 7}}}, "case_criteria": []any{[]any{}},
		"threshold": 1.0, "timeout_ms": 10000, "severity": "critical", "structured": true,
	})
	if !run.Passed() {
		t.Fatalf("trajectory over MCP tools should pass: %v\n%s", run.Err, strings.Join(run.Log.texts(), "\n"))
	}
	params, _ := called.Load().(map[string]any)
	if params["name"] != "get_order" {
		t.Errorf("tools/call = %v, want get_order", params)
	}
	if _, ok := offered.Load("delete_order"); ok {
		t.Error("delete_order was offered although mcp_tools leaves it out")
	}
}

func TestIntegrationPluginLLMJudgeConformsWithoutAModel(t *testing.T) {
	schema := `{"type":"object","properties":{"status":{"enum":["ok","error"]},"items":{"type":"array","items":{"type":"object","required":["sku"]}}},"required":["status"]}`
	good := runPlugin(t, "llm-judge", "conforms", map[string]any{
		"output_schema": schema, "output": "```json\n{\"status\":\"ok\",\"items\":[{\"sku\":\"A\"}]}\n```",
		"threshold": 1.0, "timeout_ms": 5000, "severity": "critical", "structured": true,
	})
	if !good.Passed() {
		t.Fatalf("a conforming output should pass: %v\n%s", good.Err, strings.Join(good.Log.texts(), "\n"))
	}
	bad := runPlugin(t, "llm-judge", "conforms", map[string]any{
		"output_schema": schema, "output": `{"status":"maybe","items":[{}]}`,
		"threshold": 1.0, "timeout_ms": 5000, "severity": "critical", "structured": true,
	})
	if bad.Passed() {
		t.Fatal("a non-conforming output must fail")
	}
	findings := strings.Join(bad.Findings(), "\n")
	for _, want := range []string{`status is "maybe"`, "items[0].sku is required but missing"} {
		if !strings.Contains(findings, want) {
			t.Errorf("findings do not say %q:\n%s", want, findings)
		}
	}
}

func TestIntegrationPluginLLMJudgeGradesAnA2AAgent(t *testing.T) {
	var polls atomic.Int64
	var prompt atomic.Value
	agent := stub(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		msg := readJSON(t, r)
		id := msg["id"]
		switch msg["method"] {
		case "message/send":
			params, _ := msg["params"].(map[string]any)
			m, _ := params["message"].(map[string]any)
			parts, _ := m["parts"].([]any)
			if len(parts) > 0 {
				prompt.Store(parts[0].(map[string]any)["text"])
			}
			writeJSON(w, map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{
				"kind": "task", "id": "task-1", "status": map[string]any{"state": "working"}}})
		case "tasks/get":
			polls.Add(1)
			writeJSON(w, map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{
				"kind": "task", "id": "task-1", "status": map[string]any{"state": "completed"},
				"artifacts": []any{map[string]any{"parts": []any{
					map[string]any{"kind": "text", "text": "Your refund for order 1001 is confirmed."}}}}}})
		}
	}))
	var graded atomic.Value
	judge := stub(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := readJSON(t, r)
		msgs := messagesOf(body)
		graded.Store(fmt.Sprint(msgs[len(msgs)-1]["content"]))
		writeJSON(w, map[string]any{
			"content": []any{map[string]any{"type": "text", "text": allYes}},
			"usage":   map[string]any{"input_tokens": 30, "output_tokens": 15},
		})
	}))
	run := runPlugin(t, "llm-judge", "judge", map[string]any{
		"agent_url": agent + "/", "prompt": "Refund order 1001",
		"model_url": judge + "/v1/messages", "provider": "anthropic",
		"criteria":  []any{"confirms the refund"},
		"threshold": 1.0, "timeout_ms": 10000, "severity": "critical", "structured": true,
	})
	if !run.Passed() {
		t.Fatalf("grading the agent's answer should pass: %v\n%s", run.Err, strings.Join(run.Log.texts(), "\n"))
	}
	if prompt.Load() != "Refund order 1001" {
		t.Errorf("message/send carried %v, want the prompt", prompt.Load())
	}
	if polls.Load() < 1 {
		t.Error("a working task was not polled with tasks/get")
	}
	if text, _ := graded.Load().(string); !strings.Contains(text, "refund for order 1001 is confirmed") {
		t.Errorf("the judge graded %q, not the agent's final answer", text)
	}
}
