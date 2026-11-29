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
