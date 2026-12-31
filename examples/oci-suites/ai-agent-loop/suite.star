load("@babelsuite/runtime", "log")
load("@babelsuite/mock-model", "mock_model", "mock_model_url", "expect_model_requests")
load("@plugins/skill-eval", "trajectory", "trigger", "structured")
load("@plugins/llm-judge", "conforms")
load("@babelsuite/agent-harness", "claude_code")

# The harness profile also runs Claude Code itself against the fake model.
RUN_HARNESS = env.get("RUN_HARNESS", "") == "true"

# Every step talks to one fake model. Its rules play an agent that looks an
# order up, refunds it and confirms, so each eval step has a known answer, and
# the last step reads the fake model's log to check what the steps sent it.

GRADE = {"verdicts": [{"criterion": "confirms the refund", "verdict": "yes", "reason": "it says the refund is issued"}]}

RULES = [
    # The judge's grading prompt, on whichever API asks.
    {"system": "You grade text against criteria", "reply": {"json": GRADE}},

    # A three-turn refund over chat completions: look up, refund, confirm.
    {"api": "chat", "contains": "smashed", "turn": 1,
     "reply": {"tool_calls": [{"name": "lookup_order", "arguments": {"order_id": 1001}}]}},
    {"api": "chat", "after_tool": "lookup_order",
     "reply": {"tool_calls": [{"name": "issue_refund", "arguments": {"order_id": 1001, "reason": "damaged"}}]}},
    {"api": "chat", "after_tool": "issue_refund",
     "reply": {"text": "Sorry about that. I've issued the refund for order 1001; it reaches your card in 5 business days."}},

    # Routing over the Anthropic Messages API.
    {"api": "anthropic", "contains": "parcel",
     "reply": {"tool_calls": [{"name": "track_shipment", "arguments": {"order_id": 1002}}]}},

    # A JSON answer over the Responses API.
    {"api": "responses", "contains": "as JSON",
     "reply": {"json": {"order_id": 1001, "status": "refunded", "items": [{"sku": "JKT-RED-M", "qty": 1}]}}},
]

# Claude Code, on the harness profile: it is offered a Skill tool, so these
# rules answer it alone. It loads the refund-policy skill, then answers from
# it. Its side requests (titles and the like) get the fallback text.
HARNESS_RULES = [
    {"api": "anthropic", "contains": "arrived smashed", "tool_offered": "Skill", "turn": 1,
     "reply": {"tool_calls": [{"name": "Skill", "arguments": {"skill": "refund-policy"}}]}},
    {"api": "anthropic", "after_tool": "Skill",
     "reply": {"text": "Sorry about that. Your refund reaches the card in 5 business days, and you keep the jacket."}},
]

model = mock_model(
    name     = "agent-model",
    rules    = HARNESS_RULES + RULES if RUN_HARNESS else RULES,
    fallback = "ok" if RUN_HARNESS else "",
)

ready = log.info("fake model answering on {{ profile }} — running the agent next", after = [model])

SKILLS = [
    {"name": "lookup_order", "description": "Look up an order's status, items and delivery date by order id.",
     "parameters": '{"type":"object","properties":{"order_id":{"type":"integer"}},"required":["order_id"]}'},
    {"name": "issue_refund", "description": "Refund an order that arrived damaged, wrong or not at all.",
     "parameters": '{"type":"object","properties":{"order_id":{"type":"integer"},"reason":{"type":"string","enum":["damaged","wrong_item","not_delivered"]}},"required":["order_id","reason"]}'},
    {"name": "track_shipment", "description": "Report where a parcel is right now and when it will arrive.",
     "parameters": '{"type":"object","properties":{"order_id":{"type":"integer"}},"required":["order_id"]}'},
]

# The whole task, not one reply: the agent must look the order up before it
# refunds it, never touch tracking, send arguments its tools accept, and end
# with an answer the judge accepts. The tool results are canned per case.
refund_task = trajectory(
    name      = "refund-task",
    skills    = SKILLS,
    model_url = mock_model_url(model, api = "chat"),
    cases     = [{
        "prompt":   "Order 1001 arrived smashed. Please sort it out.",
        "expect":   "issue_refund",
        "sequence": ["lookup_order", "issue_refund"],
        "args":     {"order_id": 1001},
        "forbid":   ["track_shipment"],
        "results":  {
            "lookup_order": '{"order_id":1001,"status":"delivered","items":["JKT-RED-M"]}',
            "issue_refund": '{"refund_id":"R-77","status":"issued"}',
        },
        "criteria": ["confirms the refund"],
    }],
    token_budget = 20000,
    after        = [ready],
)

# The same skills, routed by an agent on the Anthropic Messages API.
anthropic_routing = trigger(
    name      = "anthropic-routing",
    skills    = SKILLS,
    provider  = "anthropic",
    api_key   = "not-a-real-key",
    model     = "claude-test",
    model_url = mock_model_url(model, api = "anthropic"),
    cases     = [{"prompt": "Where is my parcel for order 1002?", "expect": "track_shipment"}],
    after     = [ready],
)

ORDER_SCHEMA = '{"type":"object","properties":{"order_id":{"type":"integer"},"status":{"enum":["open","refunded","shipped"]},"items":{"type":"array","minItems":1,"items":{"type":"object","properties":{"sku":{"type":"string"},"qty":{"type":"integer","minimum":1}},"required":["sku","qty"]}}},"required":["order_id","status","items"],"additionalProperties":false}'

# An answer a program parses, over the Responses API: valid JSON, every rule
# of the schema, and the values this case pins.
order_summary = structured(
    name          = "order-summary",
    provider      = "openai-responses",
    model_url     = mock_model_url(model, api = "responses"),
    output_schema = ORDER_SCHEMA,
    strict        = True,
    cases         = [{"prompt": "Summarise order 1001 as JSON.", "args": {"order_id": 1001, "status": "refunded"}}],
    after         = [ready],
)

# The same schema check on a stored reply, with no model at all.
stored_reply = conforms(
    name          = "stored-reply",
    output_schema = ORDER_SCHEMA,
    output        = '{"order_id": 1002, "status": "shipped", "items": [{"sku": "BOOT-42", "qty": 2}]}',
    after         = [ready],
)

steps = [refund_task, anthropic_routing, order_summary, stored_reply]

if RUN_HARNESS:
    steps.append(claude_code(
        name          = "claude-code-refund",
        prompt        = "Order 1001 arrived smashed. What happens now?",
        skills        = [{
            "name":         "refund-policy",
            "description":  "How refunds work at Northwind: when to refund and what to tell the customer.",
            "instructions": "Refunds reach the original card within 5 business days. Customers keep the damaged item.",
        }],
        expect_skills = ["refund-policy"],
        expect_text   = ["5 business days"],
        base_url      = "http://agent-model:8080",
        api_key       = "not-a-real-key",
        max_turns     = 4,
        after         = [ready],
    ))

# What the steps actually sent the model, read from the fake model's log: a
# step can pass while sending something nobody intended, and this is where
# that shows.
EXPECT = [
    {"label": "the refund task took three chat turns", "api": "chat", "anywhere": "smashed", "count": 3},
    {"label": "the lookup result went back to the model", "after_tool": "lookup_order", "anywhere": "delivered", "count": 1},
    {"label": "the judge graded the final answer once", "system": "You grade text against criteria", "count": 1},
    {"label": "routing asked the Messages API once", "api": "anthropic", "contains": "parcel", "count": 1},
    {"label": "the summary asked the Responses API once", "api": "responses", "count": 1},
]
if RUN_HARNESS:
    EXPECT.append({"label": "Claude Code loaded the skill", "api": "anthropic", "after_tool": "Skill", "min": 1})
else:
    EXPECT.append({"label": "every request matched a rule", "unmatched": True, "count": 0})

requests = expect_model_requests(model = model, expect = EXPECT, after = steps)
