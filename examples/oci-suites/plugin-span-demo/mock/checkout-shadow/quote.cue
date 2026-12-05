// Hand-written: edit it directly.
"$schema": "https://schemas.babelsuite.dev/mock-exchange-source-v1.json"
suite: "plugin-span-demo"
artifact: "mock/checkout-shadow/quote.cue"
operationId: "checkout-shadow-quote"
adapter: "rest"
dispatcher: "apisix"
contractPath: "api/checkout-shadow.yaml#/paths/~1quote/get"
resolverUrl: "/internal/mock-data/plugin-span-demo/checkout-shadow/checkout-shadow-quote"
runtimeUrl: "/mocks/rest/plugin-span-demo/checkout-shadow/quote"
examples: {
  "quote": {
    dispatch: []
    requestSchema: {}
    responseSchema: {
      status: "200"
      mediaType: "application/json"
      body: {
        // total is the one real difference between the two surfaces.
        total:    11
        currency: "USD"
        items:    3
        // Differs on both sides by design, so ignore_fields has something to
        // suppress and the diff count stays at 1. Generated fresh on every
        // request, which is a truer test of ignore_fields than two fixed
        // strings would be.
        trace: string @gen(kind="string", prefix="shadow-", length=8)
      }
    }
  }
}
