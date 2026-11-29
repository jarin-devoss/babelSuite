---
title: Your First Suite
---

# Your First Suite

[Back to index](index.md)

In about fifteen minutes you write a suite from nothing: a small service, the weather API it calls (a mock), and a test that proves one rule. Then you break the rule and watch the suite turn red.

You need the [quick start](getting-started.md#quick-start) running. The finished files are in [`docs/tutorial/hello-api`](https://github.com/jarin-devoss/babelSuite/tree/main/docs/tutorial/hello-api).

## 1. The folder

```bash
mkdir -p my-suites/hello-api && cd my-suites/hello-api
mkdir -p api mock/weather-mock tasks tests profiles
```

The paths below are inside `my-suites/hello-api`.

`metadata.yaml`:

```yaml
kind: OCIExampleSuite
metadata:
  id: hello-api
  title: Hello API
spec:
  repository: localhost:5000/tutorial/hello-api
  owner: You
  version: v1.0.0
  tags:
    - v1.0.0
    - latest
  description: A greeting service, the weather mock it calls, and a test that reads a JUnit report.
```

`repository` is where the suite is published: the local registry the quick start runs.

## 2. The topology

`suite.star`:

```python
load("@babelsuite/runtime", "mock", "service", "test")

# The weather service is a mock: it answers from api/ and mock/.
weather = mock.api(name="weather-mock")

# The service under test, started from tasks/greeting_api.py.
api = service.run(
    name="greeting-api",
    image="python:3.12-alpine",
    file="greeting_api.py",
    env={"WEATHER_URL": "http://weather-mock:9080"},
    after=[weather],
)

# A started container is not an answering service: wait until /health answers.
ready = test.run(
    name="greeting-api-ready",
    image="python:3.12-alpine",
    commands=["for i in $(seq 1 60); do python -c \"import urllib.request; urllib.request.urlopen('http://greeting-api:8080/health')\" 2>/dev/null && exit 0; sleep 1; done; echo 'greeting-api never answered /health'; exit 1"],
    after=[api],
)

test.run(
    name="greeting-tests",
    image="python:3.12-alpine",
    file="greeting_test.py",
    after=[ready],
).export("reports/junit.xml", name="greeting-tests", format="junit", on="always")
```

Each call is a step. `after=` orders them; `file=` names a script in `tasks/` or `tests/`, which runs in the step's container. `.export()` keeps the JUnit report the test writes, and the run reads it: a failing case in the report fails the step.

## 3. The mock

The service calls a weather API you do not have. Describe it with a contract:

`api/weather.yaml`:

```yaml
openapi: 3.1.0
info:
  title: Weather
  version: v1.0.0
servers:
  - url: http://weather-mock
paths:
  /forecast:
    get:
      operationId: get-forecast
      summary: The forecast for a city.
      parameters:
        - name: city
          in: query
          required: true
          schema:
            type: string
      responses:
        "200":
          description: The forecast
```

and give it answers. `dispatch` picks the answer by the request:

`mock/weather-mock/forecast.cue`:

```cue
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
```

`mock/weather-mock/forecast.metadata.yaml`:

```yaml
apiVersion: mocks.babelsuite.io/v1alpha1
kind: MockOperation
metadata:
    metadataPath: mock/weather-mock/forecast.metadata.yaml
    operationId: get-forecast
    sourceArtifact: mock/weather-mock/forecast.cue
    suite: hello-api
spec:
    adapter: rest
    delayMillis: 0
    fallback:
        mode: static
        examplename: ""
        proxyurl: ""
        status: "404"
        mediatype: application/json
        body: |-
            {
              "error": "no forecast for that city"
            }
        headers: []
    parameterConstraints: []
    resolverUrl: /internal/mock-data/hello-api/weather-mock/get-forecast
    runtimeUrl: /mocks/rest/hello-api/weather-mock/forecast
    state:
        lookupkeytemplate: ""
        mutationkeytemplate: ""
        defaults: {}
        transitions: []
```

The mock node is called `weather-mock`, so a step reaches it at `http://weather-mock:9080`.

## 4. The service and its test

`tasks/greeting_api.py`:

```py
"""The service under test: it greets a city, and warns when rain is forecast."""
import json
import os
import urllib.parse
import urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

WEATHER = os.environ.get("WEATHER_URL", "http://weather-mock:9080")
GREETING = os.environ.get("GREETING", "Hi")  # set by the profile


def forecast(city):
    url = WEATHER + "/forecast?" + urllib.parse.urlencode({"city": city})
    with urllib.request.urlopen(url, timeout=10) as reply:
        return json.load(reply)["forecast"]


def greet(city):
    message = GREETING + ", " + city
    if forecast(city) == "rain":  # the rule
        message += ". Take an umbrella"
    return message


class Handler(BaseHTTPRequestHandler):
    def do_GET(self):
        url = urllib.parse.urlparse(self.path)
        if url.path == "/health":
            return self.reply(200, {"status": "ok"})
        city = urllib.parse.parse_qs(url.query).get("city", [""])[0]
        if url.path != "/greet" or not city:
            return self.reply(404, {"error": "use /greet?city=<name>"})
        try:
            self.reply(200, {"message": greet(city)})
        except Exception as error:  # the weather service did not answer
            self.reply(502, {"error": str(error)})

    def reply(self, status, body):
        data = json.dumps(body).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)


ThreadingHTTPServer(("0.0.0.0", 8080), Handler).serve_forever()
```

`tests/greeting_test.py`:

```py
"""Calls the service and writes a JUnit report of what it found."""
import json
import os
import sys
import urllib.request
from xml.sax.saxutils import quoteattr

API = "http://greeting-api:8080"


def message(city):
    with urllib.request.urlopen(API + "/greet?city=" + city, timeout=10) as reply:
        return json.load(reply)["message"]


def rain_warns():
    got = message("london")
    assert got == "Hello, london. Take an umbrella", got


def sun_does_not():
    got = message("cairo")
    assert got == "Hello, cairo", got


cases = []
for check in (rain_warns, sun_does_not):
    try:
        check()
        cases.append((check.__name__, None))
        print("ok  ", check.__name__)
    except Exception as error:
        cases.append((check.__name__, str(error)))
        print("FAIL", check.__name__, "-", error)

failed = sum(1 for _, error in cases if error)
os.makedirs("reports", exist_ok=True)
with open("reports/junit.xml", "w", encoding="utf-8") as report:
    report.write('<testsuite name="greeting" tests="%d" failures="%d">' % (len(cases), failed))
    for name, error in cases:
        report.write("<testcase name=%s>" % quoteattr(name))
        if error:
            report.write("<failure message=%s/>" % quoteattr(error))
        report.write("</testcase>")
    report.write("</testsuite>")
sys.exit(1 if failed else 0)
```

## 5. A profile

A profile holds what changes between runs. This one gives one value to one step:

`profiles/local.yaml`:

```yaml
name: Local
description: Greets with "Hello".
default: true

services:
  greeting-api:
    env:
      GREETING: Hello
```

## 6. Run it

Publish the suite to the local registry, from the repository root:

```bash
python scripts/push-to-zot.py --suites-dir my-suites
```

`--suites-dir` is the folder that *contains* `hello-api`. The UI shows it within a minute. Open **Suites**, choose **Hello API** and launch it with `local.yaml`. It ends **Healthy**, and the run's artifacts list the report with two passing tests.

## 7. Break the rule

In `tasks/greeting_api.py`, change the line marked `# the rule`:

```python
    if forecast(city) == "snow":  # the rule
```

Push again and launch. The suite ends **Failed**: `rain_warns` reports that London got no umbrella. That is the point of a suite — it goes red when the service stops doing what it promises. Put the line back.

## Next

- [Suite Authoring](suite-authoring.md): every kind of step.
- [Mocking](mocking.md): fallbacks, latency and state.
- [Profiles](profiles.md): secrets and per-step values.
- [Examples](examples.md): complete suites to read.
