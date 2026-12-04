"""Unit tests for the octolint skill's api_key_checks.py, against a fake Octopus API.

Run from the repository root:  python -m unittest discover -s test/skill -p "test_*.py"
"""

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
TEST_KEY = "fake-octolint-unit-test-credential"  # Not a real key: only the fake server accepts it.

# The fake server's page size, smaller than the script's take, so paging is exercised.
SERVER_PAGE_SIZE = 2

USERS = [
    {"Id": "Users-1", "Username": "admin", "IsService": False},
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
         "Created": "2026-01-01T00:00:00Z", "Expires": "2027-01-01T00:00:00Z"},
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


class FakeOctopus(BaseHTTPRequestHandler):
    """Serves /api/users and /api/users/{id}/apikeys with Octopus-style paging."""

    users_status = 200        # set to 401/403 to fail the user listing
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
        self.assertEqual(lines[-1], "# scanned 5 users; skipped 1: locked (HTTP 403)")

    def test_names_outside_the_windows_code_page(self):
        # On Windows, piped output otherwise uses the system code page and crashes on these characters.
        code, out = run("--url", self.url)
        self.assertEqual(code, 0, out)
        self.assertIn("API-LEG... (deployer, service account, purpose: Déploiement デプロイ 🚀, created unknown, "
                      "last used unknown)", out.splitlines())
        _, checks = self.run_json()
        legacy = next(f for f in checks[PERPETUAL]["findings"] if f["key"] == "API-LEG...")
        self.assertEqual(legacy["purpose"], "Déploiement デプロイ 🚀")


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
