#!/usr/bin/env python3
"""Fill a fresh BabelSuite install with the example content.

Three steps, each safe to repeat:

  1. wait for the OCI registry to answer
  2. push every examples/oci-suites and examples/oci-modules package into it
  3. install every examples/oci-plugins package into the platform settings file

It also writes a random JWT_SECRET into .env when that has none.

It touches no database and needs no running backend or session, so it can run
before the control plane has ever started. Run it again after editing anything
under examples/.
"""

import argparse
import pathlib
import secrets
import subprocess
import sys
import time
import urllib.error
import urllib.request

REPO_ROOT = pathlib.Path(__file__).resolve().parent.parent
SCRIPTS = REPO_ROOT / "scripts"


def ensure_jwt_secret(env_file: pathlib.Path) -> None:
    """Give .env a JWT_SECRET when it has none, so the server will start.

    A value that is set is never touched. The server refuses an empty one.
    """
    if not env_file.exists():
        print(f"no {env_file.name}: copy .env.example to .env first, or set JWT_SECRET yourself")
        return
    data = env_file.read_bytes().decode("utf-8")
    lines = data.split("\n")
    for index, line in enumerate(lines):
        key, separator, value = line.partition("=")
        if separator and key.strip() == "JWT_SECRET":
            if value.strip():
                return
            ending = "\r" if value.endswith("\r") else ""
            lines[index] = "JWT_SECRET=" + secrets.token_hex(32) + ending
            break
    else:
        lines.append("JWT_SECRET=" + secrets.token_hex(32))
    env_file.write_bytes("\n".join(lines).encode("utf-8"))
    print(f"wrote a random JWT_SECRET into {env_file.name}")


def wait_for_registry(url: str, timeout: float) -> bool:
    """Poll the OCI v2 endpoint until it answers.

    A 401 counts as ready: an authenticated registry is up, it just wants
    credentials, and that is a different problem from not being up.
    """
    deadline = time.time() + timeout
    probe = url.rstrip("/") + "/v2/"
    last = ""
    while time.time() < deadline:
        try:
            with urllib.request.urlopen(probe, timeout=5) as resp:
                print(f"registry ready at {url} (HTTP {resp.status})")
                return True
        except urllib.error.HTTPError as exc:
            if exc.code in (401, 403):
                print(f"registry ready at {url} (HTTP {exc.code} — needs credentials)")
                return True
            last = f"HTTP {exc.code}"
        except Exception as exc:  # connection refused, DNS, timeout
            last = type(exc).__name__
        time.sleep(2)
    print(f"registry at {url} did not answer within {timeout:.0f}s (last: {last})", file=sys.stderr)
    if ":5000" in url:
        print(
            "Something else may be using port 5000. On macOS that is usually AirPlay Receiver:\n"
            "turn it off in System Settings > General > AirDrop & Handoff. Every example pins\n"
            "localhost:5000, so the registry cannot move to another port.",
            file=sys.stderr,
        )
    return False


def run(label: str, argv: list[str]) -> bool:
    print(f"\n=== {label} ===", flush=True)
    result = subprocess.run([sys.executable, *argv], cwd=REPO_ROOT)
    if result.returncode != 0:
        print(f"! {label} failed (exit {result.returncode})", file=sys.stderr)
        return False
    return True


def require_pyyaml() -> bool:
    """push-to-zot.py and install-plugins.py import yaml; say so here, once, before they fail."""
    try:
        import yaml  # noqa: F401
    except ImportError:
        print(
            "PyYAML is not installed for this Python. Run:\n"
            f"  {sys.executable} -m pip install pyyaml\n"
            "(pip says 'externally-managed-environment'? Use a virtual environment:\n"
            "  python3 -m venv .venv && .venv/bin/pip install pyyaml && .venv/bin/python demo/bootstrap.py\n"
            " or skip Python: cd demo && docker compose --env-file ../.env --profile seed run --rm seed)",
            file=sys.stderr,
        )
        return False
    return True


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "--registry",
        default="http://localhost:5000",
        help="OCI registry to push into (default: http://localhost:5000)",
    )
    parser.add_argument(
        "--settings",
        default="configuration.yaml",
        help="platform settings file to install plugins into, relative to the repo root",
    )
    parser.add_argument("--wait", type=float, default=90.0, help="seconds to wait for the registry")
    parser.add_argument("--skip-suites", action="store_true", help="do not push suites or modules")
    parser.add_argument("--skip-plugins", action="store_true", help="do not install plugins")
    args = parser.parse_args()

    print(f"repo:     {REPO_ROOT}")
    print(f"registry: {args.registry}")
    print(f"settings: {args.settings}")

    ensure_jwt_secret(REPO_ROOT / ".env")

    if not require_pyyaml():
        return 1

    if not args.skip_suites:
        if not wait_for_registry(args.registry, args.wait):
            return 1
        if not run("push suites and modules", [str(SCRIPTS / "push-to-zot.py"), "--registry", args.registry]):
            return 1

    if not args.skip_plugins:
        if not run("install plugins", [str(SCRIPTS / "install-plugins.py"), "--settings", args.settings]):
            return 1

    print(
        "\nDone. Next:\n"
        "  cd backend  && go run ./cmd/server\n"
        "  cd frontend && npm install && npm run dev\n"
        "\nA running backend re-reads the catalog within a minute. Removing any\n"
        "babel-sidecar-* container makes the APISIX sidecar reload changed plugin Lua."
    )
    return 0


if __name__ == "__main__":
    sys.exit(main())
