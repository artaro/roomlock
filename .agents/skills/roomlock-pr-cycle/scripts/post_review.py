#!/usr/bin/env python3
"""Post comment-only PR reviews as roomlock-reviewer[bot] via a GitHub App.

Reads credentials from environment variables first, falling back to an optional
local chmod-600 env file (~/.config/roomlock/reviewer.env, or the path in
ROOMLOCK_REVIEWER_ENV_FILE). Never store credentials in the repository:
  - ROOMLOCK_REVIEWER_APP_ID           Numeric GitHub App ID
  - ROOMLOCK_REVIEWER_PRIVATE_KEY      PEM text or base64-encoded PEM
  - ROOMLOCK_REVIEWER_PRIVATE_KEY_FILE Optional path to a chmod-600 PEM file
  - ROOMLOCK_REVIEWER_INSTALLATION_ID  Optional; auto-discovered if unset

Usage:
  # Check whether an idempotency marker is already on PR #52:
  python3 post_review.py --check-marker 52 "<!-- agy-spec-review: abc123 -->"

  # Post a COMMENT review from a markdown file (with optional inline comments JSON):
  python3 post_review.py --pr 52 --commit-id <sha> --body-file review.md [--comments-json comments.json]
"""

import argparse
import base64
import json
import os
import re
import stat
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request

REPO_OWNER = "artaro"
REPO_NAME = "roomlock"
API_BASE = "https://api.github.com"
USER_AGENT = "roomlock-reviewer-bot"
DEFAULT_ENV_FILE = "~/.config/roomlock/reviewer.env"


def _assert_private_mode(path: str) -> None:
    mode = stat.S_IMODE(os.stat(path).st_mode)
    if mode & 0o077:
        raise RuntimeError(f"{path} has overly broad permissions ({oct(mode)}); run: chmod 600 {path}")


def _parse_env_file(path: str) -> dict[str, str]:
    expanded = os.path.expanduser(path)
    if not os.path.exists(expanded):
        return {}
    _assert_private_mode(expanded)
    values: dict[str, str] = {}
    with open(expanded, encoding="utf-8") as handle:
        for raw_line in handle:
            line = raw_line.strip()
            if not line or line.startswith("#"):
                continue
            if line.startswith("export "):
                line = line[len("export ") :].strip()
            if "=" not in line:
                continue
            key, val = line.split("=", 1)
            key = key.strip()
            val = val.strip()
            if len(val) >= 2 and val[0] == val[-1] and val[0] in ("'", '"'):
                val = val[1:-1]
            if key:
                values[key] = val
    return values


def load_credentials(env: dict[str, str] | None = None, env_file: str | None = None) -> tuple[str, str, str]:
    source_env = os.environ if env is None else env
    file_path = env_file if env_file is not None else source_env.get("ROOMLOCK_REVIEWER_ENV_FILE", DEFAULT_ENV_FILE)
    file_values = _parse_env_file(file_path)

    def get_value(name: str) -> str:
        val = (source_env.get(name) or "").strip()
        if val:
            return val
        return (file_values.get(name) or "").strip()

    app_id = get_value("ROOMLOCK_REVIEWER_APP_ID")
    raw_key = get_value("ROOMLOCK_REVIEWER_PRIVATE_KEY")
    key_file = get_value("ROOMLOCK_REVIEWER_PRIVATE_KEY_FILE")
    if not raw_key and key_file:
        expanded_key = os.path.expanduser(key_file)
        if not os.path.exists(expanded_key):
            raise RuntimeError(f"ROOMLOCK_REVIEWER_PRIVATE_KEY_FILE does not exist: {expanded_key}")
        _assert_private_mode(expanded_key)
        with open(expanded_key, encoding="utf-8") as handle:
            raw_key = handle.read().strip()
    inst_id = get_value("ROOMLOCK_REVIEWER_INSTALLATION_ID")
    return app_id, raw_key, inst_id


def _is_valid_pem(pem: str) -> bool:
    fd, path = tempfile.mkstemp(prefix="rl-chk-", suffix=".pem")
    try:
        os.chmod(path, 0o600)
        with os.fdopen(fd, "w", encoding="utf-8") as handle:
            handle.write(pem)
        res = subprocess.run(["openssl", "pkey", "-in", path, "-noout"], capture_output=True)
        return res.returncode == 0
    finally:
        if os.path.exists(path):
            os.unlink(path)


def normalize_pem(raw: str) -> str:
    text = raw.strip().replace("\\n", "\n")
    if "BEGIN" not in text:
        compact = re.sub(r"\s+", "", text)
        try:
            decoded_bytes = base64.b64decode(compact, validate=True)
        except Exception as exc:
            raise ValueError("ROOMLOCK_REVIEWER_PRIVATE_KEY is neither PEM nor base64") from exc
        decoded_text = decoded_bytes.decode("utf-8", errors="ignore")
        if "BEGIN" in decoded_text:
            text = decoded_text
        else:
            wrapped = "\n".join(compact[i : i + 64] for i in range(0, len(compact), 64))
            for label in ("RSA PRIVATE KEY", "PRIVATE KEY"):
                candidate = f"-----BEGIN {label}-----\n{wrapped}\n-----END {label}-----\n"
                if _is_valid_pem(candidate):
                    return candidate
            raise ValueError("ROOMLOCK_REVIEWER_PRIVATE_KEY is not a valid PEM or DER private key")
    match = re.search(r"-----BEGIN ([A-Z0-9 ]+)-----(.*?)-----END \1-----", text, re.S)
    if not match:
        raise ValueError("Could not find PEM header/footer in ROOMLOCK_REVIEWER_PRIVATE_KEY")
    label = match.group(1)
    body = re.sub(r"\s+", "", match.group(2))
    wrapped = "\n".join(body[i : i + 64] for i in range(0, len(body), 64))
    return f"-----BEGIN {label}-----\n{wrapped}\n-----END {label}-----\n"


def b64url(data: bytes) -> str:
    return base64.urlsafe_b64encode(data).rstrip(b"=").decode("ascii")


def make_jwt(app_id: str, pem: str) -> str:
    now = int(time.time())
    header = b64url(json.dumps({"alg": "RS256", "typ": "JWT"}, separators=(",", ":")).encode())
    payload = b64url(json.dumps({"iat": now - 60, "exp": now + 300, "iss": app_id}, separators=(",", ":")).encode())
    signing_input = f"{header}.{payload}".encode("ascii")

    fd, key_path = tempfile.mkstemp(prefix="rl-app-", suffix=".pem")
    try:
        os.chmod(key_path, 0o600)
        with os.fdopen(fd, "w", encoding="utf-8") as handle:
            handle.write(pem)
        sig = subprocess.check_output(["openssl", "dgst", "-sha256", "-sign", key_path], input=signing_input)
    finally:
        if os.path.exists(key_path):
            os.unlink(key_path)
    return f"{header}.{payload}.{b64url(sig)}"


def api_request(path: str, token: str, method: str = "GET", body: dict | None = None):
    data = json.dumps(body).encode("utf-8") if body is not None else None
    headers = {
        "Authorization": f"Bearer {token}",
        "Accept": "application/vnd.github+json",
        "X-GitHub-Api-Version": "2022-11-28",
        "User-Agent": USER_AGENT,
    }
    if data is not None:
        headers["Content-Type"] = "application/json"
    req = urllib.request.Request(f"{API_BASE}{path}", data=data, method=method, headers=headers)
    try:
        with urllib.request.urlopen(req, timeout=20) as resp:
            return json.loads(resp.read().decode("utf-8"))
    except urllib.error.HTTPError as exc:
        detail = exc.read().decode("utf-8", errors="replace")[:500]
        raise RuntimeError(f"GitHub API {method} {path} failed with HTTP {exc.code}: {detail}") from exc


def mint_installation_token() -> str:
    app_id, raw_key, inst_id = load_credentials()
    if not app_id or not raw_key:
        raise RuntimeError(
            "Missing ROOMLOCK_REVIEWER_APP_ID or ROOMLOCK_REVIEWER_PRIVATE_KEY "
            f"(checked environment and {DEFAULT_ENV_FILE})"
        )

    jwt = make_jwt(app_id, normalize_pem(raw_key))
    if not inst_id:
        installs = api_request("/app/installations", jwt)
        for inst in installs:
            if inst.get("account", {}).get("login") == REPO_OWNER:
                inst_id = str(inst["id"])
                break
        if not inst_id:
            raise RuntimeError(f"No GitHub App installation found for account '{REPO_OWNER}'")

    resp = api_request(
        f"/app/installations/{inst_id}/access_tokens",
        jwt,
        method="POST",
        body={"repositories": [REPO_NAME]},
    )
    return resp["token"]


def has_marker(token: str, pr_number: int, marker: str) -> bool:
    for endpoint in (
        f"/repos/{REPO_OWNER}/{REPO_NAME}/pulls/{pr_number}/reviews?per_page=100",
        f"/repos/{REPO_OWNER}/{REPO_NAME}/issues/{pr_number}/comments?per_page=100",
    ):
        items = api_request(endpoint, token)
        if any(marker in (item.get("body") or "") for item in items):
            return True
    return False


def resolve_commit_id(token: str, pr_number: int, commit_id: str | None) -> str | None:
    if not commit_id:
        return None
    sha = commit_id.strip().lower()
    if re.fullmatch(r"[0-9a-f]{40}", sha):
        return sha
    if not re.fullmatch(r"[0-9a-f]{7,39}", sha):
        raise ValueError(f"--commit-id must be a 7-40 char hex SHA, got {commit_id!r}")
    pr = api_request(f"/repos/{REPO_OWNER}/{REPO_NAME}/pulls/{pr_number}", token)
    head_sha = (pr.get("head") or {}).get("sha", "")
    if not head_sha.lower().startswith(sha):
        raise ValueError(f"Abbreviated --commit-id {commit_id!r} does not match PR #{pr_number} head {head_sha!r}")
    return head_sha


def post_review(token: str, pr_number: int, body: str, commit_id: str | None, comments: list[dict] | None) -> str:
    payload: dict = {"body": body, "event": "COMMENT"}
    full_sha = resolve_commit_id(token, pr_number, commit_id)
    if full_sha:
        payload["commit_id"] = full_sha
    if comments:
        payload["comments"] = comments
    resp = api_request(
        f"/repos/{REPO_OWNER}/{REPO_NAME}/pulls/{pr_number}/reviews",
        token,
        method="POST",
        body=payload,
    )
    return resp.get("html_url", "")


def main() -> int:
    parser = argparse.ArgumentParser(description="Post comment-only PR reviews as roomlock-reviewer[bot].")
    parser.add_argument("--check-marker", nargs=2, metavar=("PR", "MARKER"), help="Exit 0 if marker exists, 1 otherwise")
    parser.add_argument("--pr", type=int, help="Pull request number to review")
    parser.add_argument("--commit-id", help="Head commit SHA being reviewed")
    parser.add_argument("--body-file", help="Path to Markdown review body file")
    parser.add_argument("--comments-json", help="Optional JSON file containing inline review comments array")
    args = parser.parse_args()

    token = mint_installation_token()

    if args.check_marker:
        pr_num = int(args.check_marker[0])
        found = has_marker(token, pr_num, args.check_marker[1])
        print("found" if found else "missing")
        return 0 if found else 1

    if not args.pr or not args.body_file:
        parser.error("Provide --pr and --body-file (or use --check-marker)")

    with open(args.body_file, encoding="utf-8") as handle:
        body = handle.read().strip()

    comments = None
    if args.comments_json:
        with open(args.comments_json, encoding="utf-8") as handle:
            comments = json.load(handle)

    url = post_review(token, args.pr, body, args.commit_id, comments)
    print(f"Posted review as roomlock-reviewer[bot]: {url}")
    return 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except Exception as exc:
        print(f"error: {exc}", file=sys.stderr)
        sys.exit(2)
