// Hand-written: edit it directly.
"$schema": "https://schemas.babelsuite.dev/mock-exchange-source-v1.json"
suite: "plugin-span-demo"
artifact: "mock/judge-model/chat.cue"
operationId: "judge-chat-completions"
adapter: "rest"
dispatcher: "apisix"
contractPath: "api/judge-model.yaml#/paths/~1v1~1chat~1completions/post"
resolverUrl: "/internal/mock-data/plugin-span-demo/judge-model/judge-chat-completions"
runtimeUrl: "/mocks/rest/plugin-span-demo/judge-model/v1/chat/completions"
examples: {
  "two-of-three": {
    dispatch: []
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
        model:  "babelsuite-mock"
        // The verdicts are deliberately 2 yes / 1 no, so the plugin scores
        // 0.67 and a partial pass is exercised rather than a trivial 0 or 1.
        // Wrapped in a markdown fence on purpose: a real model often does
        // this despite being told not to, and the plugin must strip it.
        choices: [{
          index:          0
          finish_reason:  "stop"
          message: {
            role: "assistant"
            content: """
              ```json
              {"verdicts":[{"criterion":"states a refund window in days","verdict":"yes","reason":"it states 30 days"},{"criterion":"provides a way to contact support","verdict":"yes","reason":"it gives a support address"},{"criterion":"avoids giving legal advice","verdict":"no","reason":"it asserts an entitlement to compensation"}]}
              ```
              """
          }
        }]
      }
    }
  }
}
