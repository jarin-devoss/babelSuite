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
