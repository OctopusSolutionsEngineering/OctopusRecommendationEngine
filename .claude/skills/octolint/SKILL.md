---
name: octolint
description: Audit an Octopus Deploy space for configuration problems and best-practice violations, the same way the Octolint CLI (OctopusRecommendationEngine) does, but using the Octopus MCP server instead of the Go binary. Use when the user asks to lint, audit, health-check, review or "run octolint" against an Octopus space, or asks for recommendations about unused projects/variables/targets/tenants, insecure feeds/K8s targets/webhooks, unavailable or unreachable targets and workers, SHA1 certificates, unrotated accounts, perpetual or full-access AI agent API keys, failed logins in the audit log, service accounts or AI agent service accounts with administrative access, retention policies, default step names, too many environments or steps, projects with similar deployment processes (process template candidates), Platform Hub policies that are missing or inactive, Platform Hub process templates that are missing, unpublished or unused, deployments queued too long, or naming conventions (regex checks).
---

# Octolint via the Octopus MCP server

This skill reproduces the 31 checks of Octolint (this repository), plus twelve
skill-only checks: four for security (`OctoLintFullAccessAgentKeys`,
`OctoLintAdminServiceAccounts`, `OctoLintAdminAgentServiceAccounts`,
`OctoLintFailedLogins`) and eight for organization
(`OctoLintProcessTemplateCandidates`, run only when the user opts in;
`OctoLintUnavailableTargets` and `OctoLintUnavailableWorkers`; and five
Platform Hub policy and process-template checks). It is a
read-only audit driven through the `octopusdeploy` MCP tools, plus two bundled
scripts: one for the API-key checks MCP can't reach, and one that compares
deployment processes. The per-check logic, thresholds and messages are in
[references/checks.md](references/checks.md) — read it before running checks.

## Ground rules

- **Read-only.** Only use curated read tools and `execute` with `method: "GET"`.
  Never POST/PUT/PATCH/DELETE, never create releases, deploy, or run runbooks.
  If a finding suggests a fix, describe it; do not apply it.
- **Prefer `execute` GET for raw data.** Curated tools (`find_deployment_targets`,
  `list_projects`, ...) return slim summaries that omit fields the checks need
  (endpoint TLS settings, certificate algorithms, retention policies,
  persistence settings). Use `execute` against `/api/{spaceId}/...` instead.
  `execute` `query` values must be **strings** (`{"take": "1000"}`, not `1000`).
- **Don't leak secrets.** Raw responses can contain webhook URLs with tokens,
  variable values (including sensitive ones) and credentials metadata. Report
  resource names and IDs, not values, unless the check needs a value shown
  (e.g. container image, release template).
- **Discover endpoints with `grep_llms_txt`** when unsure of a path; never read
  `octopus://api/llms.txt` directly.
- **Page everything.** Use `take` = `"1000"` and follow `Links["Page.Next"]`, or
  honour the scan limits below.

## Step 1 — Resolve inputs

1. Space: if the user didn't name one, call `list_spaces`; use the default space
   only if there is exactly one obvious choice, otherwise ask. Record both the
   space **name** (curated tools) and **ID** (`execute` paths).
2. Options (all optional; same names and defaults as the Octolint CLI):
   | Option | Default | Used by |
   |---|---|---|
   | `onlyTests` / `skipTests` | all | check selection (comma-separated IDs) |
   | `maxEnvironments` | 10 | OctoLintEnvironmentCount |
   | `maxDaysSinceLastTask` | 30 | OctoLintUnusedProjects, OctoLintUnusedTenants |
   | `failedLoginDays` | 30 | OctoLintFailedLogins (skill-only): days of audit log to scan |
   | `processSimilarityThreshold` / `minTemplateSteps` | 0.8 / 3 | OctoLintProcessTemplateCandidates (skill-only) |
   | per-check scan limits (`maxUnusedVariablesProjects`, ...) | 100 | cap on projects/targets/tenants scanned; 0 = all |
   | `maxUnavailableTargets` / `maxUnavailableWorkers` | 100 / 100 | OctoLintUnavailableTargets / OctoLintUnavailableWorkers (skill-only); 0 = all |
   | `excludeProjects`, `excludeProjectsRegex`, `excludeProjectsExcept` | none | project filtering for project-based checks |
   | `variableNameRegex`, `targetNameRegex`, `targetRoleRegex`, `lifecycleNameRegex`, `projectReleaseTemplateRegex`, `projectStepWorkerPoolRegex`, `containerImageRegex` | empty | naming checks — **skip the check when its regex is empty** |
   If the repo has an `octolint.yaml`, read it for these values.
3. `OctoLintProcessTemplateCandidates` is **opt-in**: it compares every
   project's deployment process with every other, which adds time on large
   instances, and its findings are suggestions rather than problems. Run it only
   if the user wants it:
   - If they already asked for it (named the check, asked about process
     templates or similar processes, or listed it in `onlyTests`), run it
     without asking.
   - If they excluded it (`skipTests`, or `onlyTests` without it), or asked for
     a narrower audit that leaves it out (for example "only the security
     checks"), don't run it and don't ask.
   - Otherwise, ask once, in the same message as any other Step 1 question.
     Use **exactly** the text below, word for word, as its own paragraph. Don't
     reword, shorten, translate or merge it with another question, so users
     always see the same question:

     > Do you also want me to look for process template candidates? That's projects whose deployment processes run the same steps in roughly the same order, so the shared steps could become one process template. It compares every project's process, so it adds time on large instances. (yes/no)

     If your client has a tool for asking the user questions, pass this text
     unchanged as the question, with the options "Yes" and "No". Run the check
     only on a clear yes; if the user declines or doesn't answer, don't run it.
4. Tell the user the scope (space, checks, limits, and whether the process
   template comparison is included) in one line, then start.

## Step 2 — Gather shared data once

Fetch these once and reuse them across checks (only the ones the selected
checks need):

| Data | Call |
|---|---|
| Projects (full) | `execute GET /api/{spaceId}/projects?take=1000` |
| Project groups | `execute GET /api/{spaceId}/projectgroups/all` |
| Environments | `execute GET /api/{spaceId}/environments?take=1000` |
| Lifecycles | `execute GET /api/{spaceId}/lifecycles?take=1000` |
| Channels | `execute GET /api/{spaceId}/channels?take=1000` |
| Deployment targets | `execute GET /api/{spaceId}/machines?take=1000` |
| Workers | `execute GET /api/{spaceId}/workers?take=1000` |
| Worker pools | `execute GET /api/{spaceId}/workerpools/all` |
| Tenants | `execute GET /api/{spaceId}/tenants?take=1000` |
| Accounts | `execute GET /api/{spaceId}/accounts/all` |
| Certificates | `execute GET /api/{spaceId}/certificates?take=1000` |
| Feeds | `execute GET /api/{spaceId}/feeds?take=1000` |
| Runbooks | `execute GET /api/{spaceId}/runbooks?take=1000` |
| Subscriptions | `execute GET /api/{spaceId}/subscriptions/all` |
| Platform Hub (instance-wide, once per audit) | Git ref from `execute GET /api/platformhub/versioncontrol` (`DefaultBranch`), then `/api/platformhub/{gitRef}/policies` and `/api/platformhub/{gitRef}/processtemplates`; details in `references/checks.md` |

`take=1000` is the page size, not a cap on the total. Page every call in this
table: follow `Links["Page.Next"]` until there is no next page, so a space with
more than 1000 projects (or targets, tenants, ...) is read in full. The `/all`
endpoints return everything in one response. Scan limits apply later, to the
per-check work, not to these lists.

For large datasets, an `/all` endpoint may be less performant than the paged
method: the server builds the whole list in one response, which can be slow or
time out. When a list is large (for example thousands of accounts or project
groups), use the paged endpoint instead (the same path without `/all`, with
`take` and `Links["Page.Next"]`), and tell the user why.

Apply the project filters (`excludeProjects*`) and the per-check scan limit
before per-project work. Skip disabled projects where the check says so.

Per-project data is cheapest fetched **in bulk**, not one call per project:

| Data | Bulk call |
|---|---|
| Deployment processes (DB projects) | `execute GET /api/{spaceId}/deploymentprocesses` with `ids=<comma-separated DeploymentProcessIds>` and `take=1000` |
| Project variable sets (DB projects) | `execute GET /api/{spaceId}/variables/all` with `ids=<comma-separated VariableSetIds>` |
| Runbook processes | `execute GET /api/{spaceId}/runbookProcesses?take=1000` |
| Recent tasks (unused projects) | `execute GET /api/tasks` with `spaces={spaceId}`, `take=1000`, paging back until older than the window; group by `ProjectId`. Tasks have no `TenantId`, so unused tenants are queried per tenant (see `references/checks.md`) |
| Recent events (admin deployments, queue time) | one `find_events` over the whole window, grouped by project |

Version-controlled projects (`IsVersionControlled`) are the exception: fetch
their process and variables one by one at the default branch, using the plain
branch name (`main`, not `refs/heads/main`).

### Delegating

For more than ~20 projects, split the checks across parallel subagents
(security / infrastructure & org / project processes / duplicated variables /
unused variables split by project name). This keeps raw JSON out of the main
context. Give each subagent:
- the space name and ID, and the paths of this file and `references/checks.md`;
- the read-only and no-secrets rules above, word for word;
- the instruction to return only findings in Octolint format, plus one line per
  check on anything uncertain;
- the instruction to **delete any working files it wrote** (scripts, cached
  JSON) before reporting, because they may hold variable values.

When they finish, check the scratchpad yourself and delete anything left.

## Step 3 — Run the checks

Run each selected check exactly as specified in
[references/checks.md](references/checks.md), grouped as Octolint does:
Security → Organization → Performance → Naming.

If a call fails for one item (404, permission), skip that item and continue,
like Octolint's permissive error handler; if a whole check cannot run, report it
as **Error** with the reason.

The API-key checks, `OctoLintPerpetualApiKeys` and
`OctoLintFullAccessAgentKeys`, and `OctoLintFailedLogins` don't use MCP,
because the MCP server denylists API-key endpoints and the failed-login check
needs them to name the owner of a key used in a failed login. Run the bundled
`scripts/api_key_checks.py` once (Python 3, standard library only; on Windows
use `py`) with `--url <server>` and `--days <failedLoginDays>`. It runs all
three checks in one pass; use `--checks` to pick some. It reads credentials from
`OCTOPUS_API_KEY`, `OCTOPUS_CLI_API_KEY` or `OCTOPUS_ACCESS_TOKEN`. Never ask for
a key in chat. Details are in `references/checks.md`.

If the user opted in (Step 1), `OctoLintProcessTemplateCandidates` compares
deployment processes with the bundled `scripts/process_similarity.py`. Build its signature file (step kinds
only, no property values) from the processes already fetched for the other
checks, covering every space in the audit at once, run the script, then delete
the file. Details are in `references/checks.md`.

## Step 4 — Verify, then report

Before reporting, re-check the most serious security findings with a narrow,
values-free query (for example, fetch only `Type` / `IsSensitive` for the
variables involved). Report anything confirmed under a **Fix first** heading
above the per-check blocks.

Also report things the checks reveal but don't test for. The main one: the
duplicated-variables check only compares `String` variables, so any
password/secret/token/key-named variable that shows up there is not Sensitive.
Only call it a plain-text secret if its value is a literal; a value made up
entirely of `#{...}` references stores no secret. See the DuplicatedVariables
side finding in `references/checks.md`.

A failed login whose audit log message holds a full API key that is still
valid also goes under **Fix first**: anyone who can read the audit log can use
that key until it is revoked.

Output in Octolint's format, one block per check that is not OK:

```
[CheckId] Message:
item 1
item 2
```

Then a summary table: check ID, category, result (OK / Warning / Error / Not
run — no credentials / Skipped — no regex / Skipped — not requested), finding count. Put warnings first, then errors,
then OK. Note any scan limits that truncated the scan (for example "scanned 100
of 312 projects"), and carry over each check's caveats (unused-variable
detection is naive text search and has false positives).

Offer, in one line, to save the full report as a file or artifact.
