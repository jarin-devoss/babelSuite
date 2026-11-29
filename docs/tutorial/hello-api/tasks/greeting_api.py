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
