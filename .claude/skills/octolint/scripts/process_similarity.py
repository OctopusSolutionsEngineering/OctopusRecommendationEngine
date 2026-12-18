#!/usr/bin/env python3
"""Find projects whose deployment processes run the same steps in roughly the same order.

The skill implementation of OctoLintProcessTemplateCandidates, which is also
available natively in the Octolint CLI. Groups of such projects are candidates
for a Platform Hub process template.

The skill gathers deployment processes through the Octopus MCP server and writes
a *signature file* that holds only step kinds and names, never property values:

  {
    "projects": [
      {
        "space": "Default",                       # optional; shown when several spaces are compared
        "name": "Pitstop - Web",
        "actions": [                              # enabled actions, in process order
          {"type": "Octopus.TentaclePackage"},
          {"type": "Octopus.Script", "template": "ActionTemplates-12", "templateName": "Slack - Notify"},
          {"type": "Octopus.ProcessTemplate", "processTemplate": "standard-k8s-deploy"}
        ]
      }
    ]
  }

Each action becomes one token: the step template (when "template" is set), the
process template slug (for Octopus.ProcessTemplate), else the ActionType.

Similarity between two projects = 2 * LCS / (len(a) + len(b)), where LCS is the
longest common subsequence of their tokens, so it rewards the same steps in the
same order and tolerates a few extra or missing steps. Projects are grouped with
complete linkage: every pair inside a group must reach the threshold, so groups
don't drift through chains of partial matches. A group is reported only if the
steps all its members share (their common sequence) has at least --min-steps
steps of at least two different kinds, so "three Run a Script steps" alone
doesn't count.

Standard library only. Reads the file given as an argument, or stdin.
Exit codes: 0 = check ran (OK or Warning), 2 = bad input.
"""

import argparse
import json
import sys

CHECK = "OctoLintProcessTemplateCandidates"

FRIENDLY = {
    "Octopus.Script": "Run a Script",
    "Octopus.TentaclePackage": "Deploy a Package",
    "Octopus.IIS": "Deploy to IIS",
    "Octopus.WindowsService": "Deploy a Windows Service",
    "Octopus.Manual": "Manual Intervention Required",
    "Octopus.Email": "Send an Email",
    "Octopus.HealthCheck": "Health Check",
    "Octopus.DeployRelease": "Deploy a Release",
    "Octopus.TransferPackage": "Transfer a Package",
    "Octopus.Nginx": "Deploy to NGINX",
    "Octopus.JavaArchive": "Deploy Java Archive",
    "Octopus.AzureAppService": "Deploy an Azure App Service",
    "Octopus.AzurePowerShell": "Run an Azure Script",
    "Octopus.AzureResourceGroup": "Deploy an Azure Resource Manager template",
    "Octopus.AwsRunScript": "Run an AWS CLI Script",
    "Octopus.AwsRunCloudFormation": "Deploy an AWS CloudFormation template",
    "Octopus.AwsUploadS3": "Upload a package to an AWS S3 bucket",
    "aws-ecs": "Deploy Amazon ECS Service",
    "aws-ecs-update-service": "Update Amazon ECS Service",
    "Octopus.KubernetesDeployRawYaml": "Deploy raw Kubernetes YAML",
    "Octopus.KubernetesDeployContainers": "Deploy Kubernetes containers",
    "Octopus.KubernetesRunScript": "Run a kubectl script",
    "Octopus.Kubernetes.Kustomize": "Kustomize",
    "Octopus.HelmChartUpgrade": "Upgrade a Helm Chart",
    "Octopus.TerraformApply": "Apply a Terraform template",
    "Octopus.TerraformDestroy": "Destroy Terraform resources",
    "Octopus.TerraformPlan": "Plan to apply a Terraform template",
    "Octopus.DockerRun": "Run a Docker Container",
    "Octopus.TomcatDeploy": "Deploy to Tomcat via Manager",
    "Octopus.WildFlyDeploy": "Deploy to WildFly or EAP",
    "Octopus.Certificate.Import": "Import Certificate",
}


def token(action):
    if action.get("template"):
        return ("template", action["template"], action.get("templateName") or action["template"])
    if action.get("type") == "Octopus.ProcessTemplate" and action.get("processTemplate"):
        slug = action["processTemplate"]
        return ("process", slug, f"Process template: {slug}")
    kind = action.get("type") or "unknown"
    return ("type", kind, FRIENDLY.get(kind, kind))


def lcs(a, b):
    """Longest common subsequence of two token lists (keys only compared)."""
    rows = [[0] * (len(b) + 1) for _ in range(len(a) + 1)]
    for i in range(len(a) - 1, -1, -1):
        for j in range(len(b) - 1, -1, -1):
            rows[i][j] = rows[i + 1][j + 1] + 1 if a[i][:2] == b[j][:2] else max(rows[i + 1][j], rows[i][j + 1])
    out, i, j = [], 0, 0
    while i < len(a) and j < len(b):
        if a[i][:2] == b[j][:2]:
            out.append(a[i])
            i, j = i + 1, j + 1
        elif rows[i + 1][j] >= rows[i][j + 1]:
            i += 1
        else:
            j += 1
    return out


def similarity(a, b):
    return 2 * len(lcs(a, b)) / (len(a) + len(b)) if a or b else 0.0


def main():
    # Always read and write UTF-8. With a pipe (as when an assistant runs this script),
    # Windows otherwise uses the system code page, which garbles project names on the
    # way in and can't hold every name on the way out.
    sys.stdin.reconfigure(encoding="utf-8")
    sys.stdout.reconfigure(encoding="utf-8")

    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("file", nargs="?", help="signature JSON file (default: stdin)")
    parser.add_argument("--threshold", type=float, default=0.8,
                        help="minimum similarity between every pair in a group, 0-1 (default 0.8)")
    parser.add_argument("--min-steps", type=int, default=3,
                        help="minimum steps in a project and in a group's common sequence (default 3)")
    parser.add_argument("--json", action="store_true", help="print JSON instead of Octolint text")
    args = parser.parse_args()

    try:
        data = json.load(open(args.file, encoding="utf-8") if args.file else sys.stdin)
        projects = data["projects"]
    except (OSError, ValueError, KeyError, TypeError) as e:
        print(f"[{CHECK}] Error: could not read signature file: {e}")
        sys.exit(2)

    multi_space = len({p.get("space") for p in projects}) > 1
    items = []
    for p in projects:
        tokens = [token(a) for a in p.get("actions", [])]
        if len(tokens) >= args.min_steps:
            name = f"{p['space']}/{p['name']}" if multi_space and p.get("space") else p["name"]
            items.append((name, tokens))
    skipped = len(projects) - len(items)

    n = len(items)
    sim = {}
    for i in range(n):
        for j in range(i + 1, n):
            sim[i, j] = similarity(items[i][1], items[j][1])

    # Complete-linkage agglomerative grouping.
    clusters = [[i] for i in range(n)]

    def pair(i, j):
        return sim[min(i, j), max(i, j)]

    for (i, j), s in sorted(sim.items(), key=lambda kv: -kv[1]):
        if s < args.threshold:
            break
        ci = next(c for c in clusters if i in c)
        cj = next(c for c in clusters if j in c)
        if ci is cj:
            continue
        if all(pair(x, y) >= args.threshold for x in ci for y in cj):
            ci.extend(cj)
            clusters.remove(cj)

    groups = []
    for c in clusters:
        if len(c) < 2:
            continue
        common = items[c[0]][1]
        for k in c[1:]:
            common = lcs(common, items[k][1])
        if len(common) < args.min_steps or len({t[:2] for t in common}) < 2:
            continue
        sims = [pair(x, y) for x in c for y in c if x < y]
        lengths = [len(items[k][1]) for k in c]
        groups.append({
            "projects": sorted((items[k][0] for k in c), key=str.lower),
            "minSimilarity": round(min(sims), 2),
            "maxSimilarity": round(max(sims), 2),
            "minSteps": min(lengths),
            "maxSteps": max(lengths),
            "commonSteps": [t[2] for t in common],
        })
    groups.sort(key=lambda g: (-len(g["projects"]), -g["minSimilarity"], g["projects"][0].lower()))

    if args.json:
        print(json.dumps({"projectsCompared": n, "projectsSkipped": skipped,
                          "threshold": args.threshold, "result": "Warning" if groups else "OK",
                          "groups": groups}, indent=2))
        return

    if groups:
        print(f"[{CHECK}] The following projects run the same steps in roughly the same order. "
              "Consider moving the shared steps into a process template:")
        for g in groups:
            steps = f"{g['minSteps']}" if g["minSteps"] == g["maxSteps"] else f"{g['minSteps']}-{g['maxSteps']}"
            pct = (f"{g['minSimilarity']:.0%}" if g["minSimilarity"] == g["maxSimilarity"]
                   else f"{g['minSimilarity']:.0%}-{g['maxSimilarity']:.0%}")
            print(f"{', '.join(g['projects'])} ({len(g['projects'])} projects, {steps} steps, {pct} similar; "
                  f"shared: {' > '.join(g['commonSteps'])})")
    else:
        print(f"[{CHECK}] No groups of projects with similar deployment processes found")
    print(f"# compared {n} projects; skipped {skipped} with fewer than {args.min_steps} steps; "
          f"threshold {args.threshold:.0%}")


if __name__ == "__main__":
    main()
