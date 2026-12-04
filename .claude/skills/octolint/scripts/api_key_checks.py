#!/usr/bin/env python3
"""Octolint API key checks, run directly against the Octopus REST API.

The Octopus MCP server denylists the API-key endpoints, so the octolint skill
runs this script instead. It reads every user's API keys once and runs:

  OctoLintPerpetualApiKeys      keys that never expire (no Expires, user is not
                                guest). Based on
                                internal/checks/security/octopus_perpetual_api_keys_check.go,
                                which also requires a stored hint and so misses
                                older keys that have none; this script flags them
                                too, identified by key ID.
  OctoLintFullAccessAgentKeys   keys issued to AI agents (ActorType "AiAgent")
                                with full access (AccessLevel "FullAccess").
                                Not in the Octolint binary; skill-only check.

Read-only: it only sends GET requests. Standard library only.

Credentials come from the environment, never from arguments, so they don't
end up in shell history, process lists or the conversation:
  OCTOPUS_API_KEY or OCTOPUS_CLI_API_KEY   -> X-Octopus-ApiKey header
  OCTOPUS_ACCESS_TOKEN                     -> Authorization: Bearer
Server URL: --url, else OCTOPUS_URL, else OCTOPUS_CLI_SERVER.

Output: Octolint-format text (default) or JSON (--json). Keys are identified by
the hint Octopus itself shows (first few characters) or, when a key has no
hint, by its key ID. Full keys are never printed.
Exit codes: 0 = checks ran (OK or Warning), 2 = checks could not run.
"""

import argparse
import json
import os
import sys
import urllib.error
import urllib.parse
import urllib.request

PERPETUAL = "OctoLintPerpetualApiKeys"
AGENT_FULL_ACCESS = "OctoLintFullAccessAgentKeys"
ALL_CHECKS = (PERPETUAL, AGENT_FULL_ACCESS)
PAGE_SIZE = 1000


def fail(checks, message):
    for check in checks:
        print(f"[{check}] Error: {message}")
    sys.exit(2)


def build_headers(checks):
    api_key = os.environ.get("OCTOPUS_API_KEY") or os.environ.get("OCTOPUS_CLI_API_KEY")
    token = os.environ.get("OCTOPUS_ACCESS_TOKEN")
    if api_key:
        return {"X-Octopus-ApiKey": api_key, "Accept": "application/json"}
    if token:
        return {"Authorization": f"Bearer {token}", "Accept": "application/json"}
    fail(checks, "no credentials: set OCTOPUS_API_KEY, OCTOPUS_CLI_API_KEY or OCTOPUS_ACCESS_TOKEN")


def get(base_url, path, headers, query=None):
    url = base_url + path
    if query:
        url += "?" + urllib.parse.urlencode(query)
    request = urllib.request.Request(url, headers=headers, method="GET")
    with urllib.request.urlopen(request, timeout=60) as response:
        return json.load(response)


def get_all(base_url, path, headers):
    """Follow Octopus paging (Items / TotalResults) until every item is read."""
    items, skip = [], 0
    while True:
        page = get(base_url, path, headers, {"skip": skip, "take": PAGE_SIZE})
        batch = page.get("Items", [])
        items.extend(batch)
        skip += len(batch)
        if not batch or skip >= page.get("TotalResults", 0):
            return items


def key_hint(key):
    """Octopus returns the key's hint nested under ApiKey (a SensitiveValue)."""
    nested = key.get("ApiKey")
    if isinstance(nested, dict) and nested.get("Hint"):
        return nested["Hint"]
    return key.get("Hint")


def label(key):
    hint = key_hint(key)
    return f"{hint}..." if hint else f"{key.get('Id', 'unknown key')} (no hint)"


def main():
    # Always write UTF-8. When output goes to a pipe (as when an assistant runs this
    # script), Windows otherwise uses the system code page, which can't hold every
    # user name or key purpose.
    sys.stdout.reconfigure(encoding="utf-8")

    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--url", help="Octopus server URL, e.g. https://example.octopus.app")
    parser.add_argument("--checks", default=",".join(ALL_CHECKS),
                        help=f"comma-separated checks to run (default: all): {', '.join(ALL_CHECKS)}")
    parser.add_argument("--json", action="store_true", help="print JSON instead of Octolint text")
    args = parser.parse_args()

    checks = [c.strip() for c in args.checks.split(",") if c.strip()]
    unknown = [c for c in checks if c not in ALL_CHECKS]
    if unknown or not checks:
        fail(checks or ALL_CHECKS, f"unknown check(s): {', '.join(unknown)}; choose from {', '.join(ALL_CHECKS)}")

    base_url = (args.url or os.environ.get("OCTOPUS_URL") or os.environ.get("OCTOPUS_CLI_SERVER") or "").rstrip("/")
    if not base_url.startswith(("https://", "http://")):
        fail(checks, "no server URL: pass --url or set OCTOPUS_URL / OCTOPUS_CLI_SERVER")
    headers = build_headers(checks)

    try:
        users = get_all(base_url, "/api/users", headers)
    except urllib.error.HTTPError as e:
        fail(checks, f"listing users failed with HTTP {e.code} (needs permission to view users)")
    except urllib.error.URLError as e:
        fail(checks, f"could not reach {base_url}: {e.reason}")

    findings = {check: [] for check in checks}
    skipped = []
    for user in users:
        username = user.get("Username", "")
        try:
            keys = get_all(base_url, f"/api/users/{user['Id']}/apikeys", headers)
        except urllib.error.HTTPError as e:
            # Same as Octolint's permissive error handler: skip and carry on.
            skipped.append(f"{username} (HTTP {e.code})")
            continue
        for key in keys:
            finding = {
                "key": label(key),
                "username": username,
                "isService": bool(user.get("IsService")),
                "purpose": key.get("Purpose"),
                "created": key.get("Created"),
                "lastUsed": key.get("LastUsedTimeStamp") if key.get("IsLastUsedTimestampKnown") else None,
                "expires": key.get("Expires"),
                "actorType": key.get("ActorType"),
                "accessLevel": key.get("AccessLevel"),
            }
            if PERPETUAL in findings and key.get("Expires") is None and username != "guest":
                findings[PERPETUAL].append(finding)
            if (AGENT_FULL_ACCESS in findings and key.get("ActorType") == "AiAgent"
                    and key.get("AccessLevel") == "FullAccess"):
                findings[AGENT_FULL_ACCESS].append(finding)

    if args.json:
        print(json.dumps({
            "usersScanned": len(users),
            "usersSkipped": skipped,
            "checks": [{"check": c, "result": "Warning" if findings[c] else "OK", "findings": findings[c]}
                       for c in checks],
        }, indent=2))
        return

    if PERPETUAL in findings:
        if findings[PERPETUAL]:
            print(f"[{PERPETUAL}] The following API keys do not expire:")
            for f in findings[PERPETUAL]:
                kind = "service account" if f["isService"] else "user"
                created = (f["created"] or "unknown")[:10]
                last_used = (f["lastUsed"] or "unknown")[:10]
                print(f"{f['key']} ({f['username']}, {kind}, purpose: {f['purpose'] or 'none'}, "
                      f"created {created}, last used {last_used})")
        else:
            print(f"[{PERPETUAL}] No perpetual API keys found")
    if AGENT_FULL_ACCESS in findings:
        if findings[AGENT_FULL_ACCESS]:
            print(f"[{AGENT_FULL_ACCESS}] The following AI agent API keys have full access. "
                  "Consider issuing agent keys with a narrower access level:")
            for f in findings[AGENT_FULL_ACCESS]:
                expiry = f"expires {f['expires'][:10]}" if f["expires"] else "never expires"
                print(f"{f['key']} ({f['username']}, purpose: {f['purpose'] or 'none'}, {expiry})")
        else:
            print(f"[{AGENT_FULL_ACCESS}] No AI agent API keys with full access found")
    print(f"# scanned {len(users)} users; skipped {len(skipped)}" + (f": {', '.join(skipped)}" if skipped else ""))


if __name__ == "__main__":
    main()
