"""Unit tests for the octolint skill's process_similarity.py.

Run from the repository root:  python -m unittest discover -s test/skill -p "test_*.py"
"""

import importlib.util
import json
import os
import subprocess
import sys
import tempfile
import unittest

SCRIPT = os.path.join(os.path.dirname(__file__), "..", "..", ".claude", "skills", "octolint", "scripts",
                      "process_similarity.py")
CHECK = "OctoLintProcessTemplateCandidates"

spec = importlib.util.spec_from_file_location("process_similarity", SCRIPT)
ps = importlib.util.module_from_spec(spec)
spec.loader.exec_module(ps)


def actions(*types):
    return [{"type": t} for t in types]


def project(name, *types, space=None):
    p = {"name": name, "actions": actions(*types)}
    if space:
        p["space"] = space
    return p


# Seven distinct step kinds, so similarity depends only on order and overlap.
A, B, C, D, E, F, G = ("Octopus.Script", "Octopus.TentaclePackage", "Octopus.Manual", "Octopus.Email",
                       "Octopus.HealthCheck", "Octopus.IIS", "Octopus.Nginx")


def run(projects, *args, stdin=None):
    """Run the script as the skill does and return (exit code, stdout)."""
    if stdin is None:
        with tempfile.NamedTemporaryFile("w", suffix=".json", delete=False, encoding="utf-8") as f:
            json.dump({"projects": projects}, f)
            path = f.name
        try:
            result = subprocess.run([sys.executable, "-I", SCRIPT, path, *args],
                                    capture_output=True, encoding="utf-8", timeout=60)
        finally:
            os.unlink(path)
    else:
        result = subprocess.run([sys.executable, "-I", SCRIPT, *args], input=stdin,
                                capture_output=True, encoding="utf-8", timeout=60)
    return result.returncode, result.stdout


def run_json(projects, *args):
    code, out = run(projects, "--json", *args)
    assert code == 0, out
    return json.loads(out)


class TokenTests(unittest.TestCase):
    def test_step_template_wins_over_action_type(self):
        token = ps.token({"type": "Octopus.Script", "template": "ActionTemplates-12", "templateName": "Slack - Notify"})
        self.assertEqual(token, ("template", "ActionTemplates-12", "Slack - Notify"))

    def test_step_template_without_name_uses_its_id(self):
        self.assertEqual(ps.token({"type": "Octopus.Script", "template": "ActionTemplates-3"})[2], "ActionTemplates-3")

    def test_process_template_uses_slug(self):
        token = ps.token({"type": "Octopus.ProcessTemplate", "processTemplate": "standard-k8s-deploy"})
        self.assertEqual(token, ("process", "standard-k8s-deploy", "Process template: standard-k8s-deploy"))

    def test_known_action_type_gets_friendly_name(self):
        self.assertEqual(ps.token({"type": "Octopus.TentaclePackage"}), ("type", "Octopus.TentaclePackage",
                                                                         "Deploy a Package"))

    def test_unknown_action_type_keeps_its_id(self):
        self.assertEqual(ps.token({"type": "Custom.Thing"})[2], "Custom.Thing")

    def test_missing_type_is_unknown(self):
        self.assertEqual(ps.token({})[1], "unknown")


class SimilarityTests(unittest.TestCase):
    def tokens(self, *types):
        return [ps.token(a) for a in actions(*types)]

    def test_identical_processes_are_fully_similar(self):
        self.assertEqual(ps.similarity(self.tokens(A, B, C), self.tokens(A, B, C)), 1.0)

    def test_disjoint_processes_are_not_similar(self):
        self.assertEqual(ps.similarity(self.tokens(A, B), self.tokens(C, D)), 0.0)

    def test_two_empty_processes_are_not_similar(self):
        self.assertEqual(ps.similarity([], []), 0.0)

    def test_order_matters(self):
        self.assertLess(ps.similarity(self.tokens(A, B, C), self.tokens(C, B, A)), 0.5)

    def test_one_extra_step_is_tolerated(self):
        # 2 * 4 / (4 + 5)
        self.assertAlmostEqual(ps.similarity(self.tokens(A, B, C, D), self.tokens(A, B, E, C, D)), 8 / 9)

    def test_lcs_compares_kind_and_id_not_display_name(self):
        a = [("template", "ActionTemplates-1", "Old name")]
        b = [("template", "ActionTemplates-1", "New name")]
        self.assertEqual(len(ps.lcs(a, b)), 1)

    def test_lcs_returns_common_sequence_in_order(self):
        common = ps.lcs(self.tokens(A, B, C, D), self.tokens(A, C, D, E))
        self.assertEqual([t[1] for t in common], [A, C, D])


class GroupingTests(unittest.TestCase):
    def test_identical_projects_form_one_group(self):
        result = run_json([project("Web", A, B, C), project("Api", A, B, C), project("Worker", A, B, C)])
        self.assertEqual(result["result"], "Warning")
        self.assertEqual(len(result["groups"]), 1)
        group = result["groups"][0]
        self.assertEqual(group["projects"], ["Api", "Web", "Worker"])
        self.assertEqual(group["commonSteps"], ["Run a Script", "Deploy a Package", "Manual Intervention Required"])
        self.assertEqual((group["minSimilarity"], group["maxSimilarity"]), (1.0, 1.0))
        self.assertEqual((group["minSteps"], group["maxSteps"]), (3, 3))

    def test_dissimilar_projects_are_ok(self):
        result = run_json([project("One", A, B, C), project("Two", D, E, F)])
        self.assertEqual(result["result"], "OK")
        self.assertEqual(result["groups"], [])

    def test_projects_with_too_few_steps_are_skipped(self):
        result = run_json([project("Short1", A, B), project("Short2", A, B), project("Long", A, B, C)])
        self.assertEqual(result["projectsCompared"], 1)
        self.assertEqual(result["projectsSkipped"], 2)
        self.assertEqual(result["groups"], [])

    def test_min_steps_option(self):
        result = run_json([project("Short1", A, B), project("Short2", A, B)], "--min-steps", "2")
        self.assertEqual(len(result["groups"]), 1)

    def test_steps_of_one_kind_only_are_not_reported(self):
        result = run_json([project("Scripts1", A, A, A), project("Scripts2", A, A, A)])
        self.assertEqual(result["groups"], [])

    def test_complete_linkage_does_not_chain(self):
        # sim(x, y) = 0.91 and sim(y, z) = 0.83 reach the threshold, but sim(x, z) = 0.73 does not.
        result = run_json([project("x", A, B, C, D, E), project("y", A, B, C, D, E, F),
                           project("z", B, C, D, E, F, G)])
        self.assertEqual([g["projects"] for g in result["groups"]], [["x", "y"]])

    def test_threshold_option(self):
        projects = [project("x", A, B, C, D, E), project("z", B, C, D, E, F, G)]
        self.assertEqual(run_json(projects)["groups"], [])
        self.assertEqual(len(run_json(projects, "--threshold", "0.7")["groups"]), 1)

    def test_similar_but_not_identical_group_reports_ranges(self):
        group = run_json([project("x", A, B, C, D), project("y", A, B, E, C, D)])["groups"][0]
        self.assertEqual((group["minSteps"], group["maxSteps"]), (4, 5))
        self.assertEqual(group["minSimilarity"], 0.89)

    def test_largest_groups_come_first(self):
        result = run_json([project("p1", A, B, C), project("p2", A, B, C),
                           project("q1", D, E, F), project("q2", D, E, F), project("q3", D, E, F)])
        self.assertEqual([len(g["projects"]) for g in result["groups"]], [3, 2])

    def test_space_names_shown_when_several_spaces(self):
        result = run_json([project("Web", A, B, C, space="Default"), project("Web", A, B, C, space="Team B")])
        self.assertEqual(result["groups"][0]["projects"], ["Default/Web", "Team B/Web"])

    def test_space_names_hidden_for_one_space(self):
        result = run_json([project("Web", A, B, C, space="Default"), project("Api", A, B, C, space="Default")])
        self.assertEqual(result["groups"][0]["projects"], ["Api", "Web"])

    def test_step_templates_distinguish_otherwise_identical_scripts(self):
        def with_template(name, template_id):
            return {"name": name, "actions": [{"type": A, "template": template_id, "templateName": template_id},
                                              {"type": B}, {"type": C}]}
        result = run_json([with_template("x", "ActionTemplates-1"), with_template("y", "ActionTemplates-2")],
                          "--threshold", "0.9")
        self.assertEqual(result["groups"], [])


class OutputTests(unittest.TestCase):
    def test_text_output_for_a_group(self):
        code, out = run([project("Web", A, B, C), project("Api", A, B, C)])
        self.assertEqual(code, 0)
        lines = out.splitlines()
        self.assertTrue(lines[0].startswith(f"[{CHECK}] The following projects run the same steps"))
        self.assertEqual(lines[1], "Api, Web (2 projects, 3 steps, 100% similar; "
                                   "shared: Run a Script > Deploy a Package > Manual Intervention Required)")
        self.assertEqual(lines[2], "# compared 2 projects; skipped 0 with fewer than 3 steps; threshold 80%")

    def test_text_output_when_ok(self):
        code, out = run([project("One", A, B, C)])
        self.assertEqual(code, 0)
        self.assertIn(f"[{CHECK}] No groups of projects with similar deployment processes found", out)

    def test_reads_stdin(self):
        code, out = run(None, "--json", stdin=json.dumps({"projects": [project("Web", A, B, C),
                                                                       project("Api", A, B, C)]}))
        self.assertEqual(code, 0)
        self.assertEqual(json.loads(out)["result"], "Warning")

    def test_empty_project_list_is_ok(self):
        self.assertEqual(run_json([])["result"], "OK")


class UnicodeTests(unittest.TestCase):
    """Names in any language must survive a pipe. On Windows, Python otherwise reads and writes piped text in the
    system code page (such as cp1252), which garbles input and crashes on output."""

    NAMES = ["Déploiement Web", "日本 API", "🚀 Worker"]

    def projects(self):
        return [project(name, A, B, C) for name in self.NAMES]

    def test_text_output_from_file(self):
        code, out = run(self.projects())
        self.assertEqual(code, 0, out)
        self.assertIn(", ".join(sorted(self.NAMES, key=str.lower)) + " (3 projects", out)

    def test_json_output_from_stdin(self):
        code, out = run(None, "--json", stdin=json.dumps({"projects": self.projects()}, ensure_ascii=False))
        self.assertEqual(code, 0, out)
        self.assertEqual(sorted(json.loads(out)["groups"][0]["projects"]), sorted(self.NAMES))

    def test_text_output_from_stdin(self):
        code, out = run(None, stdin=json.dumps({"projects": self.projects()}, ensure_ascii=False))
        self.assertEqual(code, 0, out)
        for name in self.NAMES:
            self.assertIn(name, out)


class BadInputTests(unittest.TestCase):
    def test_invalid_json_exits_2(self):
        code, out = run(None, stdin="not json")
        self.assertEqual(code, 2)
        self.assertIn(f"[{CHECK}] Error: could not read signature file", out)

    def test_missing_projects_key_exits_2(self):
        code, _ = run(None, stdin=json.dumps({"items": []}))
        self.assertEqual(code, 2)

    def test_missing_file_exits_2(self):
        result = subprocess.run([sys.executable, "-I", SCRIPT, os.path.join(tempfile.gettempdir(), "no-such-file.json")],
                                capture_output=True, text=True, timeout=60)
        self.assertEqual(result.returncode, 2)


if __name__ == "__main__":
    unittest.main()
