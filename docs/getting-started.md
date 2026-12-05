---
title: Getting Started
---

# Getting Started

[Back to index](index.md)

## What You Run

BabelSuite has three primary executables:

| Binary | Path | Purpose |
|--------|------|---------|
| `babelsuite` server | `backend/cmd/server` | Control plane API (port 8090) |
| `babelsuite` agent | `backend/cmd/agent` | Remote worker (port 8091) |
| `babelctl` | `backend/cmd/ctl` | CLI client |

The frontend lives in `frontend/` and runs as a separate Vite dev server on port 5173.

## Quick Start

From a clean checkout to a run that passes. Every command in a marked block is run by CI on every change to this page, so what you copy is what is tested.

### 1. Install

- **Docker**, running
- **Go** 1.26 or later
- **Node.js** 20.19 or later
- **Python** 3 with PyYAML (`python -m pip install pyyaml`)

### 2. Set up

From the repository root:

<!-- quick-start:setup -->
```bash
cp .env.example .env
docker compose --env-file .env -f demo/docker-compose.yml up -d
python -m pip install pyyaml
python demo/bootstrap.py
```

This starts MongoDB, Redis and a local registry, writes a random `JWT_SECRET` into `.env`, and loads the example suites, modules and plugins. See [the demo](demo.md) for what runs where.

!!! tip "On another machine"
    - **`python` not found** (macOS, Ubuntu): use `python3`, and `python3 -m pip`.
    - **`externally-managed-environment`** from pip (recent Debian, Ubuntu, Homebrew): install PyYAML in a virtual environment, `python3 -m venv .venv && .venv/bin/pip install pyyaml`, and run `.venv/bin/python demo/bootstrap.py`. Or skip Python altogether: `cd demo && docker compose --env-file ../.env --profile seed run --rm seed`.
    - **Apple Silicon or ARM Linux:** set `DEMO_ZOT_ARCH=arm64` in `.env` before `docker compose up`, so the registry runs natively.
    - **A MongoDB is already running on this computer** (a Windows service, Homebrew): its port 27017 wins over the demo's for `localhost`, so the server would talk to it. Set `DEMO_MONGO_PORT=27018` and `MONGO_URI=mongodb://localhost:27018` in `.env`, together, before `docker compose up`.
    - **Port 5000 is taken** (macOS AirPlay Receiver): turn it off in System Settings > General > AirDrop & Handoff. The examples pin `localhost:5000`, so the registry cannot move.

### 3. Start the server

<!-- quick-start:server -->
```bash
cd backend
go run ./cmd/server
```

Wait for `babelsuite server listening`. The first start compiles, which takes a while.

### 4. Start the UI

In a second terminal, from the repository root:

<!-- quick-start:ui -->
```bash
cd frontend
npm install
npm run dev
```

### 5. Run a suite

Open `http://localhost:5173` and sign in as `admin@babelsuite.test` with the password `admin`, both from `.env`. The UI says the password is weak; change it, or set your own in `.env` before the first start.

Open **Suites**, choose `gateway-check`, and launch it with the `local.yaml` profile. It ends **Healthy** in under a minute: one mock, and one test step that reaches it.

![A healthy gateway-check run with its logs and topology panel](images/live-execution-healthy.png)

Next: [write your first suite](first-suite.md).

## What You Run

BabelSuite has three executables, and the UI:

| Binary | Path | Purpose |
|--------|------|---------|
| `babelsuite` server | `backend/cmd/server` | Control plane API (port 8090) |
| `babelsuite` agent | `backend/cmd/agent` | Remote worker (port 8091) |
| `babelctl` | `backend/cmd/ctl` | CLI client |

The frontend lives in `frontend/` and runs as a Vite dev server on port 5173.

## Other Setups

- **PostgreSQL instead of MongoDB:** set `DB_DRIVER=postgres` and `POSTGRES_URL=postgres://user:password@host:5432/babelsuite`. The schema is created at startup. See [Configuration](configuration.md#datastore).
- **A remote worker:** `go run ./cmd/agent` from `backend/`. See [Agents](agents.md).
- **Your own registry:** see [Examples](examples.md).

Keep `VITE_API_URL=/` locally. An absolute URL makes the API cross-origin, the browser drops the `csrf_token` cookie, and sign-in fails with 403.

## Things To Try

1. Open `/catalog` to browse registry-discovered packages.
2. Open `/profiles` to view a suite's launch profiles.
3. Watch live events and logs on `/executions/:executionId`.
4. Open `/environments` to see what a run created.

Launching asks three questions: which suite, which profile, which backend.

![The new execution dialog: suite, profile and backend selection over the recent runs list](images/new-execution.png)

The [examples](examples.md) are ordered from the simplest to the most composed.
