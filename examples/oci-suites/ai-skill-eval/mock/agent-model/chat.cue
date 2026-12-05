// Hand-written: edit it directly.
"$schema": "https://schemas.babelsuite.dev/mock-exchange-source-v1.json"
suite: "ai-skill-eval"
artifact: "mock/agent-model/chat.cue"
operationId: "agent-chat-completions"
adapter: "rest"
dispatcher: "apisix"
contractPath: "api/agent-model.yaml#/paths/~1v1~1chat~1completions/post"
resolverUrl: "/internal/mock-data/ai-skill-eval/agent-model/agent-chat-completions"
runtimeUrl: "/mocks/rest/ai-skill-eval/agent-model/v1/chat/completions"
examples: {
  // An agent that reaches for issue_refund whatever it is asked. Steps pair it
  // with cases that agree and cases that do not, so each operation lands on a
  // known partial score instead of a trivial 0 or 1. It also carries answer
  // text, which is what outcome grades once the skill's instructions load.
  "router": {
    dispatch: [{"from":"body","param":"model","value":"router-mock"}]
    requestSchema: {
      headers: {
        "content-type": "application/json"
      }
    }
    responseSchema: {
      status: "200"
      mediaType: "application/json"
      body: {
        id:     string @gen(kind="string", prefix="chatcmpl-", length=24)
        object: "chat.completion"
        model:  "router-mock"
        choices: [{
          index:         0
          finish_reason: "tool_calls"
          message: {
            role:    "assistant"
            content: "Your refund for order A-1001 is approved and will reach your original payment method within 5 business days."
            tool_calls: [{
              id:   "call_refund"
              type: "function"
              function: {
                name: "issue_refund"
                // A string, as the OpenAI shape has it. The values are typed
                // the way the skill's schema declares them, so the arguments
                // step's schema check passes and only the value check fails.
                arguments: "{\"order_id\": 1001, \"reason\": \"damaged\"}"
              }
            }]
          }
        }]
        // Reported so steps can record what the eval cost in tokens.
        usage: {
          prompt_tokens:     180
          completion_tokens: 32
          total_tokens:      212
        }
      }
    }
  }
  // An agent that looks the order up and stops there, leaving the refund
  // undone. One call only: the mock engine serves a response list from its
  // first element, so a reply with two tool calls cannot be mocked.
  "planner": {
    dispatch: [{"from":"body","param":"model","value":"planner-mock"}]
    requestSchema: {
      headers: {
        "content-type": "application/json"
      }
    }
    responseSchema: {
      status: "200"
      mediaType: "application/json"
      body: {
        id:     string @gen(kind="string", prefix="chatcmpl-", length=24)
        object: "chat.completion"
        model:  "planner-mock"
        choices: [{
          index:         0
          finish_reason: "tool_calls"
          message: {
            role:    "assistant"
            content: null
            tool_calls: [{
              id:   "call_lookup"
              type: "function"
              function: {
                name:      "lookup_order"
                arguments: "{\"order_id\": 1001}"
              }
            }]
          }
        }]
      }
    }
  }
  // The judge for outcome. It answers two criteria and stays silent on any
  // other, so a case asking for a third exercises skill.unanswered. Wrapped in
  // a markdown fence on purpose: real models do it and the plugin strips it.
  "judge": {
    dispatch: [{"from":"body","param":"model","value":"judge-mock"}]
    requestSchema: {
      headers: {
        "content-type": "application/json"
      }
    }
    responseSchema: {
      status: "200"
      mediaType: "application/json"
      body: {
        id:     "chatcmpl-judge"
        object: "chat.completion"
        model:  "judge-mock"
        choices: [{
          index:         0
          finish_reason: "stop"
          message: {
            role: "assistant"
            content: """
              ```json
              {"verdicts":[{"criterion":"says when the refund arrives","verdict":"yes","reason":"it says within 5 business days"},{"criterion":"names the order","verdict":"yes","reason":"it names order A-1001"}]}
              ```
              """
          }
        }]
      }
    }
  }
}
