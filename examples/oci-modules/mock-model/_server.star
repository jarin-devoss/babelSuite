# The Python programs the mock-model steps run, kept as Starlark strings: a
# step's container receives only its env and commands, so the source travels
# in an environment variable and the command runs `python3 -c "$VAR"`.
#
# Rules and expectations reach Python as the Starlark repr of a list of dicts,
# which is also a Python literal (True, False, None and quoting all agree), so
# ast.literal_eval reads them and no JSON encoder is needed on the Starlark
# side.

# Read by both programs: how a request is reduced to what a rule or an
# expectation looks at, and the one matcher they share, so a check counts
# requests by exactly the rules the server answered them by.
_SHARED = r'''
import ast, json, math, os, sys, threading, time, uuid

def text_of(content):
    if isinstance(content, str):
        return content
    if isinstance(content, list):
        out = []
        for part in content:
            if isinstance(part, str):
                out.append(part)
            elif isinstance(part, dict):
                if isinstance(part.get("text"), str):
                    out.append(part["text"])
                elif part.get("type") == "tool_result":
                    out.append(text_of(part.get("content")))
        return "\n".join(out)
    return ""

def normalize(api, body):
    """Reduce a chat-completions, Responses or Messages request to one shape:
    the system prompt, the conversation as {role, text, calls, tool}, and the
    names of the tools offered."""
    system, msgs, names = "", [], {}
    if api == "chat":
        for m in body.get("messages") or []:
            role = m.get("role")
            if role in ("system", "developer"):
                system += text_of(m.get("content"))
            elif role == "tool":
                msgs.append({"role": "tool", "text": text_of(m.get("content")),
                             "tool": m.get("name") or names.get(m.get("tool_call_id"), "")})
            else:
                calls = []
                for c in m.get("tool_calls") or []:
                    name = (c.get("function") or {}).get("name", "")
                    names[c.get("id")] = name
                    calls.append(name)
                msgs.append({"role": role, "text": text_of(m.get("content")), "calls": calls})
        tools = [(t.get("function") or {}).get("name") or t.get("name") for t in body.get("tools") or []]
    elif api == "responses":
        system = body.get("instructions") or ""
        items = body.get("input")
        if isinstance(items, str):
            items = [{"role": "user", "content": items}]
        for item in items or []:
            kind = item.get("type")
            if kind == "function_call":
                names[item.get("call_id")] = item.get("name", "")
                msgs.append({"role": "assistant", "text": "", "calls": [item.get("name", "")]})
            elif kind == "function_call_output":
                out = item.get("output")
                msgs.append({"role": "tool", "text": out if isinstance(out, str) else text_of(out),
                             "tool": names.get(item.get("call_id"), "")})
            elif item.get("role") in ("system", "developer"):
                system += text_of(item.get("content"))
            elif item.get("role"):
                msgs.append({"role": item["role"], "text": text_of(item.get("content")), "calls": []})
        tools = [t.get("name") for t in body.get("tools") or [] if t.get("name")]
    else:
        system = text_of(body.get("system"))
        for m in body.get("messages") or []:
            content = m.get("content")
            blocks = content if isinstance(content, list) else []
            results = [b for b in blocks if isinstance(b, dict) and b.get("type") == "tool_result"]
            for b in results:
                msgs.append({"role": "tool", "text": text_of(b.get("content")),
                             "tool": names.get(b.get("tool_use_id"), "")})
            rest = [b for b in blocks if not (isinstance(b, dict) and b.get("type") == "tool_result")]
            if results and not rest:
                continue
            calls = []
            for b in rest:
                if isinstance(b, dict) and b.get("type") == "tool_use":
                    names[b.get("id")] = b.get("name", "")
                    calls.append(b.get("name", ""))
            msgs.append({"role": m.get("role"), "text": text_of(rest if results else content), "calls": calls})
        tools = [t.get("name") for t in body.get("tools") or [] if t.get("name")]
    return {"api": api, "model": body.get("model", ""), "stream": bool(body.get("stream")),
            "system": system, "messages": msgs, "tools": tools}

def lower(s):
    return (s or "").lower()

def as_list(v):
    return v if isinstance(v, list) else [v]

def last_user(req):
    for m in reversed(req["messages"]):
        if m["role"] == "user":
            return m["text"]
    return ""

MATCH_KEYS = ("contains", "anywhere", "system", "model", "api", "after_tool", "turn", "tool_offered", "stream")

def matches(cond, req):
    """Every condition given must hold. Text compares ignore case, and a list
    of strings needs all of them."""
    for key in MATCH_KEYS:
        if key not in cond:
            continue
        want = cond[key]
        if key == "contains":
            text = lower(last_user(req))
            ok = all(lower(w) in text for w in as_list(want))
        elif key == "anywhere":
            text = lower(req["system"] + "\n" + "\n".join(m["text"] for m in req["messages"]))
            ok = all(lower(w) in text for w in as_list(want))
        elif key == "system":
            ok = all(lower(w) in lower(req["system"]) for w in as_list(want))
        elif key == "model":
            ok = req["model"] in as_list(want)
        elif key == "api":
            ok = req["api"] in as_list(want)
        elif key == "after_tool":
            # A tool result since the model last spoke. Not "the last message":
            # a harness may add text after the result in the same turn, the
            # way Claude Code sends a skill's body right after loading it.
            since = []
            for m in reversed(req["messages"]):
                if m["role"] == "assistant":
                    break
                if m["role"] == "tool":
                    since.append(m.get("tool"))
            if want is True or want is False:
                ok = bool(since) == want
            else:
                ok = any(name in as_list(want) for name in since)
        elif key == "turn":
            ok = sum(1 for m in req["messages"] if m["role"] == "assistant") + 1 == want
        elif key == "tool_offered":
            ok = all(name in req["tools"] for name in as_list(want))
        elif key == "stream":
            ok = req["stream"] == want
        if not ok:
            return False
    return True
'''

MOCK_MODEL_SERVER = _SHARED + r'''
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

RULES = ast.literal_eval(os.environ.get("MOCK_MODEL_RULES") or "[]")
FALLBACK = os.environ.get("MOCK_MODEL_FALLBACK", "")
PORT = int(os.environ.get("MOCK_MODEL_PORT") or "8080")
LOCK = threading.Lock()
LOG, USED = [], {}

def tokens(text):
    return max(1, math.ceil(len(text) / 4)) if text else 0

def pick(req):
    with LOCK:
        for i, rule in enumerate(RULES):
            times = rule.get("times")
            if times is not None and USED.get(i, 0) >= times:
                continue
            if matches(rule, req):
                USED[i] = USED.get(i, 0) + 1
                return i, rule.get("reply") or {}
    return None, None

def build_reply(reply, req):
    """The reply as text, tool calls and usage, before any API's encoding."""
    text = reply.get("text", "")
    if "json" in reply:
        text = json.dumps(reply["json"])
    calls = []
    for n, call in enumerate(reply.get("tool_calls") or []):
        args = call.get("arguments", {})
        calls.append({"id": "call_%s_%d" % (uuid.uuid4().hex[:12], n), "name": call["name"],
                      "arguments": args if isinstance(args, str) else json.dumps(args),
                      "input": json.loads(args) if isinstance(args, str) and args else (args or {})})
    usage = reply.get("usage") or {}
    prompt = req["system"] + "".join(m["text"] for m in req["messages"])
    return {
        "text": text, "calls": calls,
        "input": usage.get("input", tokens(prompt)),
        "output": usage.get("output", tokens(text + "".join(c["arguments"] for c in calls))),
    }

def chat_body(r, model):
    message = {"role": "assistant", "content": r["text"] if r["text"] or not r["calls"] else None}
    if r["calls"]:
        message["tool_calls"] = [{"id": c["id"], "type": "function",
                                  "function": {"name": c["name"], "arguments": c["arguments"]}} for c in r["calls"]]
    return {"id": "chatcmpl-" + uuid.uuid4().hex, "object": "chat.completion", "created": int(time.time()),
            "model": model, "choices": [{"index": 0, "message": message,
                                         "finish_reason": "tool_calls" if r["calls"] else "stop"}],
            "usage": {"prompt_tokens": r["input"], "completion_tokens": r["output"],
                      "total_tokens": r["input"] + r["output"]}}

def chat_stream(r, model, body):
    base = {"id": "chatcmpl-" + uuid.uuid4().hex, "object": "chat.completion.chunk",
            "created": int(time.time()), "model": model}
    def chunk(delta, finish=None, usage=None):
        c = dict(base, choices=[{"index": 0, "delta": delta, "finish_reason": finish}])
        if usage:
            c["usage"] = usage
        return "data: " + json.dumps(c) + "\n\n"
    yield chunk({"role": "assistant", "content": ""})
    if r["text"]:
        yield chunk({"content": r["text"]})
    for i, c in enumerate(r["calls"]):
        yield chunk({"tool_calls": [{"index": i, "id": c["id"], "type": "function",
                                     "function": {"name": c["name"], "arguments": c["arguments"]}}]})
    yield chunk({}, "tool_calls" if r["calls"] else "stop")
    if (body.get("stream_options") or {}).get("include_usage"):
        c = dict(base, choices=[], usage={"prompt_tokens": r["input"], "completion_tokens": r["output"],
                                          "total_tokens": r["input"] + r["output"]})
        yield "data: " + json.dumps(c) + "\n\n"
    yield "data: [DONE]\n\n"

def responses_items(r):
    items = []
    if r["text"]:
        items.append({"type": "message", "id": "msg_" + uuid.uuid4().hex, "status": "completed", "role": "assistant",
                      "content": [{"type": "output_text", "text": r["text"], "annotations": []}]})
    for c in r["calls"]:
        items.append({"type": "function_call", "id": "fc_" + uuid.uuid4().hex, "call_id": c["id"],
                      "name": c["name"], "arguments": c["arguments"], "status": "completed"})
    return items

def responses_body(r, model, status="completed", items=None):
    return {"id": "resp_" + uuid.uuid4().hex, "object": "response", "created_at": int(time.time()),
            "status": status, "model": model, "output": responses_items(r) if items is None else items,
            "usage": {"input_tokens": r["input"], "output_tokens": r["output"],
                      "total_tokens": r["input"] + r["output"],
                      "input_tokens_details": {"cached_tokens": 0},
                      "output_tokens_details": {"reasoning_tokens": 0}}}

def responses_stream(r, model):
    seq = [0]
    def event(kind, **fields):
        fields["type"] = kind
        fields["sequence_number"] = seq[0]
        seq[0] += 1
        return "event: %s\ndata: %s\n\n" % (kind, json.dumps(fields))
    final = responses_body(r, model)
    started = dict(final, status="in_progress", output=[])
    yield event("response.created", response=started)
    yield event("response.in_progress", response=started)
    for i, item in enumerate(final["output"]):
        if item["type"] == "message":
            text = item["content"][0]["text"]
            yield event("response.output_item.added", output_index=i, item=dict(item, status="in_progress", content=[]))
            part = {"type": "output_text", "text": "", "annotations": []}
            yield event("response.content_part.added", item_id=item["id"], output_index=i, content_index=0, part=part)
            yield event("response.output_text.delta", item_id=item["id"], output_index=i, content_index=0, delta=text)
            yield event("response.output_text.done", item_id=item["id"], output_index=i, content_index=0, text=text)
            yield event("response.content_part.done", item_id=item["id"], output_index=i, content_index=0,
                        part=dict(part, text=text))
        else:
            yield event("response.output_item.added", output_index=i, item=dict(item, status="in_progress", arguments=""))
            yield event("response.function_call_arguments.delta", item_id=item["id"], output_index=i, delta=item["arguments"])
            yield event("response.function_call_arguments.done", item_id=item["id"], output_index=i, arguments=item["arguments"])
        yield event("response.output_item.done", output_index=i, item=item)
    yield event("response.completed", response=final)

def anthropic_blocks(r):
    blocks = [{"type": "text", "text": r["text"]}] if r["text"] else []
    for c in r["calls"]:
        blocks.append({"type": "tool_use", "id": "toolu_" + c["id"][5:], "name": c["name"], "input": c["input"]})
    return blocks

def anthropic_body(r, model):
    return {"id": "msg_" + uuid.uuid4().hex, "type": "message", "role": "assistant", "model": model,
            "content": anthropic_blocks(r), "stop_reason": "tool_use" if r["calls"] else "end_turn",
            "stop_sequence": None, "usage": {"input_tokens": r["input"], "output_tokens": r["output"]}}

def anthropic_stream(r, model):
    def event(kind, data):
        data["type"] = kind
        return "event: %s\ndata: %s\n\n" % (kind, json.dumps(data))
    body = anthropic_body(r, model)
    yield event("message_start", {"message": dict(body, content=[], stop_reason=None,
                                                  usage={"input_tokens": r["input"], "output_tokens": 1})})
    for i, block in enumerate(body["content"]):
        if block["type"] == "text":
            yield event("content_block_start", {"index": i, "content_block": {"type": "text", "text": ""}})
            yield event("content_block_delta", {"index": i, "delta": {"type": "text_delta", "text": block["text"]}})
        else:
            yield event("content_block_start", {"index": i, "content_block": dict(block, input={})})
            yield event("content_block_delta", {"index": i, "delta": {"type": "input_json_delta",
                                                                       "partial_json": json.dumps(block["input"])}})
        yield event("content_block_stop", {"index": i})
    yield event("message_delta", {"delta": {"stop_reason": body["stop_reason"], "stop_sequence": None},
                                  "usage": {"output_tokens": r["output"]}})
    yield event("message_stop", {})

class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, fmt, *args):
        sys.stdout.write("mock-model: " + (fmt % args) + "\n")
        sys.stdout.flush()

    def send_json(self, status, value):
        data = json.dumps(value).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def send_stream(self, events):
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Cache-Control", "no-cache")
        self.send_header("Connection", "close")
        self.end_headers()
        for e in events:
            self.wfile.write(e.encode())
            self.wfile.flush()
        self.close_connection = True

    def do_GET(self):
        path = self.path.split("?")[0]
        if path == "/health":
            return self.send_json(200, {"status": "ok"})
        if path == "/_requests":
            with LOCK:
                return self.send_json(200, list(LOG))
        if path == "/_rules":
            return self.send_json(200, RULES)
        if path.endswith("/models"):
            return self.send_json(200, {"object": "list", "data": [{"id": "mock-model", "object": "model"}]})
        self.send_json(404, {"error": {"message": "mock-model: no GET " + path}})

    def do_POST(self):
        path = self.path.split("?")[0]
        length = int(self.headers.get("Content-Length") or 0)
        raw = self.rfile.read(length) if length else b""
        if path == "/_reset":
            with LOCK:
                LOG.clear()
                USED.clear()
            return self.send_json(200, {"status": "reset"})
        try:
            body = json.loads(raw or b"{}")
        except ValueError:
            return self.send_json(400, {"error": {"message": "mock-model: the request body is not JSON"}})

        if path.endswith("/count_tokens"):
            req = normalize("anthropic", body)
            return self.send_json(200, {"input_tokens": tokens(req["system"] + "".join(m["text"] for m in req["messages"]))})
        if path.endswith("/chat/completions"):
            api = "chat"
        elif path.endswith("/responses"):
            api = "responses"
        elif path.endswith("/messages"):
            api = "anthropic"
        else:
            return self.send_json(404, {"error": {"message": "mock-model: no API at " + path}})

        req = normalize(api, body)
        index, reply = pick(req)
        entry = dict(req, seq=len(LOG) + 1, path=path, rule=index, time=time.time(), body=body,
                     auth=bool(self.headers.get("Authorization") or self.headers.get("x-api-key")
                               or self.headers.get("api-key")))
        with LOCK:
            LOG.append(entry)

        if reply is None:
            if not FALLBACK:
                entry["status"] = 404
                return self.send_json(404, {"error": {"type": "mock_model_no_rule", "message":
                    "mock-model: no rule matched; last user message: " + last_user(req)[:200]}})
            reply = {"text": FALLBACK}
        if reply.get("delay_ms"):
            time.sleep(reply["delay_ms"] / 1000.0)
        if reply.get("status"):
            entry["status"] = reply["status"]
            return self.send_json(reply["status"], {"error": {"type": "mock_model_error",
                                                              "message": reply.get("error", "mock-model error")}})
        entry["status"] = 200
        r = build_reply(reply, req)
        model = req["model"] or "mock-model"
        if api == "chat":
            return self.send_stream(chat_stream(r, model, body)) if req["stream"] else self.send_json(200, chat_body(r, model))
        if api == "responses":
            return self.send_stream(responses_stream(r, model)) if req["stream"] else self.send_json(200, responses_body(r, model))
        return self.send_stream(anthropic_stream(r, model)) if req["stream"] else self.send_json(200, anthropic_body(r, model))

print("mock-model: %d rule(s), listening on :%d" % (len(RULES), PORT), flush=True)
ThreadingHTTPServer(("0.0.0.0", PORT), Handler).serve_forever()
'''

# Waits for the server to answer /health, so the steps after it never meet a
# container that is up but not yet listening.
MOCK_MODEL_WAIT = r'''
import os, sys, time, urllib.request
url = os.environ["MOCK_MODEL_BASE"] + "/health"
for _ in range(120):
    try:
        urllib.request.urlopen(url, timeout=2).read()
        print("mock-model answers at " + os.environ["MOCK_MODEL_BASE"], flush=True)
        sys.exit(0)
    except Exception:
        time.sleep(0.5)
print("mock-model did not answer at " + url + " within 60s", flush=True)
sys.exit(1)
'''

# Reads the server's request log and checks each expectation against it. Each
# expectation is one JUnit test case, so the step's report says which one
# failed and how many requests matched it.
MOCK_MODEL_CHECK = _SHARED + r'''
import urllib.request
from xml.sax.saxutils import escape, quoteattr

base = os.environ["MOCK_MODEL_BASE"]
expects = ast.literal_eval(os.environ.get("MOCK_MODEL_EXPECT") or "[]")
report = os.environ.get("MOCK_MODEL_REPORT", "")
log = json.loads(urllib.request.urlopen(base + "/_requests", timeout=10).read())
print("mock-model received %d request(s)" % len(log), flush=True)

def describe(e):
    keys = [k for k in e if k not in ("count", "min", "max", "label")]
    return e.get("label") or (", ".join("%s=%r" % (k, e[k]) for k in keys) or "any request")

cases, failed = [], 0
for i, e in enumerate(expects):
    hits = 0
    for entry in log:
        if not matches(e, entry):
            continue
        if "rule" in e and entry.get("rule") != e["rule"]:
            continue
        if e.get("unmatched") and entry.get("rule") is not None:
            continue
        hits += 1
    problem = ""
    if "count" in e and hits != e["count"]:
        problem = "expected exactly %d matching request(s), got %d" % (e["count"], hits)
    elif "min" in e and hits < e["min"]:
        problem = "expected at least %d matching request(s), got %d" % (e["min"], hits)
    elif "max" in e and hits > e["max"]:
        problem = "expected at most %d matching request(s), got %d" % (e["max"], hits)
    elif "count" not in e and "min" not in e and "max" not in e and hits < 1:
        problem = "expected at least 1 matching request, got 0"
    name = "%d. %s" % (i + 1, describe(e))
    if problem:
        failed += 1
        print("FAIL " + name + ": " + problem, flush=True)
    else:
        print("ok   " + name + ": %d request(s)" % hits, flush=True)
    cases.append((name, problem))

if report:
    os.makedirs(os.path.dirname(report) or ".", exist_ok=True)
    with open(report, "w") as f:
        f.write('<?xml version="1.0" encoding="UTF-8"?>\n')
        f.write('<testsuite name="mock-model requests" tests="%d" failures="%d">\n' % (len(cases), failed))
        for name, problem in cases:
            f.write("  <testcase classname=\"mock-model\" name=%s>" % quoteattr(name))
            if problem:
                f.write("<failure message=%s>%s</failure>" % (quoteattr(problem), escape(problem)))
            f.write("</testcase>\n")
        f.write("</testsuite>\n")
sys.exit(1 if failed else 0)
'''
