#!/usr/bin/env python3
"""Follow docs/getting-started.md as written, and fail if it does not work.

The commands come from the page's marked blocks, so what is tested is what a
reader copies. Then the first-suite tutorial's finished files are run, and run
again with their rule broken, which must fail.

It writes .env and starts containers, so it runs only on a checkout without a
.env: CI, or a fresh clone.
"""

import importlib.util
import os
import pathlib
import re
import shutil
import subprocess
import sys
import tempfile
import time
import urllib.request

REPO = pathlib.Path(__file__).resolve().parent.parent
PAGE = REPO / "docs" / "getting-started.md"
TUTORIAL = REPO / "docs" / "tutorial"
SERVER = "http://localhost:8090"
UI = "http://localhost:5173"


def block(name):
    """The shell block that follows <!-- quick-start:name --> on the page."""
    text = PAGE.read_text(encoding="utf-8").replace("\r\n", "\n")
    match = re.search(r"<!-- quick-start:%s -->\n```bash\n(.*?)\n```" % name, text, re.S)
    if not match:
        sys.exit("getting-started.md has no %s block" % name)
    return match.group(1)


def shell(commands, **options):
    # By path: on Windows a bare "bash" can be another system's shell.
    return subprocess.Popen([shutil.which("bash") or "bash", "-e", "-c", commands], cwd=REPO, **options)


def wait(what, url, process, timeout):
    deadline = time.time() + timeout
    while time.time() < deadline:
        if process.poll() is not None:
            sys.exit("%s stopped (exit %s) before it answered" % (what, process.returncode))
        try:
            with urllib.request.urlopen(url, timeout=5) as reply:
                if reply.status == 200:
                    print("%s answers at %s" % (what, url), flush=True)
                    return
        except OSError:
            pass
        time.sleep(3)
    sys.exit("%s did not answer at %s within %ds" % (what, url, timeout))


def expect(sweep, suite, profile, want, timeout=300):
    ended, _, uncollected, execution, _ = sweep.run(suite, profile, timeout)
    print("%s (%s) ended %s, want %s: %s" % (suite, profile, ended, want, execution), flush=True)
    if ended != want:
        sys.exit("%s ended %s, want %s" % (suite, ended, want))
    if want == "Healthy" and uncollected:
        sys.exit("%s did not collect: %s" % (suite, ", ".join(uncollected)))


def push(suites_dir):
    subprocess.run([sys.executable, "scripts/push-to-zot.py", "--suites-dir", str(suites_dir), "--sync", SERVER],
                   cwd=REPO, check=True)


def env_file():
    values = {}
    for line in (REPO / ".env").read_text(encoding="utf-8").splitlines():
        key, separator, value = line.partition("=")
        if separator and not key.startswith("#"):
            values[key.strip()] = value.strip()
    return values


def main():
    if (REPO / ".env").exists():
        sys.exit("this overwrites .env: run it on a fresh clone")
    if shell(block("setup")).wait() != 0:
        sys.exit("the setup block failed")

    processes = []
    try:
        server = shell(block("server"), start_new_session=True)
        processes.append(server)
        wait("the server", SERVER + "/readyz/catalog", server, 600)
        ui = shell(block("ui"), start_new_session=True)
        processes.append(ui)
        wait("the UI", UI, ui, 600)

        settings = env_file()
        os.environ.update(ADMIN_EMAIL=settings["ADMIN_EMAIL"], ADMIN_PASSWORD=settings["ADMIN_PASSWORD"])
        spec = importlib.util.spec_from_file_location("sweep", REPO / "scripts" / "sweep-examples.py")
        sweep = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(sweep)
        sweep.sign_in()

        expect(sweep, "gateway-check", "local.yaml", "Healthy")

        push(TUTORIAL)
        expect(sweep, "hello-api", "local.yaml", "Healthy")
        with tempfile.TemporaryDirectory() as folder:
            broken = pathlib.Path(folder) / "hello-api"
            shutil.copytree(TUTORIAL / "hello-api", broken)
            service = broken / "tasks" / "greeting_api.py"
            text = service.read_text(encoding="utf-8")
            if '== "rain":  # the rule' not in text:
                sys.exit("the tutorial's rule line is not where its page says")
            service.write_text(text.replace('== "rain":  # the rule', '== "snow":  # the rule'), encoding="utf-8")
            push(folder)
            expect(sweep, "hello-api", "local.yaml", "Failed")
        push(TUTORIAL)
        print("the quick start and the tutorial work as written")
    finally:
        for process in processes:
            if process.poll() is None:
                if os.name == "nt":
                    subprocess.run(["taskkill", "/T", "/F", "/PID", str(process.pid)], capture_output=True)
                else:
                    os.killpg(process.pid, 15)


if __name__ == "__main__":
    main()
