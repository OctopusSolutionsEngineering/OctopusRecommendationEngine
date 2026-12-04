#!/usr/bin/env python3
"""OctoLintPerpetualApiKeys: list Octopus API keys that never expire.

Port of internal/checks/security/octopus_perpetual_api_keys_check.go. The
Octopus MCP server denylists the API-key endpoints, so the octolint skill runs
this script directly against the REST API instead.

Read-only: it only sends GET requests. Standard library only.

Credentials come from the environment, never from arguments, so they don't
end up in shell history, process lists or the conversation:
  OCTOPUS_API_KEY or OCTOPUS_CLI_API_KEY   -> X-Octopus-ApiKey header
  OCTOPUS_ACCESS_TOKEN                     -> Authorization: Bearer
Server URL: --url, else OCTOPUS_URL, else OCTOPUS_CLI_SERVER.

Output: Octolint-format text (default) or JSON (--json). Only key hints (the
first few characters Octopus itself shows) are printed, never full keys.
Exit codes: 0 = check ran (OK or Warning), 2 = check could not run.
"""

import argparse
import json
import os
import sys
import urllib.error
import urllib.parse
import urllib.request

CHECK_ID = "OctoLintPerpetualApiKeys"
PAGE_SIZE = 1000


def fail(message):
    print(f"[{CHECK_ID}] Error: {message}")
    sys.exit(2)


def build_headers():
    api_key = os.environ.get("OCTOPUS_API_KEY") or os.environ.get("OCTOPUS_CLI_API_KEY")
    token = os.environ.get("OCTOPUS_ACCESS_TOKEN")
    if api_key:
        return {"X-Octopus-ApiKey": api_key, "Accept": "application/json"}
    if token:
        return {"Authorization": f"Bearer {token}", "Accept": "application/json"}
    fail("no credentials: set OCTOPUS_API_KEY, OCTOPUS_CLI_API_KEY or OCTOPUS_ACCESS_TOKEN")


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
    """Octopus returns the key's hint either nested under ApiKey or at the top level."""
    nested = key.get("ApiKey")
    if isinstance(nested, dict) and nested.get("Hint"):
        return nested["Hint"]
    return key.get("Hint")


def main():
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--url", help="Octopus server URL, e.g. https://example.octopus.app")
    parser.add_argument("--json", action="store_true", help="print JSON instead of Octolint text")
    args = parser.parse_args()

    base_url = (args.url or os.environ.get("OCTOPUS_URL") or os.environ.get("OCTOPUS_CLI_SERVER") or "").rstrip("/")
    if not base_url.startswith(("https://", "http://")):
        fail("no server URL: pass --url or set OCTOPUS_URL / OCTOPUS_CLI_SERVER")
    headers = build_headers()

    try:
        users = get_all(base_url, "/api/users", headers)
    except urllib.error.HTTPError as e:
        fail(f"listing users failed with HTTP {e.code} (needs permission to view users)")
    except urllib.error.URLError as e:
        fail(f"could not reach {base_url}: {e.reason}")

    findings, skipped = [], []
    for user in users:
        username = user.get("Username", "")
        try:
            keys = get_all(base_url, f"/api/users/{user['Id']}/apikeys", headers)
        except urllib.error.HTTPError as e:
            # Same as Octolint's permissive error handler: skip and carry on.
            skipped.append(f"{username} (HTTP {e.code})")
            continue
        for key in keys:
            hint = key_hint(key)
            if key.get("Expires") is None and hint and username != "guest":
                findings.append({
                    "hint": hint,
                    "username": username,
                    "purpose": key.get("Purpose"),
                    "created": key.get("Created"),
                })

    if args.json:
        print(json.dumps({
            "check": CHECK_ID,
            "result": "Warning" if findings else "OK",
            "usersScanned": len(users),
            "usersSkipped": skipped,
            "findings": findings,
        }, indent=2))
        return

    if findings:
        print(f"[{CHECK_ID}] The following API keys do not expire:")
        for f in findings:
            print(f"{f['hint']}... ({f['username']})")
    else:
        print(f"[{CHECK_ID}] No perpetual API keys found")
    print(f"# scanned {len(users)} users; skipped {len(skipped)}" + (f": {', '.join(skipped)}" if skipped else ""))


if __name__ == "__main__":
    main()
