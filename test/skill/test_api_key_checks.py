"""Unit tests for the octolint skill's api_key_checks.py, against a fake Octopus API.

Run from the repository root:  python -m unittest discover -s test/skill -p "test_*.py"
"""

import datetime
import json
import os
import re
import socket
import subprocess
import sys
import threading
import unittest
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlparse

SCRIPT = os.path.join(os.path.dirname(__file__), "..", "..", ".claude", "skills", "octolint", "scripts",
                      "api_key_checks.py")
PERPETUAL = "OctoLintPerpetualApiKeys"
AGENT = "OctoLintFullAccessAgentKeys"
FAILED = "OctoLintFailedLogins"
TEST_KEY = "fake-octolint-unit-test-credential"  # Not a real key: only the fake server accepts it.

# The fake server's page size, smaller than the script's take, so paging is exercised.
SERVER_PAGE_SIZE = 2

USERS = [
    {"Id": "Users-1", "Username": "admin", "IsService": False, "EmailAddress": "admin@example.com"},
    {"Id": "Users-2", "Username": "guest", "IsService": False},
    {"Id": "Users-3", "Username": "deployer", "IsService": True},
    {"Id": "Users-4", "Username": "locked", "IsService": False},
    {"Id": "Users-5", "Username": "agent", "IsService": True},
]

KEYS = {
    "Users-1": [
        # Perpetual, with a hint.
        {"Id": "APIKeys-1", "Purpose": "CLI", "ApiKey": {"HasValue": True, "Hint": "API-ADM"},
         "Created": "2025-01-02T03:04:05Z", "Expires": None,
         "IsLastUsedTimestampKnown": True, "LastUsedTimeStamp": "2026-11-30T00:00:00Z"},
        # Expires, so not perpetual.
        {"Id": "APIKeys-2", "Purpose": "Short lived", "ApiKey": {"HasValue": True, "Hint": "API-EXP"},
         "Created": "2026-01-01T00:00:00Z", "Expires": "2099-01-01T00:00:00Z"},
        # Already expired.
        {"Id": "APIKeys-9", "Purpose": "Old", "ApiKey": {"Hint": "API-OLD"}, "Expires": "2020-01-01T00:00:00Z"},
    ],
    # Guest keys are ignored, like Octolint does.
    "Users-2": [{"Id": "APIKeys-3", "Purpose": "", "Expires": None}],
    "Users-3": [
        # Perpetual with no hint (older keys): identified by key ID. Last used time unknown.
        {"Id": "APIKeys-4", "Purpose": None, "Created": "2020-05-06T00:00:00Z", "Expires": None,
         "IsLastUsedTimestampKnown": False, "LastUsedTimeStamp": "2026-01-01T00:00:00Z"},
        # Older API shape: hint at the top level. A purpose outside the Windows code page.
        {"Id": "APIKeys-5", "Purpose": "Déploiement デプロイ 🚀", "Hint": "API-LEG", "Expires": None},
    ],
    "Users-5": [
        # AI agent key with full access: flagged by the agent check, not perpetual.
        {"Id": "APIKeys-6", "Purpose": "Claude", "ApiKey": {"Hint": "API-AGF"}, "Expires": "2027-02-03T00:00:00Z",
         "ActorType": "AiAgent", "AccessLevel": "FullAccess"},
        # AI agent key with narrower access: not flagged.
        {"Id": "APIKeys-7", "Purpose": "Reader", "ApiKey": {"Hint": "API-AGR"}, "Expires": "2027-02-03T00:00:00Z",
         "ActorType": "AiAgent", "AccessLevel": "ReadOnly"},
        # Perpetual AI agent key with full access: flagged by both checks.
        {"Id": "APIKeys-8", "Purpose": "Forever agent", "ApiKey": {"Hint": "API-AGP"}, "Expires": None,
         "ActorType": "AiAgent", "AccessLevel": "FullAccess"},
    ],
}


def days_ago(days):
    stamp = datetime.datetime.now(datetime.timezone.utc) - datetime.timedelta(days=days)
    return stamp.strftime("%Y-%m-%dT%H:%M:%S.000+00:00")


# Full API keys as someone might paste them into a login form. Not real keys.
# Built at runtime, so the source holds nothing that looks like a key to secret scanners.
def fake_key(start):
    return "API-" + (start + "Q7Z2X9W4V8U6T5S3R1P0N2M4L6K8J" * 2)[:32]


ADMIN_KEY = fake_key("ADM")      # starts with admin's key hint, API-ADM
UNKNOWN_KEY = fake_key("ZZZZ")   # matches no key's hint
OLD_KEY = fake_key("OLD")        # starts with the expired key's hint, API-OLD
SYSTEM = {"UserId": "users-system", "Username": "system"}


def login_failed(name, days, ip="10.0.0.5", **fields):
    return {"Category": "LoginFailed", **SYSTEM, "Occurred": days_ago(days), "IpAddress": ip,
            "Message": f"Login failed for {name} from {ip}", **fields}


# The fake server returns every event, whatever "from" says, so the script's own date filter is tested too.
EVENTS = [
    login_failed("admin", 1),
    login_failed("ADMIN", 2),                       # same account, different case
    login_failed("CORP\\deployer", 3),              # domain prefix: probably the deployer account
    login_failed("mallory", 4, ip="203.0.113.9"),   # no such user
    login_failed(ADMIN_KEY, 5),                     # a full key pasted as the username
    login_failed(UNKNOWN_KEY, 6),                   # a key no user owns
    login_failed(OLD_KEY, 7),                       # an expired key
    login_failed("${OCTOPUS_API_KEY}", 8),          # a script that didn't expand its variable
    login_failed("${OCTOPUS_API_KEY}", 9),
    # The log names the key itself.
    {"Category": "LoginFailed", **SYSTEM, "Occurred": days_ago(10), "IpAddress": "10.0.0.7",
     "Message": "Login failed for an API key from 10.0.0.7", "ApiKeyId": "APIKeys-6", "ApiKeyHint": "API-AGF"},
    {"Category": "LoginBanned", "UserId": "Users-3", "Username": "deployer", "Occurred": days_ago(11),
     "IpAddress": "10.0.0.5", "Message": "Login banned for deployer"},
    {"Category": "IpAddressBanned", **SYSTEM, "Occurred": days_ago(12), "IpAddress": "203.0.113.9",
     "Message": "IP address 203.0.113.9 banned"},
    # Current Octopus versions mask a key in the message, keeping its first 8 characters.
    login_failed(ADMIN_KEY[:8] + "•" * 8, 13, ip="10.0.0.8"),    # admin's key, sent in a request header
    login_failed(UNKNOWN_KEY[:8] + "•" * 8, 14, ip="10.0.0.8"),  # a key no user owns
    login_failed("admin", 45),                      # outside the default 30-day window
]


class FakeOctopus(BaseHTTPRequestHandler):
    """Serves /api/users and /api/users/{id}/apikeys with Octopus-style paging."""

    users_status = 200        # set to 401/403 to fail the user listing
    events_status = 200       # set to 401/403 to fail the audit log
    forbidden_users = {"Users-4"}
    requests = []             # (method, path, lower-cased headers) of every request

    def log_message(self, *args):
        pass

    def page(self, items):
        query = parse_qs(urlparse(self.path).query)
        skip = int(query.get("skip", ["0"])[0])
        take = min(int(query.get("take", ["30"])[0]), SERVER_PAGE_SIZE)
        return {"Items": items[skip:skip + take], "TotalResults": len(items)}

    def send(self, status, body=None):
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        if body is not None:
            self.wfile.write(json.dumps(body).encode())

    def handle_any(self):
        type(self).requests.append((self.command, self.path, {k.lower(): v for k, v in self.headers.items()}))
        if self.command != "GET":
            return self.send(405)
        authorized = (self.headers.get("x-octopus-apikey") == TEST_KEY
                      or self.headers.get("Authorization") == f"Bearer {TEST_KEY}")
        if not authorized:
            return self.send(401, {"ErrorMessage": "unauthorized"})
        path = urlparse(self.path).path
        if path == "/api/users":
            if self.users_status != 200:
                return self.send(self.users_status, {"ErrorMessage": "denied"})
            return self.send(200, self.page(USERS))
        if path == "/api/events":
            if self.events_status != 200:
                return self.send(self.events_status, {"ErrorMessage": "denied"})
            return self.send(200, self.page(EVENTS))
        match = re.fullmatch(r"/api/users/([^/]+)/apikeys", path)
        if match:
            if match.group(1) in self.forbidden_users:
                return self.send(403, {"ErrorMessage": "denied"})
            return self.send(200, self.page(KEYS.get(match.group(1), [])))
        return self.send(404)

    do_GET = do_POST = do_PUT = do_DELETE = handle_any


def clean_env(**extra):
    env = {k: v for k, v in os.environ.items()
           if k not in ("OCTOPUS_API_KEY", "OCTOPUS_CLI_API_KEY", "OCTOPUS_ACCESS_TOKEN", "OCTOPUS_URL",
                        "OCTOPUS_CLI_SERVER")}
    env.update(extra)
    return env


def run(*args, env=None):
    result = subprocess.run([sys.executable, "-I", SCRIPT, *args], capture_output=True, encoding="utf-8", timeout=60,
                            env=env if env is not None else clean_env(OCTOPUS_API_KEY=TEST_KEY))
    return result.returncode, result.stdout


class ServerTestCase(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.server = ThreadingHTTPServer(("127.0.0.1", 0), FakeOctopus)
        cls.url = f"http://127.0.0.1:{cls.server.server_address[1]}"
        threading.Thread(target=cls.server.serve_forever, daemon=True).start()

    @classmethod
    def tearDownClass(cls):
        cls.server.shutdown()
        cls.server.server_close()

    def setUp(self):
        FakeOctopus.users_status = 200
        FakeOctopus.events_status = 200
        FakeOctopus.requests = []

    def run_json(self, *args, env=None):
        code, out = run("--url", self.url, "--json", *args, env=env)
        self.assertEqual(code, 0, out)
        result = json.loads(out)
        return result, {c["check"]: c for c in result["checks"]}


class CheckTests(ServerTestCase):
    def test_perpetual_keys(self):
        _, checks = self.run_json()
        perpetual = checks[PERPETUAL]
        self.assertEqual(perpetual["result"], "Warning")
        self.assertEqual(sorted(f["key"] for f in perpetual["findings"]),
                         ["API-ADM...", "API-AGP...", "API-LEG...", "APIKeys-4 (no hint)"])

    def test_guest_keys_are_ignored(self):
        _, checks = self.run_json()
        self.assertNotIn("guest", {f["username"] for f in checks[PERPETUAL]["findings"]})

    def test_full_access_agent_keys(self):
        _, checks = self.run_json()
        agent = checks[AGENT]
        self.assertEqual(agent["result"], "Warning")
        self.assertEqual(sorted(f["key"] for f in agent["findings"]), ["API-AGF...", "API-AGP..."])

    def test_finding_fields(self):
        _, checks = self.run_json()
        admin = next(f for f in checks[PERPETUAL]["findings"] if f["key"] == "API-ADM...")
        self.assertEqual(admin, {"key": "API-ADM...", "username": "admin", "isService": False, "purpose": "CLI",
                                 "created": "2025-01-02T03:04:05Z", "lastUsed": "2026-11-30T00:00:00Z",
                                 "expires": None, "actorType": None, "accessLevel": None})
        old = next(f for f in checks[PERPETUAL]["findings"] if f["key"] == "APIKeys-4 (no hint)")
        self.assertIsNone(old["lastUsed"], "an unknown last-used time must not be reported")
        self.assertTrue(old["isService"])

    def test_users_are_paged_and_forbidden_users_skipped(self):
        result, _ = self.run_json()
        self.assertEqual(result["usersScanned"], len(USERS))
        self.assertEqual(result["usersSkipped"], ["locked (HTTP 403)"])

    def test_checks_option_runs_one_check(self):
        _, checks = self.run_json("--checks", AGENT)
        self.assertEqual(list(checks), [AGENT])

    def test_only_get_requests(self):
        self.run_json()
        self.assertTrue(FakeOctopus.requests)
        self.assertEqual({method for method, _, _ in FakeOctopus.requests}, {"GET"})

    def test_api_key_header(self):
        self.run_json()
        headers = FakeOctopus.requests[0][2]
        self.assertEqual(headers.get("x-octopus-apikey"), TEST_KEY)
        self.assertNotIn("authorization", headers)

    def test_cli_api_key_variable(self):
        self.run_json(env=clean_env(OCTOPUS_CLI_API_KEY=TEST_KEY))
        self.assertEqual(FakeOctopus.requests[0][2].get("x-octopus-apikey"), TEST_KEY)

    def test_access_token_header(self):
        self.run_json(env=clean_env(OCTOPUS_ACCESS_TOKEN=TEST_KEY))
        headers = FakeOctopus.requests[0][2]
        self.assertEqual(headers.get("authorization"), f"Bearer {TEST_KEY}")
        self.assertNotIn("x-octopus-apikey", headers)

    def test_url_from_environment(self):
        code, out = run("--json", env=clean_env(OCTOPUS_API_KEY=TEST_KEY, OCTOPUS_URL=self.url + "/"))
        self.assertEqual(code, 0, out)

    def test_credentials_never_printed(self):
        for args in ([], ["--json"]):
            code, out = run("--url", self.url, *args)
            self.assertEqual(code, 0)
            self.assertNotIn(TEST_KEY, out)


class TextOutputTests(ServerTestCase):
    def test_text_output(self):
        code, out = run("--url", self.url)
        self.assertEqual(code, 0)
        lines = out.splitlines()
        self.assertEqual(lines[0], f"[{PERPETUAL}] The following API keys do not expire:")
        self.assertIn("API-ADM... (admin, user, purpose: CLI, created 2025-01-02, last used 2026-11-30)", lines)
        self.assertIn("APIKeys-4 (no hint) (deployer, service account, purpose: none, created 2020-05-06, "
                      "last used unknown)", lines)
        self.assertIn(f"[{AGENT}] The following AI agent API keys have full access. "
                      "Consider issuing agent keys with a narrower access level:", lines)
        self.assertIn("API-AGF... (agent, purpose: Claude, expires 2027-02-03)", lines)
        self.assertIn("API-AGP... (agent, purpose: Forever agent, never expires)", lines)
        self.assertIn("# scanned 5 users; skipped 1: locked (HTTP 403)", lines)

    def test_names_outside_the_windows_code_page(self):
        # On Windows, piped output otherwise uses the system code page and crashes on these characters.
        code, out = run("--url", self.url)
        self.assertEqual(code, 0, out)
        self.assertIn("API-LEG... (deployer, service account, purpose: Déploiement デプロイ 🚀, created unknown, "
                      "last used unknown)", out.splitlines())
        _, checks = self.run_json()
        legacy = next(f for f in checks[PERPETUAL]["findings"] if f["key"] == "API-LEG...")
        self.assertEqual(legacy["purpose"], "Déploiement デプロイ 🚀")


class FailedLoginTests(ServerTestCase):
    def findings(self, *args):
        _, checks = self.run_json("--checks", FAILED, *args)
        return checks[FAILED]

    def by_identity(self, *args):
        """Findings by (category, name); key attempts from 10.0.0.8 (masked keys) are left out, see by_ip."""
        return {(f["category"], f["identity"]): f for f in self.findings(*args)["findings"]
                if f["ipAddress"] != "10.0.0.8"}

    def by_ip(self, ip):
        return {f["identity"]: f for f in self.findings()["findings"] if f["ipAddress"] == ip}

    def test_result_and_window(self):
        check = self.findings()
        self.assertEqual(check["result"], "Warning")
        self.assertEqual(check["days"], 30)
        # The server returned 15 events; the one 45 days old is outside the window.
        self.assertEqual(check["eventsRead"], 15)
        self.assertEqual(sum(f["attempts"] for f in check["findings"]), 14)

    def test_days_option(self):
        check = self.findings("--days", "60")
        self.assertEqual(check["days"], 60)
        self.assertEqual(sum(f["attempts"] for f in check["findings"]), 15)
        query = next(parse_qs(urlparse(p).query) for _, p, _ in FakeOctopus.requests if p.startswith("/api/events"))
        sent = datetime.datetime.fromisoformat(query["from"][0].replace("Z", "+00:00"))
        expected = datetime.datetime.now(datetime.timezone.utc) - datetime.timedelta(days=60)
        self.assertLess(abs((sent - expected).total_seconds()), 120)
        self.assertEqual(query["eventCategories"], ["LoginFailed,LoginBanned,IpAddressBanned"])

    def test_days_must_be_positive(self):
        code, out = run("--url", self.url, "--days", "0")
        self.assertEqual(code, 2)
        self.assertIn("--days must be 1 or more", out)

    def test_existing_user_grouped_regardless_of_case(self):
        admin = self.by_identity()[("LoginFailed", "admin")]
        self.assertEqual((admin["kind"], admin["matchedUser"], admin["attempts"]), ("username", "admin", 2))
        self.assertIsNone(admin["note"])

    def test_domain_name_is_a_probable_match(self):
        deployer = self.by_identity()[("LoginFailed", "CORP\\deployer")]
        self.assertEqual((deployer["matchedUser"], deployer["note"]), ("deployer", "probable"))

    def test_unknown_user(self):
        mallory = self.by_identity()[("LoginFailed", "mallory")]
        self.assertIsNone(mallory["matchedUser"])
        self.assertEqual(mallory["ipAddress"], "203.0.113.9")

    def test_pasted_key_is_attributed_by_hint(self):
        key = self.by_identity()[("LoginFailed", "API-ADM...")]
        self.assertEqual(key["kind"], "apiKey")
        self.assertEqual(key["apiKey"]["source"], "message")
        self.assertEqual(key["apiKey"]["owners"], [{"key": "API-ADM...", "username": "admin", "purpose": "CLI",
                                                    "expires": None, "status": "valid"}])
        self.assertTrue(key["apiKey"]["fullKeyInLog"])

    def test_masked_key_is_attributed_by_hint(self):
        # As current Octopus versions log a key sent in a request header: "API-ADMQ••••••••".
        key = self.by_ip("10.0.0.8")["API-ADM..."]
        self.assertEqual(key["kind"], "apiKey")
        self.assertEqual([(o["username"], o["status"]) for o in key["apiKey"]["owners"]], [("admin", "valid")])
        self.assertFalse(key["apiKey"]["fullKeyInLog"], "a masked key is only its hint, not the full key")

    def test_masked_key_no_user_owns(self):
        key = self.by_ip("10.0.0.8")[UNKNOWN_KEY[:8] + "..."]
        self.assertEqual((key["kind"], key["apiKey"]["owners"]), ("apiKey", []))

    def test_expired_key(self):
        key = self.by_identity()[("LoginFailed", "API-OLD...")]
        self.assertEqual([o["status"] for o in key["apiKey"]["owners"]], ["expired"])

    def test_key_no_user_owns(self):
        key = self.by_identity()[("LoginFailed", UNKNOWN_KEY[:8] + "...")]
        self.assertEqual(key["apiKey"]["owners"], [])

    def test_key_named_by_the_log(self):
        key = self.by_identity()[("LoginFailed", "API-AGF...")]
        self.assertEqual(key["apiKey"]["source"], "event")
        self.assertEqual([(o["username"], o["purpose"]) for o in key["apiKey"]["owners"]], [("agent", "Claude")])

    def test_unexpanded_variable(self):
        placeholder = self.by_identity()[("LoginFailed", "${OCTOPUS_API_KEY}")]
        self.assertEqual((placeholder["kind"], placeholder["attempts"]), ("placeholder", 2))
        self.assertIn("probably meant to be an API key", placeholder["note"])

    def test_banned_logins(self):
        found = self.by_identity()
        self.assertEqual(found[("LoginBanned", "deployer")]["kind"], "user")
        self.assertEqual(found[("IpAddressBanned", "IP address 203.0.113.9 banned")]["kind"], "other")

    def test_most_attempts_first(self):
        attempts = [f["attempts"] for f in self.findings()["findings"]]
        self.assertEqual(attempts, sorted(attempts, reverse=True))

    def test_text_output(self):
        code, out = run("--url", self.url, "--checks", FAILED)
        self.assertEqual(code, 0, out)
        lines = out.splitlines()
        self.assertEqual(lines[0], f"[{FAILED}] The following logins failed in the last 30 days:")
        for expected in [
            f"admin from 10.0.0.5: 2 attempts, last {days_ago(1)[:10]} (user admin)",
            f"CORP\\deployer from 10.0.0.5: 1 attempt, last {days_ago(3)[:10]} (probably user deployer)",
            f"mallory from 203.0.113.9: 1 attempt, last {days_ago(4)[:10]} "
            "(no Octopus user has this username or email)",
            f"API-ADM... from 10.0.0.5: 1 attempt, last {days_ago(5)[:10]} (API key of admin, purpose: CLI, "
            "still valid. The audit log message holds the full key: revoke it)",
            f"API-ADM... from 10.0.0.8: 1 attempt, last {days_ago(13)[:10]} (API key of admin, purpose: CLI, "
            "still valid)",
            f"API-ZZZZ... from 10.0.0.5: 1 attempt, last {days_ago(6)[:10]} (API key; no key on this server "
            "matches it (deleted, or from another server))",
            f"API-OLD... from 10.0.0.5: 1 attempt, last {days_ago(7)[:10]} (API key of admin, purpose: Old, "
            "expired)",
            f"API-AGF... from 10.0.0.7: 1 attempt, last {days_ago(10)[:10]} (API key of agent, purpose: Claude, "
            "still valid)",
            f"LoginBanned: deployer from 10.0.0.5: 1 attempt, last {days_ago(11)[:10]} (user deployer)",
            f"IpAddressBanned: IP address 203.0.113.9 banned: 1 time, last {days_ago(12)[:10]}",
        ]:
            self.assertIn(expected, lines)
        self.assertEqual(lines[-1], "# read 15 login events from the last 30 days")

    def test_full_keys_never_printed(self):
        for args in ([], ["--json"]):
            code, out = run("--url", self.url, "--checks", FAILED, *args)
            self.assertEqual(code, 0, out)
            for key in (ADMIN_KEY, UNKNOWN_KEY, OLD_KEY):
                self.assertNotIn(key, out)

    def test_no_failed_logins(self):
        saved = EVENTS[:]
        try:
            EVENTS[:] = [login_failed("admin", 45)]
            code, out = run("--url", self.url, "--checks", FAILED)
            self.assertEqual(code, 0, out)
            self.assertEqual(out.splitlines()[0], f"[{FAILED}] No failed logins in the last 30 days")
        finally:
            EVENTS[:] = saved

    def test_keys_not_read_without_api_key_attempts(self):
        saved = EVENTS[:]
        try:
            EVENTS[:] = [login_failed("admin", 1)]
            self.findings()
            self.assertFalse([p for _, p, _ in FakeOctopus.requests if "/apikeys" in p])
        finally:
            EVENTS[:] = saved

    def test_audit_log_denied_with_other_checks(self):
        FakeOctopus.events_status = 403
        _, checks = self.run_json()
        self.assertEqual(checks[FAILED]["result"], "Error")
        self.assertIn("HTTP 403", checks[FAILED]["error"])
        self.assertEqual(checks[PERPETUAL]["result"], "Warning")
        code, out = run("--url", self.url)
        self.assertEqual(code, 0, out)
        self.assertIn(f"[{FAILED}] Error: reading the audit log failed with HTTP 403 "
                      "(needs permission to view events)", out.splitlines())

    def test_audit_log_denied_alone(self):
        FakeOctopus.events_status = 403
        code, out = run("--url", self.url, "--checks", FAILED)
        self.assertEqual(code, 2, out)
        self.assertIn(f"[{FAILED}] Error: reading the audit log failed with HTTP 403", out)


class ErrorTests(ServerTestCase):
    def assert_error(self, args, env, text):
        code, out = run(*args, env=env)
        self.assertEqual(code, 2, out)
        self.assertIn(text, out)
        return out

    def test_no_credentials(self):
        out = self.assert_error(["--url", self.url], clean_env(), "Error: no credentials")
        self.assertIn(f"[{PERPETUAL}]", out)
        self.assertIn(f"[{AGENT}]", out)
        self.assertIn(f"[{FAILED}]", out)

    def test_no_url(self):
        self.assert_error([], clean_env(OCTOPUS_API_KEY=TEST_KEY), "Error: no server URL")

    def test_url_without_scheme(self):
        self.assert_error(["--url", "octopus.example.com"], clean_env(OCTOPUS_API_KEY=TEST_KEY), "no server URL")

    def test_unknown_check(self):
        self.assert_error(["--url", self.url, "--checks", "OctoLintNope"], clean_env(OCTOPUS_API_KEY=TEST_KEY),
                          "unknown check(s): OctoLintNope")

    def test_wrong_key(self):
        self.assert_error(["--url", self.url], clean_env(OCTOPUS_API_KEY="API-WRONG"),
                          "listing users failed with HTTP 401")

    def test_no_permission_to_list_users(self):
        FakeOctopus.users_status = 403
        self.assert_error(["--url", self.url], clean_env(OCTOPUS_API_KEY=TEST_KEY),
                          "listing users failed with HTTP 403")

    def test_unreachable_server(self):
        with socket.socket() as s:
            s.bind(("127.0.0.1", 0))
            port = s.getsockname()[1]
        self.assert_error(["--url", f"http://127.0.0.1:{port}"], clean_env(OCTOPUS_API_KEY=TEST_KEY),
                          "could not reach")


if __name__ == "__main__":
    unittest.main()
