"$schema": "https://schemas.babelsuite.dev/mock-exchange-source-v1.json"
suite: "hello-api"
artifact: "mock/weather-mock/forecast.cue"
operationId: "get-forecast"
adapter: "rest"
dispatcher: "apisix"
contractPath: "api/weather.yaml#/paths/~1forecast/get"
resolverUrl: "/internal/mock-data/hello-api/weather-mock/get-forecast"
runtimeUrl: "/mocks/rest/hello-api/weather-mock/forecast"
examples: {
  "rain": {
    dispatch: [{"from":"query","param":"city","value":"london"}]
    requestSchema: {}
    responseSchema: {
      status: "200"
      mediaType: "application/json"
      body: {
        forecast: "rain"
      }
    }
  }
  "sun": {
    dispatch: [{"from":"query","param":"city","value":"cairo"}]
    requestSchema: {}
    responseSchema: {
      status: "200"
      mediaType: "application/json"
      body: {
        forecast: "sun"
      }
    }
  }
}
