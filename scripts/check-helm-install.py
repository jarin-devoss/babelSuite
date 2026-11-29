#!/usr/bin/env python3
"""Check an installed chart with two replicas: one control plane runs, the
other stands by, an admin can sign in, and the standby takes over.

Run after helm install bs ... in the current kubectl context.
"""

import http.cookiejar
import json
import subprocess
import sys
import time
import urllib.error
import urllib.request

SELECTOR = "app.kubernetes.io/instance=bs"
EMAIL, PASSWORD = "admin@example.com", "A-long-passw0rd-1"


def kubectl(*args):
    return subprocess.run(["kubectl", *args], check=True, capture_output=True, text=True).stdout


def pods():
    """name -> whether it is Ready, of the control plane's pods not being deleted."""
    items = json.loads(kubectl("get", "pods", "-l", SELECTOR, "-o", "json"))["items"]
    return {
        pod["metadata"]["name"]: any(c["type"] == "Ready" and c["status"] == "True" for c in pod.get("status", {}).get("conditions", []))
        for pod in items
        if "deletionTimestamp" not in pod["metadata"] and pod.get("status", {}).get("phase") != "Succeeded"
    }


def wait_for_one_ready(what, timeout=600):
    deadline = time.time() + timeout
    while time.time() < deadline:
        current = pods()
        ready = [name for name, is_ready in current.items() if is_ready]
        if len(current) == 2 and len(ready) == 1:
            print("%s: %s is ready, of %s" % (what, ready[0], sorted(current)))
            return ready[0], next(name for name in current if name != ready[0])
        time.sleep(5)
    sys.exit("%s: did not reach one ready pod of two; pods: %s" % (what, pods()))


class Forward:
    """kubectl port-forward to a pod, for as long as the block runs."""

    def __init__(self, pod, port):
        self.pod, self.port = pod, port

    def __enter__(self):
        self.process = subprocess.Popen(["kubectl", "port-forward", "pod/" + self.pod, "%d:8090" % self.port],
                                        stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        for _ in range(60):
            if call(self.port, "/healthz")[0] == 200:
                return self.port
            time.sleep(1)
        sys.exit("could not reach " + self.pod)

    def __exit__(self, *_):
        self.process.terminate()
        self.process.wait()


def call(port, path, body=None, opener=None, headers=None):
    request = urllib.request.Request("http://127.0.0.1:%d%s" % (port, path),
                                     data=json.dumps(body).encode() if body is not None else None,
                                     headers=dict({"Content-Type": "application/json"}, **(headers or {})))
    try:
        with (opener.open if opener else urllib.request.urlopen)(request, timeout=20) as reply:
            return reply.status, reply.read().decode()
    except urllib.error.HTTPError as error:
        return error.code, error.read().decode()
    except OSError as error:
        return 0, str(error)


def sign_in(port):
    jar = http.cookiejar.CookieJar()
    opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar))
    call(port, "/api/v1/auth/config", opener=opener)
    token = next((cookie.value for cookie in jar if cookie.name == "csrf_token"), "")
    status, reply = call(port, "/api/v1/auth/sign-in", {"email": EMAIL, "password": PASSWORD},
                         opener=opener, headers={"X-CSRF-Token": token})
    if status != 200:
        sys.exit("sign-in = %s %s" % (status, reply[:200]))
    print("signed in as", EMAIL)


def main():
    running, standby = wait_for_one_ready("after install")
    with Forward(standby, 18091) as port:
        status, reply = call(port, "/readyz")
        if status != 503 or "standby" not in reply:
            sys.exit("the other pod is not standing by: %s %s" % (status, reply[:200]))
        print("the other stands by:", reply.strip())
    with Forward(running, 18090) as port:
        sign_in(port)

    kubectl("delete", "pod", running, "--wait=false")
    took_over, _ = wait_for_one_ready("after deleting the running pod", timeout=300)
    if took_over != standby:
        print("note: %s took over rather than %s" % (took_over, standby))
    with Forward(took_over, 18092) as port:
        sign_in(port)
    print("the chart installs, and a standby takes over")


if __name__ == "__main__":
    main()
