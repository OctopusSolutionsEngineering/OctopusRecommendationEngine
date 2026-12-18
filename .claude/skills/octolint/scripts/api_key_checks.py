#!/usr/bin/env python3
"""Octolint API key and login checks, run directly against the Octopus REST API.

The Octopus MCP server denylists the API-key endpoints, so the octolint skill
runs this script instead. It reads every user's API keys at most once and runs:

  OctoLintPerpetualApiKeys      keys that never expire (no Expires, user is not
                                guest). Based on
                                internal/checks/security/octopus_perpetual_api_keys_check.go,
                                which also requires a stored hint and so misses
                                older keys that have none; this script flags them
                                too, identified by key ID.
  OctoLintFullAccessAgentKeys   keys issued to AI agents (ActorType "AiAgent")
                                with full access (AccessLevel "FullAccess").
                                The skill uses this script; the CLI has a
                                native implementation.
  OctoLintFailedLogins          failed and banned logins in the audit log over
                                the last --days days (default 30). When an
                                attempt used an API key, it names the key's
                                owner: from the event itself when the log
                                records it, otherwise by matching the key against
                                every user's key hints. The skill uses this
                                script; the CLI has a native implementation.

Read-only: it only sends GET requests. Standard library only.

Credentials come from the environment, never from arguments, so they don't
end up in shell history, process lists or the conversation:
  OCTOPUS_API_KEY or OCTOPUS_CLI_API_KEY   -> X-Octopus-ApiKey header
  OCTOPUS_ACCESS_TOKEN                     -> Authorization: Bearer
Server URL: --url, else OCTOPUS_URL, else OCTOPUS_CLI_SERVER.

Output: Octolint-format text (default) or JSON (--json). Keys are identified by
the hint Octopus itself shows (first few characters) or, when a key has no
hint, by its key ID. Full keys are never printed, including keys that appear in
audit log messages.
Exit codes: 0 = checks ran (OK, Warning, or Error for a single check that
could not run), 2 = no check could run.
"""

import argparse
import datetime
import json
import os
import re
import sys
import urllib.error
import urllib.parse
import urllib.request

PERPETUAL = "OctoLintPerpetualApiKeys"
AGENT_FULL_ACCESS = "OctoLintFullAccessAgentKeys"
FAILED_LOGINS = "OctoLintFailedLogins"
ALL_CHECKS = (PERPETUAL, AGENT_FULL_ACCESS, FAILED_LOGINS)
KEY_CHECKS = (PERPETUAL, AGENT_FULL_ACCESS)
PAGE_SIZE = 1000
DEFAULT_DAYS = 30

# Audit log categories for logins that were refused.
LOGIN_EVENT_CATEGORIES = ("LoginFailed", "LoginBanned", "IpAddressBanned")
# The UserId Octopus records when no user was established, as for a failed login.
SYSTEM_USER_IDS = {"users-system", ""}
# "Login failed for <name> from <ip>"
LOGIN_FAILED_MESSAGE = re.compile(r"^Login failed for (?P<identity>.*) from (?P<ip>\S+)$", re.S)
# Something shaped like an Octopus API key. Octopus keys are "API-" followed by 32 characters.
API_KEY = re.compile(r"API-[A-Z0-9]{8,}", re.I)
SHOWN_KEY_CHARACTERS = 8
# A login name that is an API key. Current Octopus versions mask the key in the message, keeping the first 8
# characters ("API-KN1D••••••••"); older ones may log it in full.
LOGIN_API_KEY = re.compile(r"^(?P<visible>API-[A-Z0-9]{4,})(?P<mask>[•*.…]*)$", re.I)
# How many characters of an unmasked key mean the log holds the whole key, not just its hint.
FULL_KEY_CHARACTERS = 24
# A variable reference a script sent without expanding: ${X}, $(X), $X, #{X}, %X%, {{X}}.
PLACEHOLDER = re.compile(r"^(\$\{[^}]*\}|\$\([^)]*\)|\$[A-Za-z_][A-Za-z0-9_]*|#\{[^}]*\}|%[^%\s]+%|\{\{.*\}\})$")
CREDENTIAL_NAME = re.compile(r"api.?key|token|secret|password", re.I)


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


def get_all(base_url, path, headers, query=None):
    """Follow Octopus paging (Items / TotalResults) until every item is read."""
    items, skip = [], 0
    while True:
        page = get(base_url, path, headers, {**(query or {}), "skip": skip, "take": PAGE_SIZE})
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


def parse_time(value):
    if not value:
        return None
    try:
        parsed = datetime.datetime.fromisoformat(value.replace("Z", "+00:00"))
    except ValueError:
        return None
    return parsed if parsed.tzinfo else parsed.replace(tzinfo=datetime.timezone.utc)


def redact(text):
    """Cut anything shaped like an API key down to the characters Octopus shows as its hint."""
    return API_KEY.sub(lambda m: m.group(0)[:SHOWN_KEY_CHARACTERS] + "...", text or "")


def load_keys(base_url, headers, users):
    """Every user's API keys, as (user, key) pairs, plus the users whose keys couldn't be read."""
    pairs, skipped = [], []
    for user in users:
        try:
            keys = get_all(base_url, f"/api/users/{user['Id']}/apikeys", headers)
        except urllib.error.HTTPError as e:
            # Same as Octolint's permissive error handler: skip and carry on.
            skipped.append(f"{user.get('Username', '')} (HTTP {e.code})")
            continue
        pairs.extend((user, key) for key in keys)
    return pairs, skipped


def key_owner(user, key, now):
    expires = parse_time(key.get("Expires"))
    return {
        "key": label(key),
        "username": user.get("Username", ""),
        "purpose": key.get("Purpose"),
        "expires": key.get("Expires"),
        "status": "expired" if expires and expires <= now else "valid",
    }


def bare_name(name):
    """The account part of DOMAIN\\user, user@domain or user: "user"."""
    return name.rsplit("\\", 1)[-1].split("@", 1)[0].strip().lower()


def find_user(users, name):
    """The user an attempted login name belongs to, and whether the match is exact.

    Exact: the name is a user's username or email. Otherwise, a probable match: the account part of the name
    (user in DOMAIN\\user or user@domain) is the account part of exactly one user's username or email.
    """
    wanted = name.strip().lower()
    for user in users:
        names = {(user.get("Username") or "").lower(), (user.get("EmailAddress") or "").lower()} - {""}
        if wanted in names:
            return user.get("Username"), True
    bare = bare_name(name)
    if not bare:
        return None, False
    matches = [user.get("Username") for user in users
               if bare in {bare_name(user.get("Username") or ""), bare_name(user.get("EmailAddress") or "")}]
    return (matches[0], False) if len(matches) == 1 else (None, False)


def classify(event, users, get_keys, now):
    """Describe who one refused-login event was for: (identity shown, ip, kind, matched user, API key, note)."""
    message = event.get("Message") or ""
    ip = event.get("IpAddress") or ""
    match = LOGIN_FAILED_MESSAGE.match(message) if event.get("Category") == "LoginFailed" else None
    identity = match.group("identity").strip() if match else ""
    ip = ip or (match.group("ip") if match else "")

    # The log already says who it was: a key ID or hint, or a real user rather than "system".
    key_id, key_hint_value = event.get("ApiKeyId"), event.get("ApiKeyHint")
    if key_id or key_hint_value:
        owners = [key_owner(u, k, now) for u, k in get_keys()
                  if (key_id and k.get("Id") == key_id)
                  or (key_hint_value and key_hint(k) and key_hint_value.upper().startswith(key_hint(k).upper()))]
        shown = f"{key_hint_value[:SHOWN_KEY_CHARACTERS]}..." if key_hint_value else key_id
        if not owners and event.get("Username") and (event.get("UserId") or "") not in SYSTEM_USER_IDS:
            owners = [{"key": shown, "username": event["Username"], "purpose": None, "expires": None,
                       "status": "unknown"}]
        return shown, ip, "apiKey", None, {"source": "event", "owners": owners, "fullKeyInLog": False}, None
    if (event.get("UserId") or "") not in SYSTEM_USER_IDS and event.get("Username") and not identity:
        return event["Username"], ip, "user", event["Username"], None, None

    if not match:
        return redact(message), ip, "other", None, None, None

    login_key = LOGIN_API_KEY.match(identity)
    if login_key:
        # The key was sent in a request header or typed as a username. Match what the log shows against each
        # key's hint: either may be the longer of the two.
        visible = login_key.group("visible").upper()
        owners = [key_owner(u, k, now) for u, k in get_keys() if key_hint(k)
                  and (visible.startswith(key_hint(k).upper()) or key_hint(k).upper().startswith(visible))]
        shown = owners[0]["key"] if len(owners) == 1 else visible[:SHOWN_KEY_CHARACTERS] + "..."
        full_key_in_log = not login_key.group("mask") and len(visible) >= FULL_KEY_CHARACTERS
        return shown, ip, "apiKey", None, {"source": "message", "owners": owners,
                                           "fullKeyInLog": full_key_in_log}, None

    if PLACEHOLDER.match(identity):
        note = "an unexpanded variable: a script sent its placeholder instead of the value"
        if CREDENTIAL_NAME.search(identity):
            note += ", probably meant to be an API key"
        return identity, ip, "placeholder", None, None, note

    user, exact = find_user(users, identity)
    return redact(identity), ip, "username", user, None, None if exact or not user else "probable"


def failed_logins(base_url, headers, users, get_keys, days):
    now = datetime.datetime.now(datetime.timezone.utc)
    since = now - datetime.timedelta(days=days)
    events = get_all(base_url, "/api/events", headers, {
        "eventCategories": ",".join(LOGIN_EVENT_CATEGORIES),
        "from": since.strftime("%Y-%m-%dT%H:%M:%SZ"),
    })

    groups = {}
    for event in events:
        occurred = parse_time(event.get("Occurred"))
        if occurred and occurred < since:
            continue
        identity, ip, kind, user, api_key, note = classify(event, users, get_keys, now)
        # Names differing only in case are one account to most identity providers.
        group_key = (event.get("Category"), kind, identity.lower(), ip)
        group = groups.get(group_key)
        if group is None:
            group = groups[group_key] = {
                "category": event.get("Category"), "identity": identity, "kind": kind, "ipAddress": ip or None,
                "attempts": 0, "first": None, "last": None, "matchedUser": user, "apiKey": api_key, "note": note,
            }
        group["attempts"] += 1
        stamp = event.get("Occurred")
        if stamp and (group["first"] is None or stamp < group["first"]):
            group["first"] = stamp
        if stamp and (group["last"] is None or stamp > group["last"]):
            group["last"] = stamp

    # Most attempts first, then the most recent.
    findings = sorted(groups.values(), key=lambda g: (g["attempts"], g["last"] or ""), reverse=True)
    return findings, len(events)


def describe_key(api_key):
    owners = api_key["owners"]
    if not owners:
        return "API key; no key on this server matches it (deleted, or from another server)"
    if len(owners) > 1:
        return "API key; its hint matches keys of " + ", ".join(
            f"{o['username']} (purpose: {o['purpose'] or 'none'})" for o in owners)
    owner = owners[0]
    text = f"API key of {owner['username']}, purpose: {owner['purpose'] or 'none'}"
    if owner["status"] == "expired":
        text += ", expired"
    elif owner["status"] == "valid" and api_key.get("fullKeyInLog"):
        text += ", still valid. The audit log message holds the full key: revoke it"
    elif owner["status"] == "valid":
        text += ", still valid"
    return text


def describe_login(f):
    who = f["identity"] or "unknown"
    where = f" from {f['ipAddress']}" if f["ipAddress"] and f["kind"] != "other" else ""
    noun = "time" if f["kind"] == "other" else "attempt"
    attempts = f"{f['attempts']} {noun}" + ("" if f["attempts"] == 1 else "s")
    last = (f["last"] or "unknown")[:10]
    prefix = "" if f["category"] == "LoginFailed" else f"{f['category']}: "
    if f["kind"] == "other":
        # The message is all there is; it already says what happened.
        return f"{prefix}{who}: {attempts}, last {last}"
    if f["kind"] == "apiKey":
        detail = describe_key(f["apiKey"])
    elif f["kind"] == "placeholder":
        detail = f["note"]
    elif f["kind"] in ("username", "user"):
        if not f["matchedUser"]:
            detail = "no Octopus user has this username or email"
        elif f["note"] == "probable":
            detail = f"probably user {f['matchedUser']}"
        else:
            detail = f"user {f['matchedUser']}"
    return f"{prefix}{who}{where}: {attempts}, last {last} ({detail})"


def main():
    # Always write UTF-8. When output goes to a pipe (as when an assistant runs this
    # script), Windows otherwise uses the system code page, which can't hold every
    # user name or key purpose.
    sys.stdout.reconfigure(encoding="utf-8")

    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--url", help="Octopus server URL, e.g. https://example.octopus.app")
    parser.add_argument("--checks", default=",".join(ALL_CHECKS),
                        help=f"comma-separated checks to run (default: all): {', '.join(ALL_CHECKS)}")
    parser.add_argument("--days", type=int, default=DEFAULT_DAYS,
                        help=f"{FAILED_LOGINS}: how many days of the audit log to scan (default {DEFAULT_DAYS})")
    parser.add_argument("--json", action="store_true", help="print JSON instead of Octolint text")
    args = parser.parse_args()

    checks = [c.strip() for c in args.checks.split(",") if c.strip()]
    unknown = [c for c in checks if c not in ALL_CHECKS]
    if unknown or not checks:
        fail(checks or ALL_CHECKS, f"unknown check(s): {', '.join(unknown)}; choose from {', '.join(ALL_CHECKS)}")
    if args.days < 1:
        fail(checks, f"--days must be 1 or more, not {args.days}")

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

    # Every user's keys, read at most once and only when a check needs them.
    loaded = {}

    def get_keys():
        if "pairs" not in loaded:
            loaded["pairs"], loaded["skipped"] = load_keys(base_url, headers, users)
        return loaded["pairs"]

    findings = {check: [] for check in checks}
    errors = {}
    if any(c in findings for c in KEY_CHECKS):
        now = datetime.datetime.now(datetime.timezone.utc)
        for user, key in get_keys():
            username = user.get("Username", "")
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

    events_read = 0
    if FAILED_LOGINS in findings:
        try:
            findings[FAILED_LOGINS], events_read = failed_logins(base_url, headers, users, get_keys, args.days)
        except urllib.error.HTTPError as e:
            errors[FAILED_LOGINS] = f"reading the audit log failed with HTTP {e.code} (needs permission to view events)"
        except urllib.error.URLError as e:
            errors[FAILED_LOGINS] = f"reading the audit log failed: {e.reason}"
        if errors and len(checks) == 1:
            fail(checks, errors[FAILED_LOGINS])

    skipped = loaded.get("skipped", [])

    if args.json:
        results = []
        for c in checks:
            entry = {"check": c, "result": "Error" if c in errors else ("Warning" if findings[c] else "OK"),
                     "findings": findings[c]}
            if c in errors:
                entry["error"] = errors[c]
            if c == FAILED_LOGINS:
                entry["days"] = args.days
                entry["eventsRead"] = events_read
            results.append(entry)
        print(json.dumps({"usersScanned": len(users), "usersSkipped": skipped, "checks": results}, indent=2))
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
    if FAILED_LOGINS in findings:
        if FAILED_LOGINS in errors:
            print(f"[{FAILED_LOGINS}] Error: {errors[FAILED_LOGINS]}")
        elif findings[FAILED_LOGINS]:
            print(f"[{FAILED_LOGINS}] The following logins failed in the last {args.days} days:")
            for f in findings[FAILED_LOGINS]:
                print(describe_login(f))
        else:
            print(f"[{FAILED_LOGINS}] No failed logins in the last {args.days} days")
    print(f"# scanned {len(users)} users; skipped {len(skipped)}" + (f": {', '.join(skipped)}" if skipped else ""))
    if FAILED_LOGINS in findings and FAILED_LOGINS not in errors:
        print(f"# read {events_read} login events from the last {args.days} days")


if __name__ == "__main__":
    main()
