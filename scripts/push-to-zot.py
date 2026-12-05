#!/usr/bin/env python3
"""Push the bundled example suites to a local Zot registry as OCI artifacts.

Each examples/oci-suites/<name>/metadata.yaml declares repository and tags
(each module's module.yaml does the same). The suite directory is packed into a single gzipped tar layer, which
is what catalogSuiteReader.pullOCIFiles expects to find as the manifest's first
layer.
"""

import argparse
import gzip
import hashlib
import http.cookiejar
import io
import json
import os
import pathlib
import sys
import tarfile
import urllib.error
import urllib.request

import yaml

CONFIG_MEDIA_TYPE = "application/vnd.oci.image.config.v1+json"
LAYER_MEDIA_TYPE = "application/vnd.oci.image.layer.v1.tar+gzip"
MANIFEST_MEDIA_TYPE = "application/vnd.oci.image.manifest.v1+json"

# Files packed with their line endings made LF.
TEXT_SUFFIXES = {".star", ".py", ".sh", ".yaml", ".yml", ".md", ".cue", ".proto", ".wsdl", ".xml", ".json", ".txt", ".js", ".ts", ".lua", ".sql", ".toml", ".cfg", ".ini", ".html", ".css"}

REPO_ROOT = pathlib.Path(__file__).resolve().parent.parent
SUITES_DIR = REPO_ROOT / "examples" / "oci-suites"
MODULES_DIR = REPO_ROOT / "examples" / "oci-modules"

# Packed into the layer; everything else in a suite dir is build/editor noise.
SKIP_DIRS = {".git", "__pycache__", "node_modules", ".venv"}


def digest_of(data: bytes) -> str:
    return "sha256:" + hashlib.sha256(data).hexdigest()


def request(method: str, url: str, *, data=None, headers=None):
    req = urllib.request.Request(url, data=data, method=method)
    for key, value in (headers or {}).items():
        req.add_header(key, value)
    return urllib.request.urlopen(req)


def pack_suite(suite_dir: pathlib.Path) -> bytes:
    """Gzipped tar of the suite directory, paths relative to the suite root."""
    raw = io.BytesIO()
    with tarfile.open(fileobj=raw, mode="w") as tar:
        for path in sorted(suite_dir.rglob("*")):
            if not path.is_file():
                continue
            if any(part in SKIP_DIRS for part in path.relative_to(suite_dir).parts):
                continue
            arcname = str(path.relative_to(suite_dir)).replace("\\", "/")
            if path.suffix.lower() in TEXT_SUFFIXES:
                # A checkout with Windows line endings must not reach a Linux container
                # as a carriage return at the end of every line of a script.
                data = path.read_bytes().replace(b"\r\n", b"\n")
                info = tar.gettarinfo(str(path), arcname)
                info.size = len(data)
                tar.addfile(info, io.BytesIO(data))
            else:
                tar.add(path, arcname=arcname)
    # mtime=0 keeps the digest stable across runs so repeated pushes are no-ops.
    return gzip.compress(raw.getvalue(), mtime=0)


def blob_exists(registry: str, repository: str, digest: str) -> bool:
    try:
        request("HEAD", f"{registry}/v2/{repository}/blobs/{digest}")
        return True
    except urllib.error.HTTPError as exc:
        if exc.code == 404:
            return False
        raise


def upload_blob(registry: str, repository: str, payload: bytes) -> str:
    digest = digest_of(payload)
    if blob_exists(registry, repository, digest):
        return digest

    with request("POST", f"{registry}/v2/{repository}/blobs/uploads/") as resp:
        location = resp.headers["Location"]
    if location.startswith("/"):
        location = registry + location
    separator = "&" if "?" in location else "?"

    request(
        "PUT",
        f"{location}{separator}digest={digest}",
        data=payload,
        headers={"Content-Type": "application/octet-stream"},
    )
    return digest


def push(registry: str, repository: str, tags, layer: bytes) -> None:
    config = json.dumps({"architecture": "amd64", "os": "linux"}).encode()
    config_digest = upload_blob(registry, repository, config)
    layer_digest = upload_blob(registry, repository, layer)

    manifest = json.dumps(
        {
            "schemaVersion": 2,
            "mediaType": MANIFEST_MEDIA_TYPE,
            "config": {
                "mediaType": CONFIG_MEDIA_TYPE,
                "digest": config_digest,
                "size": len(config),
            },
            "layers": [
                {
                    "mediaType": LAYER_MEDIA_TYPE,
                    "digest": layer_digest,
                    "size": len(layer),
                }
            ],
        }
    ).encode()

    for tag in tags:
        request(
            "PUT",
            f"{registry}/v2/{repository}/manifests/{tag}",
            data=manifest,
            headers={"Content-Type": MANIFEST_MEDIA_TYPE},
        )
        print(f"  pushed {repository}:{tag}")


def sync_backend(url: str, registry: str) -> None:
    """Ask a running backend to re-read its registries, so what was just pushed is
    found without restarting it. Signs in as the admin (ADMIN_EMAIL and
    ADMIN_PASSWORD from the environment) and syncs the registry that serves
    `registry`.
    """
    email, password = os.environ.get("ADMIN_EMAIL", ""), os.environ.get("ADMIN_PASSWORD", "")
    if not email or not password:
        print("! --sync needs ADMIN_EMAIL and ADMIN_PASSWORD in the environment", file=sys.stderr)
        return
    jar = http.cookiejar.CookieJar()
    opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar))

    def call(method, path, body=None, token=None):
        request = urllib.request.Request(url.rstrip("/") + path, method=method,
                                         data=None if body is None else json.dumps(body).encode())
        request.add_header("Content-Type", "application/json")
        if token:
            request.add_header("Authorization", "Bearer " + token)
        else:
            for cookie in jar:
                if cookie.name == "csrf_token":
                    request.add_header("X-CSRF-Token", cookie.value)
        with opener.open(request, timeout=120) as response:
            return json.loads(response.read() or b"{}")

    try:
        call("GET", "/api/v1/auth/config")  # sets the CSRF cookie
        token = call("POST", "/api/v1/auth/sign-in", {"email": email, "password": password}).get("token")
        settings = call("GET", "/api/v1/platform-settings", token=token)
        host = registry.replace("http://", "").replace("https://", "")
        for entry in settings.get("registries", []):
            if host in entry.get("registryUrl", ""):
                call("POST", "/api/v1/platform-settings/registries/%s/sync" % entry["registryId"], token=token)
                print(f"synced registry {entry['registryId']} on {url}")
                return
        print(f"! no registry of {url} serves {registry}", file=sys.stderr)
    except (urllib.error.URLError, OSError) as exc:
        print(f"! could not sync {url}: {exc}", file=sys.stderr)


def read_package_file(path, want):
    """A suite's metadata.yaml or a module's module.yaml. It must start `babelsuite: <want>`;
    a file in any other shape is an error naming it, never a package that is quietly skipped."""
    doc = yaml.safe_load(path.read_text(encoding="utf-8"))
    found = doc.get("babelsuite") if isinstance(doc, dict) else None
    if found != want:
        raise ValueError(f"{path}: the first line must be `babelsuite: {want}` (found {found!r})")
    return doc


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--sync", metavar="BACKEND_URL", help="after pushing, ask this running backend to re-read its registries (needs ADMIN_EMAIL and ADMIN_PASSWORD in the environment), so it finds the push without a restart")
    parser.add_argument("--registry", default="http://localhost:5000")
    parser.add_argument("--suite", action="append", help="only push these suite ids")
    parser.add_argument(
        "--suites-dir",
        type=pathlib.Path,
        default=SUITES_DIR,
        help="folder holding <name>/metadata.yaml suite packages (default: examples/oci-suites). "
        "When set to anything else, the example modules are not pushed.",
    )
    args = parser.parse_args()

    registry = args.registry.rstrip("/")

    suites_dir = args.suites_dir.resolve()
    if not suites_dir.is_dir():
        print(f"no suites at {suites_dir}", file=sys.stderr)
        return 1

    pushed = 0
    manifests = sorted(suites_dir.glob("*/metadata.yaml"))
    if suites_dir == SUITES_DIR.resolve():
        manifests += sorted(MODULES_DIR.glob("*/module.yaml"))
    for metadata_path in manifests:
        suite_dir = metadata_path.parent
        if args.suite and suite_dir.name not in args.suite:
            continue

        want = "module/v1" if metadata_path.name == "module.yaml" else "suite/v1"
        try:
            spec = read_package_file(metadata_path, want)
        except ValueError as exc:
            print(f"error: {exc}", file=sys.stderr)
            return 1
        repository = str(spec.get("repository", "")).strip()
        tags = [str(t).strip() for t in (spec.get("tags") or []) if str(t).strip()]
        if not repository or not tags:
            print(f"error: {metadata_path}: `repository` and `tags` are both needed to publish", file=sys.stderr)
            return 1

        # repository is registry-qualified (localhost:5000/team/name); the
        # /v2/ API wants only the path after the host.
        _, _, repo_path = repository.partition("/")
        if not repo_path:
            print(f"! {suite_dir.name}: repository {repository!r} has no path, skipped")
            continue

        print(f"{suite_dir.name} -> {repo_path}")
        try:
            push(registry, repo_path, tags, pack_suite(suite_dir))
            pushed += 1
        except urllib.error.HTTPError as exc:
            print(f"  failed: {exc.code} {exc.reason} {exc.read()[:200]!r}", file=sys.stderr)
        except urllib.error.URLError as exc:
            print(f"  failed: {exc.reason}", file=sys.stderr)
            return 1

    print(f"\npushed {pushed} suite(s) to {registry}")
    if args.sync:
        sync_backend(args.sync, registry)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
