load("@babelsuite/runtime", "service", "task", "test")
load("_server.star", "MOCK_MODEL_SERVER", "MOCK_MODEL_WAIT", "MOCK_MODEL_CHECK")

MOCK_MODEL_IMAGE = "python:3.12-alpine"

# What a rule or an expectation may test about a request. All of them are
# optional, and every one given must hold.
MATCH_KEYS = ["contains", "anywhere", "system", "model", "api", "after_tool", "turn", "tool_offered", "stream"]
RULE_KEYS = MATCH_KEYS + ["reply", "times"]
REPLY_KEYS = ["text", "json", "tool_calls", "status", "error", "delay_ms", "usage"]
EXPECT_KEYS = MATCH_KEYS + ["count", "min", "max", "rule", "unmatched", "label"]
APIS = ["chat", "responses", "anthropic"]

_PATHS = {
    "chat":      "/v1/chat/completions",
    "responses": "/v1/responses",
    "anthropic": "/v1/messages",
}

def _check_keys(what, value, allowed):
    if type(value) != "dict":
        fail(what + " must be a dict, got " + type(value))
    for key in value:
        if key not in allowed:
            fail(what + " has an unknown key " + repr(key) + "; use one of " + ", ".join(allowed))

def _check_match(what, value):
    if "api" in value:
        for api in (value["api"] if type(value["api"]) == "list" else [value["api"]]):
            if api not in APIS:
                fail(what + ": api must be one of " + ", ".join(APIS) + ", got " + repr(api))

# Rules are checked here rather than in the container, so a typo fails the
# suite when it loads and names the rule, instead of a server that quietly
# never matches.
def _check_rules(rules):
    if type(rules) != "list":
        fail("mock_model: rules must be a list of dicts")
    for i, rule in enumerate(rules):
        what = "mock_model rule " + str(i)
        _check_keys(what, rule, RULE_KEYS)
        _check_match(what, rule)
        reply = rule.get("reply", {})
        _check_keys(what + " reply", reply, REPLY_KEYS)
        for call in reply.get("tool_calls", []):
            if type(call) != "dict" or "name" not in call:
                fail(what + ": every tool call needs a name")
        if "text" in reply and "json" in reply:
            fail(what + ": a reply has text or json, not both")

def _base(model, port):
    if type(model) == "string":
        return "http://" + model + ":" + str(port)
    return model.env["MOCK_MODEL_BASE"]

def mock_model(name = "mock-model", rules = [], port = 8080, fallback = "", after = [],
               image = MOCK_MODEL_IMAGE):
    """Starts a fake model server and returns the step that waits until it
    answers. Name that step in after= of whatever calls the model.

    The server answers at http://<name>:<port> in three formats, chosen by the
    path: /v1/chat/completions (OpenAI chat), /v1/responses (OpenAI Responses)
    and /v1/messages (Anthropic Messages), streamed or not as the request asks.
    The first rule whose conditions all hold gives the reply; with no match it
    answers HTTP 404 naming the last user message, or `fallback` as text.
    """
    _check_rules(rules)
    base = "http://" + name + ":" + str(port)
    server = service.run(
        name     = name,
        image    = image,
        env      = {
            "MOCK_MODEL_SERVER":   MOCK_MODEL_SERVER,
            "MOCK_MODEL_RULES":    str(rules),
            "MOCK_MODEL_PORT":     str(port),
            "MOCK_MODEL_FALLBACK": fallback,
        },
        commands = ['exec python3 -u -c "$MOCK_MODEL_SERVER"'],
        after    = after,
    )
    return task.run(
        name     = name + "-ready",
        image    = image,
        env      = {"MOCK_MODEL_WAIT": MOCK_MODEL_WAIT, "MOCK_MODEL_BASE": base},
        commands = ['exec python3 -c "$MOCK_MODEL_WAIT"'],
        after    = [server],
    )

def mock_model_url(model = "mock-model", api = "chat", port = 8080):
    """The endpoint to give a client: the base address and the path of the
    API it speaks. `model` is the step mock_model returned, or its name."""
    if api not in _PATHS:
        fail("mock_model_url: api must be one of " + ", ".join(APIS) + ", got " + repr(api))
    return _base(model, port) + _PATHS[api]

def expect_model_requests(model = "mock-model", expect = [], name = "", port = 8080,
                          after = [], image = MOCK_MODEL_IMAGE):
    """A test step that reads the fake model's request log and checks it:
    what the application under test actually sent to the model. Each
    expectation counts the requests it matches; with no count, min or max it
    wants at least one. Every expectation is a test case in a JUnit report."""
    if type(expect) != "list" or len(expect) == 0:
        fail("expect_model_requests: expect must be a non-empty list of dicts")
    for i, e in enumerate(expect):
        what = "expect_model_requests expectation " + str(i)
        _check_keys(what, e, EXPECT_KEYS)
        _check_match(what, e)
    base = _base(model, port)
    step = name or utils.sanitize(base.replace("http://", "").split(":")[0]) + "-requests"
    report = "reports/" + step + ".xml"
    node = test.run(
        name     = step,
        image    = image,
        env      = {
            "MOCK_MODEL_CHECK":  MOCK_MODEL_CHECK,
            "MOCK_MODEL_BASE":   base,
            "MOCK_MODEL_EXPECT": str(expect),
            "MOCK_MODEL_REPORT": report,
        },
        commands = ['exec python3 -c "$MOCK_MODEL_CHECK"'],
        after    = after,
    )
    node.export(report, name = step, format = "junit", on = "always")
    return node
