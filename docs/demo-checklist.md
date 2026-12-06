---
title: Trying the demo on a new computer
---

# Trying the demo on a new computer

[Back to index](index.md)

The demo's commands are checked in CI on Linux, x86 and ARM. Everything else (Windows, macOS, a computer with its own Python or MongoDB) is checked by a person, with this list, before a release, and by anyone who hits a problem and wants to know whether it is known.

## The check

On a computer that is not the one you develop on, with Docker running:

1. Clone the repository. Do not copy a working `.env`, `configuration.yaml` or `node_modules`.
2. Follow [Getting Started](getting-started.md) exactly as written, copying the commands.
3. Sign in at `http://localhost:5173` and launch `gateway-check` with the `local.yaml` profile. It ends **Healthy** in under a minute.
4. Write down every command that needed a change, and what the change was.

Good places to run it: a Windows PC with Docker Desktop, a Mac (Intel and Apple Silicon), a Linux machine, and the `babelsuite-agent` VirtualBox VM.

## Known traps

| What you see | Cause | Fix |
|---|---|---|
| `python: command not found` | macOS and recent Ubuntu have `python3` only | use `python3` and `python3 -m pip` |
| `ModuleNotFoundError: No module named 'yaml'`, or the bootstrap says PyYAML is missing | PyYAML is not installed for that Python | `python -m pip install pyyaml`, or run the seed container: `cd demo && docker compose --env-file ../.env --profile seed run --rm seed` |
| `externally-managed-environment` from pip | recent Debian, Ubuntu and Homebrew refuse to install into the system Python | `python3 -m venv .venv && .venv/bin/pip install pyyaml`, then run `.venv/bin/python demo/bootstrap.py` |
| `couldn't find env file` from `docker compose` | `.env` does not exist yet | `cp .env.example .env` first |
| the registry does not answer on `localhost:5000` | on a Mac, AirPlay Receiver holds port 5000 | System Settings > General > AirDrop & Handoff > turn AirPlay Receiver off. The examples pin `localhost:5000`, so the registry cannot move |
| the registry container is slow or refused to start on Apple Silicon or ARM Linux | the image is built per CPU; the default is amd64 | set `DEMO_ZOT_ARCH=arm64` in `.env` before `docker compose up` |
| the server runs but sees none of the demo's data, or fails to sign in | a MongoDB that was already on the computer (a Windows service, Homebrew) holds `localhost:27017` and wins over the demo's container | set `DEMO_MONGO_PORT=27018` and `MONGO_URI=mongodb://localhost:27018` in `.env`, together |
| on Linux, `configuration.yaml` or `.env` is owned by root after the seed container | the container runs as root | set `DEMO_UID` and `DEMO_GID` to `id -u` and `id -g` in `.env` before running it |
| a step fails with `unable to verify the first certificate` inside a container | an antivirus that scans HTTPS replaces certificates, and containers do not trust its CA | turn the HTTPS scanning off for the run |
| a script in a suite fails with `\r: command not found` or a stray `^M` | the files were checked out with Windows line endings | the repository's `.gitattributes` makes a fresh clone LF; for an old checkout, `git add --renormalize .` and check out again |
| the UI answers but the server does not | another program answered on port 8090 first | stop it, and wait for `babelsuite server listening` in the server's own log |

More: [Troubleshooting](troubleshooting.md).
