#!/usr/bin/env python3
"""Immutable Desktop catalogue, conditional R2 delivery and FlareRelease API promotion."""

import argparse
import base64
from concurrent.futures import ThreadPoolExecutor
from datetime import datetime
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import sys
import tempfile
import subprocess
from urllib.error import HTTPError
from urllib.parse import quote, urlparse
from urllib.request import Request, urlopen

sys.dont_write_bytecode = True
ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "tools/package"))
import desktop as package  # noqa: E402 - repository tool path

TARGETS = sorted(package.TARGETS)
MAX_UPDATER_SIZE = 512 << 20
MAX_UPDATER_TOTAL_SIZE = 640 << 20
# AppImage.tar.gz is the package-manager archive. update.tar.gz is the native SDK archive.
FORMATS = {
    "darwin": {"dmg", "app.tar.gz"},
    "windows": {"setup.exe", "portable.zip", "update.tar.gz"},
    "linux": {
        "deb",
        "rpm",
        "archlinux",
        "AppImage",
        "AppImage.tar.gz",
        "update.tar.gz",
    },
}


def save(path, data):
    Path(path).write_text(json.dumps(data, indent=2, sort_keys=True) + "\n")


def safe_base(value, fixture=False):
    parsed = urlparse(value)
    if (
        parsed.username
        or parsed.password
        or parsed.query
        or parsed.fragment
        or not parsed.hostname
    ):
        raise ValueError("unsafe service URL")
    if parsed.scheme != "https" and not (
        fixture and parsed.scheme == "http" and parsed.hostname == "127.0.0.1"
    ):
        raise ValueError("service must use HTTPS")
    return value.rstrip("/")


def load(manifest, production=True):
    manifest = Path(manifest).resolve()
    m = json.loads(manifest.read_text())
    if (
        m.get("schema") != 1
        or m.get("product") != "desktop"
        or not package.cli.SEMVER.fullmatch(m.get("version", ""))
        or type(m.get("build_number")) is not int
        or not 1 <= m["build_number"] <= 999999999
    ):
        raise ValueError("invalid Desktop catalogue identity")
    if production and (m.get("development") or not m.get("source_clean")):
        raise ValueError("production requires clean accepted inputs")
    if not re.fullmatch("[a-f0-9]{40}", m.get("source_sha", "")) or not re.fullmatch(
        "[a-f0-9]{64}", m.get("cli_manifest_sha256", "")
    ):
        raise ValueError("invalid immutable source or CLI lock")
    slots = set()
    for a in m["artifacts"]:
        target, kind = a["target"], a["format"]
        if (
            target not in TARGETS
            or kind not in FORMATS[target.split("-")[0]]
            or (target, kind) in slots
        ):
            raise ValueError("invalid or duplicate catalogue slot")
        slots.add((target, kind))
        p = package.cli.checked_file(manifest.parent, a["file"], a["sha256"])
        if p.stat().st_size != a["size"]:
            raise ValueError("catalogue size mismatch")
        if production:
            acceptance = a["acceptance"]
            if (
                acceptance.get("native_identity") is not True
                or acceptance.get("shared_configuration_api") is not True
            ):
                raise ValueError("missing native identity acceptance")
            if target.startswith("darwin-") and acceptance.get("macos_minimum") != package.macos_minimum():
                raise ValueError("invalid macOS minimum version acceptance: " + target)
            if target.startswith("darwin-") and not a.get("signed"):
                raise ValueError("missing production code signature")
            if target.startswith("darwin-") and not a.get("notarized"):
                raise ValueError("missing Apple notarization")
            if a["updater"]:
                if not a.get("signature") or not m.get("update_public_key"):
                    raise ValueError("missing native updater key/signature")
                package.run(
                    [
                        "go",
                        "run",
                        "./tools/release/update-sign",
                        "-verify",
                        "-public-key",
                        m["update_public_key"],
                        "-signature",
                        a["signature"],
                        "-file",
                        p,
                    ]
                )
    expected = {(t, f) for t in TARGETS for f in FORMATS[t.split("-")[0]]}
    if slots != expected:
        raise ValueError("incomplete six-target package catalogue")
    return manifest, m


def acquire(args):
    if not str(args.run_id).isdigit():
        raise ValueError("invalid candidate run ID")
    if args.source_sha and not args.current_artifacts:
        raise ValueError("--source-sha is supported only with --current-artifacts")
    repo = "UniClipboard/UniClipboard"

    def gh(*argv):
        return subprocess.check_output(["gh", *map(str, argv)], text=True).strip()

    run = json.loads(gh("api", f"repos/{repo}/actions/runs/{args.run_id}"))
    workflow_name = "release-cli.yml" if args.current_artifacts else "build-desktop.yml"
    workflow = json.loads(gh("api", f"repos/{repo}/actions/workflows/{workflow_name}"))
    if (
        run.get("workflow_id") != workflow["id"]
        or run.get("repository", {}).get("full_name") != repo
    ):
        raise ValueError("candidate is not a successful canonical repository build")
    if args.current_artifacts:
        if (str(run["id"]), run["head_sha"]) != (
            os.environ.get("GITHUB_RUN_ID"),
            os.environ.get("GITHUB_SHA"),
        ):
            raise ValueError("in-run candidate must belong to this workflow and source")
    elif run.get("conclusion") != "success":
        raise ValueError("candidate is not a successful canonical repository build")
    expected_source = run["head_sha"]
    if args.source_sha:
        if not re.fullmatch(r"[0-9a-f]{40}", args.source_sha):
            raise ValueError("invalid source SHA")
        if args.source_sha != run["head_sha"]:
            compare = json.loads(
                gh("api", f"repos/{repo}/compare/{args.source_sha}...{run['head_sha']}")
            )
            if (
                compare.get("status") not in ("identical", "ahead")
                or compare.get("behind_by") != 0
            ):
                raise ValueError(
                    "candidate source is not an ancestor of workflow head"
                )
        expected_source = args.source_sha
    output = package.fresh_output(args.output)
    import tempfile

    with tempfile.TemporaryDirectory(
        prefix=".desktop-candidate-", dir=output.parent
    ) as temporary:
        work = Path(temporary) / "packages"
        if args.current_artifacts:
            shutil.move(args.current_artifacts, work)
        else:
            work.mkdir()
            gh(
                "run",
                "download",
                args.run_id,
                "--repo",
                repo,
                "--pattern",
                "desktop-*",
                "--dir",
                work,
            )
        targets = set()
        slots = set()
        for path in work.rglob("artifacts.json"):
            m = package.cli.read_json(path)
            if (
                m["source_sha"] != expected_source
                or not m["source_clean"]
                or m["development"]
            ):
                raise ValueError("candidate source disagrees with successful workflow")
            targets.add(m["target"])
            for item in m["artifacts"]:
                slot = (m["target"], item["format"])
                if slot in slots:
                    raise ValueError("duplicate candidate target/format")
                slots.add(slot)
                package.cli.checked_file(path.parent, item["file"], item["sha256"])
        if slots != {(t, f) for t in TARGETS for f in FORMATS[t.split("-")[0]]}:
            raise ValueError("candidate lacks the complete 22-artifact matrix")
        if targets != set(TARGETS):
            raise ValueError("candidate does not contain six accepted native targets")
        save(
            work / "acquisition.json",
            {
                "run_id": int(args.run_id),
                "source_sha": expected_source,
                "created_at": run["created_at"],
                "repository": repo,
            },
        )
        work.rename(output)
    print(output)


def assemble(args):
    output = package.fresh_output(args.output)
    record = package.cli.metadata(args.metadata, "desktop")
    artifacts, identity, source_clean = [], None, True
    for path in sorted(Path(args.input).rglob("artifacts.json")):
        m = package.cli.read_json(path)
        if m.get("schema") != 1 or m.get("product") != "desktop":
            raise ValueError("invalid Desktop package record")
        key = (
            m["version"],
            m["build_number"],
            m["source_sha"],
            m["cli"]["manifest_sha256"],
        )
        if identity is not None and key != identity:
            raise ValueError("mixed Desktop or CLI identity")
        identity = key
        if (
            key[:2] != (record["version"], record["build_number"])
            or key[3] != record["cli_manifest_sha256"]
        ):
            raise ValueError("catalogue differs from selected product metadata")
        source_clean = source_clean and m["source_clean"] and not m["development"]
        for a in m["artifacts"]:
            source = package.cli.checked_file(path.parent, a["file"], a["sha256"])
            updater = a["format"] == (
                "app.tar.gz" if m["target"].startswith("darwin-") else "update.tar.gz"
            )
            artifacts.append(
                dict(
                    a,
                    target=m["target"],
                    updater=updater,
                    acceptance=m["acceptance"],
                    file=a["file"],
                    _source=source,
                )
            )
    if identity is None:
        raise ValueError("empty package catalogue")
    output.mkdir()
    try:
        for a in artifacts:
            destination = output / a["file"]
            if destination.exists():
                raise ValueError("duplicate immutable filename")
            destination.parent.mkdir(exist_ok=True)
            shutil.copyfile(a.pop("_source"), destination)
        manifest = output / "release-manifest.json"
        acquisition_path = Path(args.input) / "acquisition.json"
        acquisition = (
            package.cli.read_json(acquisition_path) if acquisition_path.exists() else {}
        )
        if acquisition and acquisition.get("source_sha") != identity[2]:
            raise ValueError("acquisition disagrees with package source")
        save(
            manifest,
            {
                "published_at": acquisition.get("created_at"),
                "schema": 1,
                "product": "desktop",
                "version": identity[0],
                "build_number": identity[1],
                "source_sha": identity[2],
                "cli_manifest_sha256": identity[3],
                "source_clean": source_clean,
                "development": args.development,
                "update_public_key": record.get("update_public_key", ""),
                "artifacts": artifacts,
            },
        )
        load(manifest, not args.development)
    except BaseException:
        shutil.rmtree(output)
        raise
    print(manifest)


def request(base, path, body=None, access=False, token=None, fixture=False):
    if fixture:
        parsed = urlparse(base)
        if (
            parsed.username is not None
            or parsed.password is not None
            or parsed.params
            or parsed.query
            or parsed.fragment
            or parsed.scheme != "http"
            or parsed.hostname != "127.0.0.1"
            or parsed.path not in ("", "/")
        ):
            raise ValueError("fixture requires loopback http://127.0.0.1 URL")
    headers = {
        "Accept": "application/json",
        "Cache-Control": "no-cache",
        "User-Agent": "UniClipboard-Release",
    }
    if access:
        for env, header in [
            ("CF_ACCESS_CLIENT_ID", "CF-Access-Client-Id"),
            ("CF_ACCESS_CLIENT_SECRET", "CF-Access-Client-Secret"),
        ]:
            if not os.environ.get(env):
                raise ValueError("Cloudflare Access service credentials are required")
            headers[header] = os.environ[env]
    if token:
        headers["Authorization"] = "Bearer " + token
    data = None if body is None else json.dumps(body).encode()
    if data is not None:
        headers["Content-Type"] = "application/json"
    req = Request(base + path, data=data, headers=headers)
    # Never forward Access credentials through redirects.
    import urllib.request

    class NoRedirect(urllib.request.HTTPRedirectHandler):
        def redirect_request(self, *args, **kwargs):
            return None

    handlers = (
        [urllib.request.ProxyHandler({}), NoRedirect] if fixture else [NoRedirect]
    )
    with urllib.request.build_opener(*handlers).open(req, timeout=60) as response:
        data = response.read((2 << 20) + 1)
    if len(data) > 2 << 20:
        raise ValueError("release API response exceeds limit")
    return json.loads(data)


def check_contract(admin, public):
    c = request(admin, "/api/contract", access=True)
    if c.get("buildIdentity") != "product-version-build-v1" or "desktop" not in c.get(
        "products", []
    ):
        raise ValueError("FlareRelease does not implement numbered product builds")
    c = request(public, "/contract")
    if c.get("buildIdentity") != "product-version-build-v1" or "desktop" not in c.get(
        "products", []
    ):
        raise ValueError(
            "public FlareRelease does not implement numbered product builds"
        )


def storage(endpoint, fixture):
    import boto3
    from botocore.config import Config

    endpoint = safe_base(endpoint, fixture)
    key_id = os.environ.get("AWS_ACCESS_KEY_ID")
    secret = os.environ.get("AWS_SECRET_ACCESS_KEY")
    if bool(key_id) != bool(secret):
        raise ValueError("configure both R2 S3 credentials")
    if not key_id and not fixture:
        account = os.environ.get("CLOUDFLARE_ACCOUNT_ID", "")
        token = os.environ.get("CLOUDFLARE_API_TOKEN")
        if (
            not token
            or not re.fullmatch(r"[a-f0-9]{32}", account)
            or endpoint != f"https://{account}.r2.cloudflarestorage.com"
        ):
            raise ValueError(
                "R2 token reuse requires the configured account's default S3 endpoint"
            )
        key_id = cloudflare_token_id(account, token)
        secret = hashlib.sha256(token.encode()).hexdigest()
    return boto3.client(
        "s3",
        endpoint_url=endpoint,
        aws_access_key_id=key_id,
        aws_secret_access_key=secret,
        region_name="auto",
        config=Config(
            signature_version="s3v4",
            s3={"addressing_style": "path"},
            retries={"max_attempts": 3},
            request_checksum_calculation="when_required",
            response_checksum_validation="when_required",
        ),
    )


def cloudflare_token_id(account, token):
    for path in (f"/accounts/{account}/tokens/verify", "/user/tokens/verify"):
        try:
            response = request(
                "https://api.cloudflare.com/client/v4", path, token=token
            )
        except HTTPError as error:
            if error.code not in (400, 401, 403, 404):
                raise
            continue
        result = response.get("result") or {}
        key_id = result.get("id", "")
        if (
            response.get("success") is True
            and result.get("status") == "active"
            and re.fullmatch(r"[a-f0-9]{32}", key_id)
        ):
            return key_id
    raise ValueError("Cloudflare token verification did not return an active token ID")


def preflight(args):
    client = storage(args.endpoint, False)
    result = client.get_object(
        Bucket=args.bucket, Key="artifacts/v1.6.2/SHA256SUMS.txt"
    )
    with result["Body"] as stream:
        data = stream.read(2878)
    if len(data) != 2877 or hashlib.sha256(data).hexdigest() != (
        "07e5161104b7ae76508dbfb4df8d02198e874b06d1a945fe287af8eb840baf17"
    ):
        raise ValueError("R2 read-back of the known release object failed")
    print("R2 authenticated read-back passed", flush=True)
    check_contract(safe_base(args.admin), safe_base(args.public))
    print("FlareRelease admin and public numbered contracts passed")


def verify_cli_lock(desktop, path):
    if not path or package.sha(path) != desktop["cli_manifest_sha256"]:
        raise ValueError("exact locked CLI manifest is required for Desktop delivery")
    cli = package.cli.validate_manifest(path)
    if not cli["source_clean"]:
        raise ValueError("locked CLI manifest must have clean source")
    if sorted(cli["targets"]) != TARGETS:
        raise ValueError("locked CLI manifest must cover all Desktop targets")
    return cli


def verify_stable_acceptance(manifest, desktop, path):
    if not path:
        raise ValueError("stable requires three native acceptance receipts")
    receipts = package.cli.read_json(path)
    if not isinstance(receipts, dict) or set(receipts) != set(FORMATS):
        raise ValueError(
            "stable requires one receipt each for darwin, linux and windows"
        )
    digest = package.sha(manifest)
    for platform, receipt in receipts.items():
        if receipt.get("manifest_sha256") != digest:
            raise ValueError("stable acceptance catalogue digest mismatch: " + platform)
        safe_base(receipt.get("evidence", ""))
        expected = {
            a["file"]: a["sha256"]
            for a in desktop["artifacts"]
            if a["target"].startswith(platform + "-")
        }
        for artifact in receipt["artifacts"]:
            expected_digest = expected.pop(artifact["file"], None)
            if (
                expected_digest is None
                or expected_digest != artifact.get("sha256")
                or artifact.get("package_lifecycle") != "passed"
                or artifact.get("native_gui") != "passed"
            ):
                raise ValueError(
                    "invalid stable acceptance artifact: " + artifact["file"]
                )
        if expected:
            raise ValueError(
                "stable acceptance does not cover every artifact: " + platform
            )


def matches(client, bucket, key, path, expected_sha256=None):
    from botocore.exceptions import ClientError

    try:
        result = client.get_object(Bucket=bucket, Key=key)
    except ClientError as e:
        if e.response["Error"]["Code"] in ("NoSuchKey", "404"):
            return False
        raise
    h, size = hashlib.sha256(), 0
    with result["Body"] as body:
        expected_size = path.stat().st_size
        if expected_sha256 is None:
            expected_sha256 = package.sha(path)
        while block := body.read(1 << 20):
            size += len(block)
            if size > expected_size:
                raise ValueError("conflicting immutable object: " + key)
            h.update(block)
    if size != expected_size or h.hexdigest() != expected_sha256:
        raise ValueError("conflicting immutable object: " + key)
    return True


def registration(m, public, notes, published):
    prefix = f"artifacts/desktop/{m['version']}/build.{m['build_number']}/"
    artifacts = []
    for a in m["artifacts"]:
        if not a["updater"]:
            continue
        key = prefix + Path(a["file"]).name
        artifacts.append(
            {
                "platform": a["target"],
                "architecture": a["target"].split("-")[1],
                "format": a["format"],
                "filename": Path(a["file"]).name,
                "r2Key": key,
                "size": a["size"],
                "downloadUrl": public + "/" + key,
                "signature": a.get("signature", ""),
                "sha256": a["sha256"],
                "updater": True,
            }
        )
    if len(artifacts) != 6:
        raise ValueError("FlareRelease registration requires six Desktop updaters")
    if any(a["size"] > MAX_UPDATER_SIZE for a in artifacts):
        raise ValueError(
            "Desktop updater exceeds the FlareRelease 512 MiB artifact limit"
        )
    if sum(a["size"] for a in artifacts) > MAX_UPDATER_TOTAL_SIZE:
        raise ValueError(
            "Desktop updaters exceed the FlareRelease 640 MiB aggregate limit"
        )
    return {
        "product": "desktop",
        "version": m["version"],
        "buildNumber": str(m["build_number"]),
        "tagName": f"desktop/v{m['version']}-build.{m['build_number']}",
        "prerelease": False,
        "publishedAt": published,
        "source": m["source_sha"],
        "notes": notes,
        "artifacts": artifacts,
    }


def sign_update_manifest(body, public_key, path, private_key, patches):
    mirror_key = os.environ.get("UNIC_MIRROR_PUBLIC_KEY", "").strip()
    raw_key = base64.b64decode(mirror_key, validate=True)
    if len(raw_key) != 32 or raw_key == base64.b64decode(public_key, validate=True):
        raise ValueError("UNIC_MIRROR_PUBLIC_KEY must be a distinct Ed25519 public key")
    github = "https://github.com/UniClipboard/UniClipboard/releases/download/"
    artifacts = []
    for item in body["artifacts"]:
        primary = item["downloadUrl"]
        # Bypass geographic redirects. Only the signed mirror response
        # authorizes third-party routes for this download.
        fallbacks = [
            primary + "?source=origin",
            github + quote(body["tagName"], safe="") + "/" + quote(item["filename"], safe=""),
        ]
        entry = {**item, "fallbackUrls": fallbacks}
        if item["platform"] in patches:
            entry["deltas"] = patches[item["platform"]]
        artifacts.append(entry)
    payload = {
        "product": "desktop",
        "mirrorPublicKey": mirror_key,
        "version": body["version"],
        "buildNumber": body["buildNumber"],
        "artifacts": artifacts,
    }
    signer = Path(__file__).parent / "update-sign/main.go"
    signed = subprocess.check_output(
        ["go", "run", str(signer), "-manifest", "-public-key", public_key],
        input=json.dumps(payload, sort_keys=True).encode(),
        env={**os.environ, "UNIC_UPDATE_PRIVATE_KEY": private_key},
    )
    path.write_bytes(signed)


def publish(args):
    with tempfile.TemporaryDirectory(prefix="desktop-publish-") as directory:
        publish_catalogue(args, Path(directory))


def publish_catalogue(args, directory):
    private_key = os.environ.pop("UNIC_UPDATE_PRIVATE_KEY", "")
    manifest, m = load(args.manifest, not args.fixture)
    public = safe_base(args.public, args.fixture)
    admin = safe_base(args.admin, args.fixture)
    notes = package.cli.read_json(args.notes)
    if set(notes) != {"en", "zh"} or not all(
        isinstance(v, str) for v in notes.values()
    ):
        raise ValueError("notes must contain en and zh strings")
    published_at = args.published_at or m.get("published_at")
    if not published_at:
        raise ValueError("immutable candidate publication timestamp is missing")
    date = datetime.fromisoformat(published_at.replace("Z", "+00:00"))
    if date.tzinfo is None:
        raise ValueError("published-at must include a timezone")
    if not args.fixture or args.cli_manifest:
        verify_cli_lock(m, args.cli_manifest)
    body = registration(m, public, notes, published_at)
    check_contract(admin, public)
    client = storage(args.endpoint, args.fixture)
    prefix = f"artifacts/desktop/{m['version']}/build.{m['build_number']}/"
    files = [
        (prefix + Path(a["file"]).name, manifest.parent / a["file"])
        for a in m["artifacts"]
    ]
    files.append((prefix + manifest.name, manifest))
    signed = Path(args.receipt).resolve().parent / "desktop-update-v1.json"
    patches = {}
    extra = []
    if args.delta_base or args.auto_deltas:
        import desktop_delta
        prior_selection = desktop_delta.existing(
            directory, client, args.bucket, prefix, m["update_public_key"], body
        ) if args.auto_deltas else None
        if prior_selection is not None:
            patches, extra = prior_selection
        else:
            bases = [(prior, TARGETS) for prior in args.delta_base]
            if args.auto_deltas:
                route = f"/api/desktop/delta-bases?version={m['version']}&buildNumber={m['build_number']}"
                bases = desktop_delta.discover(
                    directory, client, args.bucket, TARGETS,
                    lambda: request(admin, route, access=True, fixture=args.fixture),
                )
            if bases:
                budget = MAX_UPDATER_TOTAL_SIZE - sum(a["size"] for a in body["artifacts"])
                patches, extra = desktop_delta.prepare(
                    directory, bases, manifest, m["update_public_key"],
                    private_key, public, prefix, budget,
                )
        files.extend(extra)
    sign_update_manifest(body, m["update_public_key"], signed, private_key, patches)
    if patches:
        body["deltas"] = [
            {**{k: patch[k] for k in ("from", "format", "downloadUrl", "size", "sha256", "signature")},
             "platform": platform, "filename": patch["downloadUrl"].rsplit("/", 1)[1],
             "r2Key": patch["downloadUrl"].removeprefix(public + "/")}
            for platform, entries in patches.items() for patch in entries
        ]
    files.append((prefix + signed.name, signed))
    expected = {key: package.sha(path) for key, path in files}
    from botocore.exceptions import ClientError

    def verify_stored(entry):
        key, path = entry
        return matches(client, args.bucket, key, path, expected[key])

    def store(entry):
        key, path = entry
        if package.sha(path) != expected[key]:
            raise ValueError("candidate changed during publication")
        try:
            with path.open("rb") as stream:
                client.put_object(
                    Bucket=args.bucket,
                    Key=key,
                    Body=stream,
                    ContentLength=path.stat().st_size,
                    IfNoneMatch="*",
                    Metadata={"sha256": expected[key]},
                )
        except ClientError as e:
            if e.response["Error"]["Code"] not in ("PreconditionFailed", "412"):
                raise
        if not verify_stored(entry):
            raise ValueError("uploaded object is missing")

    def verify_public(entry):
        key, path = entry
        size = path.stat().st_size
        with urlopen(
            Request(
                public + "/" + key + "?source=origin",
                headers={"User-Agent": "UniClipboard-Release"},
            ),
            timeout=120,
        ) as response:
            h, n = hashlib.sha256(), 0
            while block := response.read(1 << 20):
                h.update(block)
                n += len(block)
                if n > size:
                    raise ValueError("public artifact exceeds accepted size")
        if n != size or h.hexdigest() != expected[key]:
            raise ValueError("public artifact read-back mismatch")

    with ThreadPoolExecutor(max_workers=4) as executor:
        # Preflight all existing objects before the first remote mutation.
        present = list(executor.map(verify_stored, files))
        missing = [
            entry for entry, found in zip(files, present, strict=True) if not found
        ]
        # Publish the immutable selector only after all referenced objects exist.
        list(executor.map(store, (entry for entry in missing if entry[1] != signed)))
        if files[-1] in missing:
            store(files[-1])
        if any(package.sha(path) != expected[key] for key, path in files):
            raise ValueError("candidate changed during publication")
        result = request(admin, "/api/releases/register", body, access=True)["data"]
        # Registration does not advance a channel.
        list(executor.map(verify_public, files))
    save(
        args.receipt,
        {
            "status": "available",
            "product": "desktop",
            "version": m["version"],
            "build_number": m["build_number"],
            "manifest_sha256": package.sha(manifest),
            "release": {"id": result["id"]},
            "objects": len(files),
            "update_manifest_sha256": expected[prefix + signed.name],
            "channel_changed": False,
            "fixture": args.fixture,
        },
    )
    receipt_path = Path(args.receipt)
    receipt_key = prefix + "publication.json"
    if not matches(client, args.bucket, receipt_key, receipt_path):
        with receipt_path.open("rb") as stream:
            try:
                client.put_object(
                    Bucket=args.bucket,
                    Key=receipt_key,
                    Body=stream,
                    ContentLength=receipt_path.stat().st_size,
                    IfNoneMatch="*",
                )
            except ClientError as error:
                if error.response["Error"]["Code"] not in ("PreconditionFailed", "412"):
                    raise
        if not matches(client, args.bucket, receipt_key, receipt_path):
            raise ValueError("publication receipt read-back failed")


def stable_promotion_changelog(m, source_root):
    # Delayed import prevents a circular import with github_desktop.py.
    sys.path.insert(0, str(ROOT / "tools/release"))
    import github_desktop  # noqa: E402 - repository tool path

    github_desktop.require_verified_source_root(source_root, m["source_sha"])
    vc = github_desktop.version_changelog(m, source_root, "desktop")
    changelog = {"en": vc["en"], "zh": vc["zh"]}
    if not all(isinstance(v, str) and v.strip() for v in changelog.values()):
        raise ValueError("stable promotion changelog requires nonempty en and zh text")
    return changelog


def verify_channel_feed(feed, m, expected_changelog=None):
    if (feed.get("product"), feed.get("version"), feed.get("buildNumber")) != (
        "desktop",
        m["version"],
        str(m["build_number"]),
    ):
        raise ValueError("public channel identity differs from accepted build")
    expected = {(a["target"], a["sha256"]) for a in m["artifacts"] if a["updater"]}
    if {
        (a["platform"], a["sha256"])
        for a in feed.get("artifacts", [])
        if a.get("updater")
    } != expected:
        raise ValueError("public updater set differs from accepted build")
    if expected_changelog is not None:
        if feed.get("changelog") != expected_changelog:
            raise ValueError("public stable channel changelog differs from expected version changelog")
        if not isinstance(feed.get("notes"), str) or not feed["notes"].strip():
            raise ValueError("public stable channel build notes must remain present")


def promote(args):
    manifest, m = load(args.manifest, not args.fixture)
    receipt = package.cli.read_json(args.publication)
    if (
        receipt.get("status") != "available"
        or receipt.get("manifest_sha256") != package.sha(manifest)
        or not re.fullmatch(r"[0-9a-f]{64}", receipt.get("update_manifest_sha256", ""))
        or bool(receipt.get("fixture")) != args.fixture
    ):
        raise ValueError("matching publication read-back receipt is required")
    if args.channel == "stable":
        verify_stable_acceptance(manifest, m, args.acceptance)
        verify_cli_lock(m, args.cli_manifest)
    expected_changelog = (
        stable_promotion_changelog(m, args.source_root)
        if args.channel == "stable" and args.source_root is not None
        else None
    )
    admin, public = (
        safe_base(args.admin, args.fixture),
        safe_base(args.public, args.fixture),
    )
    check_contract(admin, public)
    channel_id = "desktop/" + args.channel
    path = "/api/channels/" + quote(channel_id, safe="")
    state = request(admin, path, access=True)["data"]
    revision = args.expected_revision
    selected = False
    release_id = receipt["release"]["id"]
    if args.forward_only:
        version = state["currentVersion"]
        if version:
            build = state["currentBuildNumber"]
            current = f"{version}-build.{build}" if build else version
            target = package.cli.identity(m)
            if package.cli.channel_downgrade(current, target):
                raise ValueError("joint release cannot downgrade the Desktop channel")
            selected = current == target
        if revision is None:
            revision = state["internalRevision"]
    result = {"data": state}
    if not selected or expected_changelog is not None:
        if state["internalRevision"] != revision:
            raise ValueError("channel revision changed before promotion")
        payload = {
            "releaseId": release_id,
            "expectedRevisions": {channel_id: revision},
        }
        if expected_changelog is not None:
            payload["changelog"] = expected_changelog
        result = request(
            admin,
            path + "/promote",
            payload,
            access=True,
        )
    feed = request(public, "/v1/desktop/" + args.channel + ".json")
    verify_channel_feed(feed, m, expected_changelog=expected_changelog)
    save(
        args.receipt,
        {
            "status": "promoted",
            "channel": channel_id,
            "manifest_sha256": package.sha(manifest),
            "result": result,
            "fixture": args.fixture,
        },
    )


def main():
    p = argparse.ArgumentParser(description=__doc__)
    sub = p.add_subparsers(dest="command", required=True)
    s = sub.add_parser("acquire")
    s.add_argument("--run-id", required=True)
    s.add_argument("--output", required=True)
    s.add_argument("--current-artifacts", type=Path)
    s.add_argument("--source-sha", default="")
    s = sub.add_parser("assemble")
    s.add_argument("--input", required=True)
    s.add_argument("--output", required=True)
    s.add_argument("--metadata", default=str(ROOT / "release/products.toml"))
    s.add_argument("--development", action="store_true")
    s = sub.add_parser("preflight")
    s.add_argument("--endpoint", required=True)
    s.add_argument("--bucket", default="uniclipboard-releases")
    s.add_argument("--admin", required=True)
    s.add_argument("--public", default="https://release.uniclipboard.app")
    for name in ("publish", "promote"):
        s = sub.add_parser(name)
        s.add_argument("--manifest", required=True)
        s.add_argument("--admin", required=True)
        s.add_argument("--public", default="https://release.uniclipboard.app")
        s.add_argument("--receipt", required=True)
        s.add_argument(
            "--fixture",
            action="store_true",
            help="Allow only isolated loopback fixture services",
        )
        if name == "publish":
            s.add_argument("--endpoint", required=True)
            s.add_argument("--bucket", default="uniclipboard-releases")
            s.add_argument("--cli-manifest")
            s.add_argument("--notes", required=True)
            s.add_argument("--published-at", default="")
            delta = s.add_mutually_exclusive_group()
            delta.add_argument("--auto-deltas", action="store_true")
            delta.add_argument("--delta-base", type=Path, action="append", default=[],
                           help="Frozen previous Desktop catalogue with local signed archives")
        else:
            s.add_argument("--publication", required=True)
            s.add_argument("--acceptance")
            s.add_argument("--cli-manifest")
            s.add_argument("--channel", choices=["alpha", "stable"], required=True)
            s.add_argument("--expected-revision", required=True)
            s.add_argument("--forward-only", action="store_true")
            s.add_argument("--source-root", type=Path, default=None)
    args = p.parse_args()
    if args.command == "promote":
        if args.expected_revision.isdecimal():
            args.expected_revision = int(args.expected_revision)
        elif args.expected_revision == "auto" and args.forward_only:
            args.expected_revision = None
        else:
            p.error("expected revision must be a nonnegative integer")
    if getattr(args, "fixture", False):
        for name in ("admin", "public", "endpoint"):
            if (
                hasattr(args, name)
                and urlparse(getattr(args, name)).hostname != "127.0.0.1"
            ):
                p.error("--fixture can access only loopback services")
    try:
        {
            "acquire": acquire,
            "assemble": assemble,
            "preflight": preflight,
            "publish": publish,
            "promote": promote,
        }[args.command](args)
    except BaseException as error:
        if hasattr(args, "receipt"):
            save(
                args.receipt,
                {
                    "status": "failed",
                    "phase": args.command,
                    "error_type": type(error).__name__,
                    "fixture": args.fixture,
                },
            )
        raise


if __name__ == "__main__":
    main()
