# Octolint checks — MCP implementation reference

Each entry: **ID** · category · source file · data · logic · message on failure.
`{sid}` = space ID. "Projects" means the filtered, limit-capped project list.
All `execute` calls are `GET`; query values are strings.

Shared helpers (from `internal/checks/special_variables.go` and `default_steps.go`):

- **Ignore variable** if its name is `OctopusPrintVariables` or
  `OctopusPrintEvaluatedVariables`, or contains `:` (JSON substitution) or `[`
  (indexed/group variable).
- **Default step names**: Run a Script, Run an Azure Script, Run an AWS CLI
  Script, Run gcloud in a Script, Deploy an Azure Resource Manager template, Run
  a Service Fabric SDK PowerShell Script, Run a kubectl CLI Script, Deploy a
  Package, Deploy to IIS, Deploy a Windows Service, Deploy an Azure Web App (Web
  Deploy), Deploy a Service Fabric App, Deploy an Azure Cloud Service, Upload a
  package to an AWS S3 bucket, Deploy to NGINX, Transfer a Package, Deploy Java
  Archive, Deploy a VHD, Deploy Amazon ECS Service, Update Amazon ECS Service,
  Deploy an AWS CloudFormation template, Apply an AWS CloudFormation Change Set,
  Delete an AWS CloudFormation stack, Deploy a Bicep template, Deploy an Azure
  App Service, Import Certificate, Deploy a certificate to Tomcat, Configure
  certificate for WildFly or EAP, Deploy a keystore to the filesystem, Create a
  Docker Network, Run a Docker Container, Stop a Docker Resource, Deploy to
  Tomcat via Manager, Start/Stop App in Tomcat, Deploy to WildFly or EAP,
  Enable/Disable deployment in WildFly or EAP, Deploy raw Kubernetes YAML,
  Kustomize, Upgrade a Helm Chart, Deploy Kubernetes containers, Deploy
  Kubernetes config map resource, Deploy Kubernetes ingress resource, Deploy
  Kubernetes secret resource, Apply a Terraform template, Destroy Terraform
  resources, Plan to apply a Terraform template, Plan a Terraform destroy, Send
  an Email, Health Check, Manual Intervention Required, Deploy a Release, Jira
  Service Desk Change Request.
- **Deployment process for a project**: `get_deployment_process` with
  `projectId` and `includeDetails: true`. For a version-controlled project
  (`IsVersionControlled`), pass `branchName` = the project's
  `PersistenceSettings.DefaultBranch`. If the project has no process (404),
  treat it as zero steps. If the tool fails for a version-controlled project,
  fall back to `execute GET /api/{sid}/projects/{projectId}/{branch}/deploymentprocesses`
  with the plain branch name; it returns the same process.
- **Bulk deployment processes**: `execute GET /api/{sid}/deploymentprocesses`
  with `ids=<comma-separated DeploymentProcessIds>` and `take` = `"1000"`. The
  response is paged, so without `take` a long ID list can be cut off; follow
  `Links["Page.Next"]` if present.
- **Where processes come from** (every check that reads deployment
  processes): database-stored projects with the bulk call above,
  version-controlled projects one by one with `get_deployment_process` at the
  default branch. Fetch them once and share them across checks.
- **Two process shapes**: the bulk call returns PascalCase throughout
  (`Steps`, `Name`, `Actions`). `get_deployment_process` returns lowercase
  step-level keys (`steps`, `name`, `actions`), but the action objects inside
  keep PascalCase (`Name`, `ActionType`, `IsDisabled`, `Properties`). Handle
  both when merging.
- **Disabled step**: actions carry `IsDisabled`; steps have no disabled field
  of their own in either shape. Treat a step as disabled when every one of its
  actions is disabled.
- **Reading saved responses**: when a script reads a response the client saved
  to a file, open it with `encoding='utf-8'`. Some responses (process
  templates, for example) hold characters that Windows' default encoding
  can't decode.
- **Space prefix**: in a multi-space audit, prefix each finding line with the
  space name and a colon (`Default: Project`). The exception is
  `OctoLintProcessTemplateCandidates`, whose groups can span spaces: keep the
  script's `Space/Project` names inside each group line.

---

## Security

### OctoLintUnrotatedAccounts
`security/octopus_unrotated_accounts_check.go`
- Data: accounts.
- Skip **all OIDC account types**: they use short-lived federated tokens and
  hold no long-lived secret to rotate. That means any `AccountType` containing
  `Oidc` (case-insensitive), currently `AmazonWebServicesOidcAccount`,
  `AzureOidc` and `GenericOidcAccount`, so new OIDC types are covered too.
  (The Octolint binary skips only the AWS and Azure OIDC types; this skill
  deliberately also skips `GenericOidcAccount`.)
- For each other account: `find_events` with `regardingAny: [accountId]`,
  `from` = now − 90 days, `excludeDifference: true`. Flag the account if no event
  has category `Modified` and lists the account in `RelatedDocumentIds`.
- Message: `The following accounts have not been updated in 90 days:`

### OctoLintDeploymentQueuedByAdmin
`security/octopus_deployment_queued_by_admin.go`
- Admin teams: `execute GET /api/teams` with `partialName` = each of
  `Octopus Administrators`, `Space Managers`, `Octopus Managers`,
  `includeSystem=true`, `take=1`, **and** `spaces={sid}`. Without `spaces`, the
  space-level "Space Managers" team is not returned (Octolint has this gap too).
  Collect `MemberUserIds`.
- Bulk alternative: one `find_events` for `DeploymentQueued` over the 3-month
  window, grouped by project (keep ≤ 100 per project). Match admins by the
  event's `UserId` against `MemberUserIds`, with no per-username lookup.
- Per project (limit `maxDeploymentsByAdminProjects`): `find_events` with
  `eventCategories: ["DeploymentQueued"]`, `projects: [id]`, `from` = now − 3
  months, `take: 100`, `excludeDifference: true`. Ignore events whose
  `Username` is `system`. Resolve each username (`execute GET /api/users`
  `filter=<username>`, `take=1`); if the user is in an admin team, record it.
- Message: `The following projects were deployed by admins. Consider creating a limited user account to perform deployments:` — lines `Project (user1,user2)`.

### OctoLintPerpetualApiKeys
`security/octopus_perpetual_api_keys_check.go`
- Not reachable through MCP: the server's `execute` tool denylists API-key
  endpoints (`sensitivePath`). Run the bundled script instead, which calls the
  REST API directly with GET requests only and runs its three checks (this
  one, `OctoLintFullAccessAgentKeys` and `OctoLintFailedLogins`) in one pass:
  ```
  py|python3 <skill dir>/scripts/api_key_checks.py --url <server URL> --days <failedLoginDays>
  ```
  (`--checks OctoLintPerpetualApiKeys` for this check alone, `--json` for
  structured output). It lists all users, reads `/api/users/{id}/apikeys`, and
  flags every key with no `Expires` (excluding user `guest`). It prints the key
  hint, or the key's resource ID (`apikeys-…`, not a secret) when there is no
  hint, never the full key.
- **Deliberate difference from the Go check:** the binary also requires a stored
  hint (`k.APIKey.Hint != nil`), so it silently skips older keys that have none.
  On the demo server that hid 3 of 4 perpetual keys, all full-access keys from
  2019–2021, two still in active use. The skill flags them.
- Each line also shows the account kind (user or service account), purpose,
  created date and last-used date. In the report, point out old keys that are
  still in use: those are the ones to rotate first.
- Credentials come from the environment only: `OCTOPUS_API_KEY` /
  `OCTOPUS_CLI_API_KEY`, or `OCTOPUS_ACCESS_TOKEN`. **Never** ask the user to
  paste a key into the chat or pass one as an argument. If the script exits 2
  for missing credentials, report the check as *Not run* and tell the user to
  set one of those variables in their own shell. The server URL is the one the
  MCP server says it is connected to, or `OCTOPUS_URL` / `OCTOPUS_CLI_SERVER`.
- Listing every user's keys needs admin-level permission to view users; users
  the key can't read are skipped and counted on the `#` summary line.
- Exit 0 = ran (OK or Warning; a single check that couldn't run prints
  `[CheckId] Error: ...` and the others still report); exit 2 = nothing could
  run (report each selected check as Error with the printed reason).

### OctoLintFullAccessAgentKeys
CLI implementation: `security/octopus_security_skill_checks.go`. For this
skill's audit, it runs in the same `scripts/api_key_checks.py` pass
(`--checks OctoLintFullAccessAgentKeys` for this check alone), with the same
credential, permission and exit-code rules as `OctoLintPerpetualApiKeys`.
- Data: every user's API keys (`/api/users/{id}/apikeys`).
- Flag keys with `ActorType == "AiAgent"` (issued to an AI agent rather than a
  person) **and** `AccessLevel == "FullAccess"`. Unlike the perpetual-key check,
  Keys with no hint are flagged, identified by key ID.
- Why: an AI agent acting with a full-access key can do anything its user can,
  including writes and deletes. Agent keys should use the narrowest access
  level that does the job, and should expire.
- Message: `The following AI agent API keys have full access. Consider issuing agent keys with a narrower access level:` — lines `API-ABCD... (username, purpose: X, expires YYYY-MM-DD | never expires)`.

### OctoLintFailedLogins
CLI implementation: `security/octopus_security_skill_checks.go`; the CLI option
`-failedLoginDays` defaults to 30. For this skill's audit, it runs in the same
`scripts/api_key_checks.py` pass
(`--checks OctoLintFailedLogins` for this check alone), with the same
credential rules as `OctoLintPerpetualApiKeys`. Option `failedLoginDays`
(default 30), passed as `--days`.
- Data: the server-wide audit log, `GET /api/events` with
  `eventCategories=LoginFailed,LoginBanned,IpAddressBanned` and `from` = now −
  `failedLoginDays`, paged. Login events belong to no space. Reading them needs
  permission to view events; if that is refused, this check reports **Error**
  and the other two still run.
- `LoginFailed` messages read `Login failed for <name> from <ip>`. Attempts are
  grouped by category, name (case ignored) and IP address, most attempts first.
  Each `<name>` is classified:
  - **Username or email.** Matched to an Octopus user by username or email
    (`user X`). Failing that, the account part of `DOMAIN\user` or
    `user@domain` is matched against the same part of each user's username and
    email (`probably user X`, only when exactly one user matches). Otherwise
    `no Octopus user has this username or email`: a mistyped name, a user who
    has never signed in through that provider, or someone guessing names.
  - **API key** (`API-` followed by 4 or more letters or digits, optionally
    masked). A request sent an API key Octopus refused, in the `X-Octopus-ApiKey`
    header or typed as a username. Current Octopus versions log the key masked to
    its first 8 characters (`Login failed for API-KN1D•••••••• from <ip>`),
    which is the same length as a key's hint. The script reads every user's keys
    (only when such an attempt exists) and names the user whose key hint matches:
    valid, expired, several candidates, or none (deleted, or from another
    server). A valid key that failed is worth a look: the key is right but
    something else refused it, or a different key shares its hint. If a server
    logs the key **unmasked** (24 or more characters), a valid one is a **Fix
    first** item: the audit log message holds the full key, readable by anyone
    who can view events. Revoke it.
  - **Unexpanded variable** (`${X}`, `$(X)`, `$X`, `#{X}`, `%X%`, `{{X}}`). A
    script sent its placeholder instead of the credential; when the name looks
    like a credential (API key, token, secret, password), it says so. Use the IP
    address to find the script.
- When the event itself names a key (`ApiKeyId` or `ApiKeyHint`) or a user
  (`UserId` other than `users-system`), that is used instead: the log already
  says who it was. `LoginBanned` and `IpAddressBanned` events are listed with
  their category in front; an IP ban shows its message as is.
- Full keys are never printed: anything shaped like a key is cut to its first
  8 characters, the length Octopus shows as a hint.
- Message: `The following logins failed in the last N days:` — lines
  `name from ip: N attempts, last YYYY-MM-DD (user X | probably user X | no Octopus user has this username or email | API key of X, purpose: Y[, expired | , still valid...] | an unexpanded variable...)`.
  OK: `No failed logins in the last N days`.

### Administrative access (shared definition for the two checks below)
An account has **administrative access** if its *effective* permissions (all
teams, built-in and custom roles) include any of the following. Use permissions,
not team or role names, so renamed teams and custom roles are caught too.
- **System administrator:** system permission `AdministerSystem`.
- **System manager-level:** any of the system permissions `ConfigureServer`,
  `UserEdit`, `UserRoleEdit`, `TeamCreate`, `TeamEdit`, `SpaceCreate`,
  `SpaceEdit`, `SpaceDelete` (control over users, roles or spaces).
- **Space admin in space X:** space permission `TeamCreate` or `TeamEdit` in that
  space. Whoever can edit teams can grant any role, including to themselves, so
  this is admin in practice. It matches the built-in Space manager role and
  custom roles that include team editing.

Levels, highest first: **System administrator** > **System manager-level** >
**Space admin**. An account can match several (a system administrator also has
`TeamEdit` in every space); report only the highest, and add the space names
only when the highest level is Space admin.

How to read effective permissions (all GET, all through MCP):
1. Spaces: `list_spaces`, to get the space IDs (joined with commas) and to map
   IDs to names in the report.
2. `execute GET /api/users/{id}/permissions` with `includeSystem=true` **and**
   `spaces=<comma-separated space IDs>`. Without `spaces`, `SpacePermissions`
   comes back empty, so every space admin would be missed.
   - `SystemPermissions`: array of system permission names.
   - `SpacePermissions`: object keyed by permission name. Each value is an
     array of `{SpaceId, RestrictedToProjectIds, RestrictedToEnvironmentIds,
     RestrictedToTenantIds, RestrictedToProjectGroupIds}`. The restriction
     arrays hold markers such as `projects-all` / `projects-unrelated`, not
     real IDs. An account is space admin in every `SpaceId` listed under
     `TeamCreate` or `TeamEdit`, whatever the restriction markers say.
   - `Teams`: the account's teams (Name, Id, SpaceId). No separate
     `/teams` call is needed.
3. Which teams grant the admin rights: the response doesn't say which team
   gives which permission. For each of the account's teams, read
   `execute GET /api/teams/{teamId}/scopeduserroles` (works for system and
   space teams, with no space prefix). Then read just those roles with
   `execute GET /api/userroles` and `ids=<comma-separated UserRoleIds>`
   (role → `GrantedSystemPermissions` / `GrantedSpacePermissions`); unfiltered,
   that endpoint returns every role with full descriptions and is large.
   List only the teams that grant the **reported (highest) level**. If one team
   grants several levels (Octopus Administrators gives System administrator
   *and* Space manager), it is listed once. The built-in `Everyone` team has no
   roles by default, so it normally drops out.

**Response size:** you can't tell in advance which permission responses will
be large. A non-admin's is small (a few KB) and comes back inline; an admin's
is about 57 KB (a system administrator in a 2-space instance), so the harness
saves it to a file instead. Run these checks in a subagent where possible. For
each response: if the output was saved to a file, parse that file with a
one-off script; if it came back inline, read only the fields below. Either
way, keep only: username, type, highest level, spaces (for space admin) and
granting teams.

**Line format** (both checks), sorted by username, case-insensitive:
`Username[ (AI agent)][ (inactive)] - Level[ in Space A, Space B] (teams: Team 1, Team 2)`
- `(AI agent)` only in `OctoLintAdminServiceAccounts`. In
  `OctoLintAdminAgentServiceAccounts` every line is an agent, so leave it out.
- `(inactive)` in both checks, after `(AI agent)` when both apply.
- `in …` (space names, not IDs) only when the level is Space admin.

Out of scope by design: powerful permissions that don't let an account change
users, roles, teams, spaces or server settings, such as `BuiltInFeedAdminister`
in the Build server role. They aren't admin under this definition.

### OctoLintAdminServiceAccounts
CLI implementation: `security/octopus_admin_service_accounts_check.go`.
- Data: `execute GET /api/users` with `isServiceAccount=true`, `take=1000`, and
  **no** `isActive` filter, so inactive accounts are included too.
- For each service account, read its effective permissions and flag it if it has
  administrative access (definition above). Label inactive accounts "(inactive)":
  their credentials may still exist even if the account is switched off.
- Report the highest level found, the spaces for space admin, and the teams that
  grant it. Label accounts with `ServiceAccountType == "Agent"` "(AI agent)";
  they are also reported by the next check.
- Why: service accounts are used by automation, so their credentials live in
  CI systems and scripts and are more exposed than a person's. Admin rights
  there mean one leaked key compromises the whole instance or space. Give
  service accounts only the roles their job needs (e.g. Build server, Project
  deployer), scoped to the projects and environments they work on.
- Message: `The following service accounts have administrative access. Consider granting them only the roles they need:` — lines in the
  line format above, e.g.
  `DataDog - System administrator (teams: Octopus Administrators)`,
  `ShawnTestAgent (AI agent) - System administrator (teams: Octopus Administrators)`,
  `Deployer (inactive) - Space admin in Default, Help-Tickets (teams: Space Managers)`.

### OctoLintAdminAgentServiceAccounts
CLI implementation: `security/octopus_admin_service_accounts_check.go`. The
AI-agent subset of the previous check, reported on its own because an
autonomous agent with admin rights is the highest-risk case.
- Data: `execute GET /api/users` with `serviceAccountType=Agent`, `take=1000`
  (`Agent` is the AI agent value; ordinary service accounts are `Standard`).
  Reuse the previous check's results when both run.
- Flag every agent service account with administrative access, same definition
  and line format as above.
- Why: an AI agent acts on its own, from prompts and content it reads. With
  admin rights, a mistaken or manipulated action can change users, roles,
  spaces or server configuration. Agent accounts should have narrowly scoped
  roles; keep humans in the loop for anything administrative.
- OK messages:
  - no agent service accounts exist: `No AI agent service accounts found`;
  - agent accounts exist but none is admin: `N AI agent service account(s) checked, none with administrative access`.
- Message: `The following AI agent service accounts have administrative access. Restrict them to the narrowest roles they need:`

### OctoLintSharedGitUsername
`security/octopus_duplicated_git_creds_check.go`
- Data: projects (raw — `PersistenceSettings` is needed).
- For projects where `PersistenceSettings.Type == "VersionControlled"` and
  `PersistenceSettings.Credentials.Type == "UsernamePassword"` with a non-null
  `Username`, group by username. Flag usernames used by more than one project.
- Message: `The following Git usernames have been reused across the following projects:` — lines `username (Project A, Project B)`.

### OctoLintInsecureK8sTargets
`security/octopus_insecure_k8s_check.go`
- Data: machines (limit `maxInsecureK8sTargets`).
- For targets with `Endpoint.CommunicationStyle == "Kubernetes"`: flag if
  `Endpoint.SkipTlsVerification` is true or `Endpoint.ClusterUrl` starts with
  `http://`.
- Disabled targets are not skipped. Kubernetes agent targets
  (`KubernetesTentacle`) are out of scope; mention in one line that they aren't
  covered.
- Message: `The following Kubernetes targets skip TLS validation or use an insecure HTTP endpoint:`

### OctoLintInsecureFeedsTargets
`security/octopus_insecure_feeds_check.go`
- Data: feeds.
- For `FeedType` in ArtifactoryGeneric, NuGet, Maven, Helm, GitHub, Docker: flag
  if `FeedUri` starts with `http://`.
- Message: `The following feeds use an insecure HTTP endpoint:`

### OctoLintInsecureWebhookUrls
`security/octopus_insecure_subscriptions_check.go`
- Data: subscriptions.
- Flag subscriptions where `EventNotificationSubscription.WebhookURI` starts
  with `http://`. Report subscription **names only** — webhook URLs often carry
  secrets in the query string (e.g. `?code=`), so never echo them.
- Message: `The following subscriptions use an insecure HTTP webhook URL:`

### OctoLintSha1Certificates
`security/octopus_sha1_certificates_check.go`
- Server certificate: `execute GET /api/configuration/certificates/certificate-global`;
  flag `Global: <Name>` if `SignatureAlgorithm == "sha1RSA"`.
- Machines and workers (limit `maxSha1CertificatesMachines`): for endpoints with
  `CommunicationStyle` `TentaclePassive` or `TentacleActive`, flag if
  `Endpoint.CertificateSignatureAlgorithm == "sha1RSA"`.
- Sort by type then name. Message: `The following resources use a SHA1 certificate:` — lines `Target: name`, `Worker: name`, `Global: name`.

---

## Organization

### OctoLintEnvironmentCount
`organization/octopus_environment_count_check.go`
- Flag if environment count > `maxEnvironments` (default 10).
- Message: `The recommended maximum number of environments is N. You have at least M` · link https://octopus.com/docs/getting-started/best-practices/environments-and-deployment-targets-and-roles#environments

### OctoLintDefaultProjectGroupChildCount
`organization/octopus_default_project_group_count.go`
- Find the project group named `Default Project Group` (OK if missing). Count its
  projects (`execute GET /api/{sid}/projectgroups/{id}/projects`, `take=1000`).
- Flag if > 10. Message: `The default project group contains N projects. You may want to organize these projects into additional project groups.`

### OctoLintEmptyProject
`organization/octopus_empty_project_check.go`
- Data: projects, runbooks.
- Flag projects with zero runbooks (`runbook.ProjectId == project.Id`) **and**
  zero deployment process steps.
- Message: `The following projects have no runbooks and no deployment process:`

### OctoLintUnusedVariables
`organization/octopus_unused_variables_check.go`
- Per project (limit `maxUnusedVariablesProjects`):
  - Variables: `execute GET /api/{sid}/variables/{project.VariableSetId}` (project
    variables only — not library sets). For version-controlled projects use
    `get_variables` with `gitRef` = default branch.
  - Steps: the deployment process; for **non**-version-controlled projects also
    every runbook's process (`execute GET /api/{sid}/runbookProcesses/{runbook.RunbookProcessId}`,
    or all at once with `runbookProcesses?take=1000`).
  - Sensitive action properties come back as objects, not strings; skip them
    in the text search.
  - Label likely false positives in the report: projects whose steps pull
    templates from Git or charts (Kustomize, Helm, raw YAML from repo), where
    substitution happens inside files the check can't see; `Octopus.*` /
    `OctopusBypassDeploymentMutex` style system variables that Octopus reads
    itself; and runbook-only variables in version-controlled projects (their
    runbooks are not scanned).
  - For each variable not ignored: it is *used* if its name appears as a
    substring in any action property value, any package `FeedId` or `PackageId`,
    equals an action's `WorkerPoolVariable`, or appears in the value of any
    variable in the same set. Otherwise flag `Project: VariableName`.
- Message: `The following variables may be unused (note there are edge cases that may use these variables that can't be detected, so double check these before deleting them):`

### OctoLintDuplicatedVariables
`organization/octopus_duplicated_variables_check.go`
- Per project (limit `maxDuplicateVariableProjects`): project variable set.
- Bulk: `execute GET /api/{sid}/variables/all` with `ids=<VariableSetIds>`.
- Side finding: a matched variable whose name looks like a secret (password,
  secret, token, key, apikey) is a `String`, not Sensitive. It only holds a
  plain-text secret if its value is a **literal**. Classify each one in code,
  without printing values:
  - **Reference only**: the trimmed value is made up entirely of `#{...}`
    expressions (e.g. `#{Project.Db.Password}`). No secret is stored here; the
    referenced variable is where the secret lives. Mention the count as a
    low-severity note, not under **Fix first**.
  - **Literal**: anything else, including a mix of text and `#{...}`. This is
    a plain-text secret: report the variable name and project (never the
    value) under **Fix first**.
  If a scan can't tell (value not fetched), say "unverified", not "plain text".
- Skip variables whose value is empty, whose `Type != "String"`, whose name is a
  special variable, whose value is `true/false/yes/no` (case-insensitive) or an
  integer.
- For each pair of different projects, flag variables with **equal values**
  (names may differ). Stop at `maxDuplicateVariables` (default 100; 0 = all).
- Message: `The following variables are duplicated between projects. Consider moving these into library variable sets:` — lines `ProjA/Var1 == ProjB/Var2`.

### OctoLintTooManySteps
`organization/octopus_project_too_many_steps_check.go`
- Flag projects whose deployment process has ≥ 20 steps. Like the binary,
  count every top-level step, disabled ones included, and include disabled
  projects. Tag a disabled project `(project disabled)`, and add
  `(N disabled)` when some of its steps are disabled (see "Disabled step" in
  the shared helpers).
- Data: see "Where processes come from" in the shared helpers. Scan limit:
  `maxProjectStepsProjects` (default 100).
- Message: `The following projects have 20 or more steps:` — lines
  `Project (N steps)`.

### OctoLintProcessTemplateCandidates
`organization/octopus_process_template_candidates.go`. Finds projects whose
deployment processes run the same steps in roughly the same order, so the
shared steps could become one Platform Hub process template (step type
`Octopus.ProcessTemplate`). The CLI check is opt-in: select it with
`-onlyTests=OctoLintProcessTemplateCandidates`.
- **Opt-in:** run it only when the user asks for it or says yes to the
  question in SKILL.md Step 1. Otherwise report it as
  `Skipped — not requested`.
- Data: deployment processes of the projects (bulk
  `deploymentprocesses?ids=...`; version-controlled projects one by one at the
  default branch). Skip disabled projects. Deployment processes only, not
  runbooks.
- Scope: process templates can be shared across spaces, so when the audit covers
  several spaces, compare **all spaces in one run** (one signature file with a
  `space` field per project).
- Build a **signature file** in the scratchpad holding only step kinds, never
  property values: per project, its enabled actions (skip `IsDisabled`
  actions; a disabled step is then skipped too, since all its actions are) in
  process order, each as
  `{"type": ActionType}`, plus `"template": Properties["Octopus.Action.Template.Id"]`
  and `"templateName"` (the step template's name, from
  `execute GET /api/{sid}/actiontemplates/all`) when the action uses a step
  template, or `"processTemplate": Properties["Octopus.Action.ProcessTemplate.Reference.Slug"]`
  for `Octopus.ProcessTemplate` actions. The exact format is in the script's
  docstring.
- The CLI options are `-processSimilarityThreshold` (default 0.8) and
  `-minTemplateSteps` (default 3).
- The skill runs `py scripts/process_similarity.py <file>`, passing the options
  `processSimilarityThreshold` as `--threshold` (default 0.8) and
  `minTemplateSteps` as `--min-steps` (default 3). Then delete the signature
  file.
- Logic (in the script):
  - Similarity = 2 × LCS ÷ (steps A + steps B), where LCS is the longest common
    subsequence of step kinds. This tolerates an extra or missing step.
  - Projects with fewer than `--min-steps` steps are ignored.
  - Groups use complete linkage: every pair in a group must reach the threshold.
  - A group is reported only if the steps all members share number at least
    `--min-steps` and include at least two different kinds.
- Message: `The following projects run the same steps in roughly the same order. Consider moving the shared steps into a process template:`
  — lines `Project A, Project B (N projects, 5-6 steps, 86%-100% similar; shared: Deploy a Package > Run a Script > ...)`.
- Caveats to report:
  - It compares step kinds, not their settings. Two "Run a Script" steps match
    even when the scripts differ, so check the shared steps before templating.
  - Clones of one demo or service (for example a set of microservices) are the
    usual hits and the best candidates.
  - Projects that already call the same process template match on that step,
    which is expected.

### Platform Hub data (shared by the five checks below)
Platform Hub is instance-wide, not per space: fetch its data once per audit,
whatever the number of spaces, and report findings for the instance. Its
policies and process templates live in a Git repository, so the collection
endpoints take a Git ref.
- Git ref: `execute GET /api/platformhub/versioncontrol` and use its
  `DefaultBranch` (for example `main`) as `{gitRef}`. If Platform Hub has no
  version control configured, or the call fails, report all five checks as
  Error with the reason.
- Policies: `execute GET /api/platformhub/{gitRef}/policies` with
  `take` = `"1000"`. The response is `Policies[]` with `TotalItemsCount`;
  each policy has `Name` and `Slug`. Page with `skip` while fewer than
  `TotalItemsCount` have been read.
- Policy versions, per policy:
  `execute GET /api/platformhub/policies/{slug}/versions/v2` with `take` =
  `"1000"`. It is paged (30 per page by default) but has no `Links`: read
  `TotalResults` and, while fewer items than that have been read, repeat with
  `skip` = the number read so far, or the active version can be missed. Each
  item has `Version` and `IsActive`, plus the full Rego, so the response can
  be large: extract `Version` and `IsActive` only. An empty list means the
  policy has never been published.
- Process templates: `execute GET /api/platformhub/{gitRef}/processtemplates`
  with `take` = `"1000"`. The response is `ProcessTemplates[]` with
  `TotalResults`; each template has `Name` and `Slug`. Page with `skip` the same
  way.
- Process-template versions, per template:
  `execute GET /api/platformhub/processtemplates/{slug}/versions`, with
  `take` = `"1"` when only the latest version is needed. Each item has
  `Version`, `PublishedDate` and `IsPreRelease`, newest first. An empty list
  means the template has never been published. Add `versionMask` (for example
  `"2.X"`) to get only the versions a project's pinned mask matches: with
  `take` = `"1"` that resolves the mask in one call.
  - Size: each version holds the template's full steps, so even one version
    can be over 100 KB (16 versions of one template came to 1.7 MB). Never
    fetch all versions. Expect the client to save the response to a file:
    extract `Version` and `IsPreRelease` with a script, then delete the file.
  - Paging: the response is a bare array with no total or page links. To
    "read further", repeat the call with the same `take` = `"1"` (and
    `versionMask`, if any) and `skip` = `"1"`, `"2"`, ... The list has ended
    when the array comes back empty.
- Process-template sharing, per template:
  `execute GET /api/platformhub/processtemplates/{slug}/share` returns
  `SharedToAllSpaces` and `IndividuallySharedSpaceIds`: the spaces where
  projects can use the template.
- These responses are large (policy Rego, template steps). Extract only names,
  slugs, versions and flags, and delete any file the client saved an oversized
  response to.
- Response shapes are in `grep_llms_txt` (for example
  `pattern: "^\\*\\*(CompliancePolicy|ProcessTemplate)"`); there is no other
  contract tool.

### OctoLintPlatformHubPolicyCount
`platformhub/policies.go`. Checks that the instance uses Platform Hub policies.
- Data: the policy collection (see Platform Hub data above).
- Flag if fewer than 2 policies are defined. Count every policy in the
  collection, published or not: whether they are in force is
  `OctoLintPlatformHubPoliciesEnabled`'s job, which reports unpublished and
  inactive policies.
- Message: `The instance has fewer than 2 Platform Hub policies defined (found N):`

### OctoLintPlatformHubPoliciesEnabled
`platformhub/policies.go`. Checks that every defined Platform Hub policy is
active.
- Data: the policy collection and each policy's versions. The policy resource
  itself has no enabled field: a policy is active when one of its published
  versions has `IsActive: true`.
- Report each policy with no active version. Say which case it is: never
  published (no versions), or published but every version inactive.
- If the versions call fails for a policy, report it as Error for that policy;
  don't treat it as active.
- Message: `The following Platform Hub policies are not active:`
  — lines `Name (never published)` or `Name (no active version; latest 1.2.0)`.

### OctoLintPlatformHubProcessTemplateCount
`platformhub/templates.go`. Checks that at least one Platform Hub process
template is defined.
- Data: the process-template collection (see Platform Hub data above).
- Flag if the collection is empty.
- Message: `No Platform Hub process templates are defined.`

### OctoLintPlatformHubProcessTemplatesPublished
`platformhub/templates.go`. Checks that defined Platform Hub process templates
are published.
- Data: the process-template collection and each template's latest version
  (`take` = `"1"`).
- Report each template with no versions (never published). Also report a
  template whose latest version is a pre-release (`IsPreRelease: true`) as
  `pre-release only` if no earlier version is a full release; check that by
  reading further versions only for those templates.
- If the versions call fails for a template, report it as Error for that
  template; don't treat it as published.
- Message: `The following Platform Hub process templates are not published:`

### OctoLintPlatformHubProcessTemplatesUsed
`platformhub/templates_used.go`. Checks that published Platform Hub process
templates are referenced by deployment processes and that pinned versions are
not missing or behind the latest release.
- Scope: a template can only be used in the spaces it is shared to (its share
  configuration). A published template shared to no space is unused without
  any process data: report it as `not shared to any space`. For the rest, scan
  every audited space it is shared to (all audited spaces when
  `SharedToAllSpaces`). If it is shared to a space the audit doesn't cover,
  say its findings apply only within the audited spaces.
- Data: the process-template references in the deployment processes of the
  projects in those spaces, that is
  `Properties["Octopus.Action.ProcessTemplate.Reference.Slug"]` on each
  enabled `Octopus.ProcessTemplate` action. Get them one of two ways:
  - **If `OctoLintProcessTemplateCandidates` ran in this audit**, reuse its
    data: the deployment processes it fetched. Its signature file holds the
    slugs but not the version masks, so read the masks from the processes.
    Don't fetch the processes again.
  - **Otherwise** (the user declined it, skipped it, or picked checks without
    it), build the data here. For each space in scope, list the projects and
    skip disabled ones. Reuse any deployment processes other checks already
    fetched (for example `OctoLintTooManySteps` or
    `OctoLintProjectDefaultStepNames`), then fetch the rest in bulk with
    `execute GET /api/{sid}/deploymentprocesses` with `take` = `"1000"` and
    `ids=<comma-separated DeploymentProcessIds>`. Fetch version-controlled
    projects one by one with `get_deployment_process` at their default branch,
    as the shared helper at the top of this file says. Keep only the slugs and
    version masks (`Octopus.Action.ProcessTemplate.Reference.VersionMask`),
    never step property values. A bulk response is large (75 processes came to
    4.4 MB), so the client may save it to a file: extract the slugs, then
    delete the file. This does not run `OctoLintProcessTemplateCandidates`:
    still report that check as `Skipped — not requested`.
  - When the checks are split across subagents, run this check in the same
    subagent that holds the deployment processes.
- Coverage: a project filter (`excludeProjects*`) or scan limit can leave
  projects out. If it does, mark the scope as incomplete and name what was
  left out (for example "scanned 100 of 312 projects"). Don't report a template
  as unused based on a partial scan.
- Match each reference slug against the template's `Slug`. Templates that are
  not published are reported by `OctoLintPlatformHubProcessTemplatesPublished`,
  not here.
- Report each published template with no matching reference. If process data
  is incomplete, report the check as Error or mark the affected scope as
  incomplete; do not claim those templates are unused.
- Message: `The following published Platform Hub process templates are not used by any deployment process:`
  — one line per template, naming the spaces it is shared to (names from the
  space list, which needs no extra calls):
  - `slug (not shared to any space)`
  - `slug (shared to Default, Help-Tickets; no references)`
  - `slug (shared to all spaces; no references)` when `SharedToAllSpaces`
  - `slug (shared to Default, Team-B [not audited]; no references in audited spaces)`
    when it is shared to a space the audit doesn't cover. An ID with no
    matching space name (deleted or not visible) is shown as the ID.
- Pinned versions: consumers of one template can pin different versions, so
  also check each version mask in use. Don't fetch every version of a template
  (each one holds its full steps); resolve each distinct mask per template
  once:
  - Latest release: the template's newest version that is not a pre-release.
    Use the `take` = `"1"` result from
    `OctoLintPlatformHubProcessTemplatesPublished`; if that one is a
    pre-release, read further (see Paging above) until a full release turns
    up.
  - Each mask: `execute GET /api/platformhub/processtemplates/{slug}/versions`
    with `versionMask` = the mask and `take` = `"1"`. If the result is a
    pre-release, read further for that mask the same way.
  - Report a project when its mask matches no version (`no published version
    matches`), matches only pre-releases (`pre-release only`), or resolves to a
    version older than the latest release (`behind latest`). A floating mask
    such as `1.X` is behind only when a newer major version exists; an exact
    pin such as `2.0.1` is behind as soon as anything newer is released.
  - Don't count these projects as unused references: the template is still
    used.
- Second message, for the pinned-version findings:
  `The following projects pin a Platform Hub process template version that is missing or behind the latest release:`
  — lines `Project (slug, mask 1.X → 1.0.10, latest 2.0.4: behind latest)`.

### OctoRecLifecycleRetention
`organization/octopus_lifecycle_retention_policy_check.go`
- Data: lifecycles. Flag a lifecycle if `ReleaseRetentionPolicy.ShouldKeepForever`
  or `TentacleRetentionPolicy.ShouldKeepForever` is true, on the lifecycle or on
  any phase (null phase policies = inherit, not flagged).
- Caveat to report: on newer servers a policy with `Strategy: "Default"` inherits
  the space default, so `ShouldKeepForever` there may not reflect the effective
  policy. Mark such hits "(inherits space default — verify)".
- Message: `The following lifecycles have retention policies that keep releases or files forever:`

### OctoLintUnusedTargets
`organization/octopus_unused_targets_check.go`
- Per target (limit `maxUnusedTargets`): `execute GET /api/{sid}/machines/{id}/tasks`
  with `type=Deployment`. Flag if no task has `CompletedTime` within 30 days.
  Tasks come back newest first, so `take=1` is enough. Disabled targets are not
  skipped; label them "(disabled)", and label targets with no deployment tasks
  at all "(never deployed)".
- Message: `The following targets have not performed a deployment in 30 days:`

### OctoLintProjectSpecificEnvs
`organization/octopus_project_specific_environment_check.go`
- Data: projects, lifecycles, environments, channels.
- For each project collect environment IDs from its lifecycle's phases
  (`AutomaticDeploymentTargets` + `OptionalDeploymentTargets`; a lifecycle with
  no phases means **all** environments) plus the lifecycles of its channels.
- Count distinct projects per environment; flag environments used by exactly one
  project. Message: `The following environments are used by a single project:` — lines `EnvName (Project)`.

### OctoLintDirectTenantReferences
`organization/octopus_tenants_instead_of_tags_check.go`
- Data: tenants, accounts, certificates, machines (limits
  `maxTenantTagsTenants`, `maxTenantTagsTargets`).
- For each account/certificate/target with
  `TenantedDeploymentParticipation == "TenantedOrUntenanted"` and more than one
  `TenantIds`: sort the IDs into a key. Flag keys that occur more than once.
- Message: `The following groups of tenants have been directly referenced more than once, and may be better grouped as tenant tags:` — lines `TenantA, TenantB (Account - X, Target - Y)`.

### OctoLintProjectGroupsWithExclusiveEnvironments
`organization/octopus_project_group_with_exclusive_environments.go`
- For each project group with 2+ projects: build each project's sorted
  environment list from its default lifecycle's phases. If, for some project,
  none of its environments appear in any later project's list, flag the group.
- Message: `The following project groups contain projects with mutually exclusive environments in their default lifecycle:`

### OctoLintUnhealthyTargets
`organization/octopus_unhealthy_target_count.go`
- For targets with `HealthStatus == "Unhealthy"` (limit `maxUnhealthyTargets`):
  `find_events` with `regarding: [machineId]`, `eventCategories: ["MachineHealthy"]`,
  `from` = now − 30 days. Flag if none.
- Message: `The following targets have not been healthy in the last 30 days:`

### OctoLintUnavailableTargets
`organization/octopus_unavailable_resources.go`.
Unlike `OctoLintUnhealthyTargets`, which covers `Unhealthy` targets where
Octopus reached the machine but its health check failed, this check covers
`Unavailable` deployment targets where Octopus couldn't contact the machine at
all (Tentacle stopped, machine off or gone, network problem).
- Scope: enabled targets with `HealthStatus == "Unavailable"`, up to the scan
  limit `maxUnavailableTargets` (default 100; CLI flag `-maxUnavailableTargets`).
  Out of scope:
  - `Unknown`: a target that is disabled or has never been health-checked
    reports `Unknown`, not `Unavailable`. Disabled targets are covered by
    `OctoLintUnusedTargets`.
  - `Unhealthy`: covered by `OctoLintUnhealthyTargets`.
- Logic: for each target, `find_events` with `regarding: [machineId]`,
  `eventCategories: ["MachineHealthy"]`, `from` = now − 30 days. Flag it if
  there are none.
- What the event means: `MachineHealthy` is a *transition* event ("X became
  healthy"), written when a machine recovers, not on every successful health
  check. A machine that stays healthy can have none for months. So the check
  flags "unavailable now and has not recovered in 30 days". A target that
  goes down and recovers repeatedly passes even if it was down most of the
  month: when the count of `MachineHealthy` events is high (5 or more in the
  window), mention it as a side note (`flapping: N recoveries`), not a
  finding. This only covers targets that are unavailable when the check runs;
  a target that flapped but is healthy now is out of scope and gets no
  mention.
- Message: `The following targets are unavailable and have not recovered in the last 30 days:`

### OctoLintUnavailableWorkers
`organization/octopus_unavailable_resources.go`.
The same check as `OctoLintUnavailableTargets`, for workers. An unreachable
worker is easy to miss because the pool keeps running on its other workers, but
it can stall steps that land on it.
- Scope: enabled workers with `HealthStatus == "Unavailable"`, up to the scan
  limit `maxUnavailableWorkers` (default 100; CLI flag
  `-maxUnavailableWorkers`). `Unknown` (disabled or never checked) is out of
  scope, as for targets. Map each worker's `WorkerPoolIds` to pool names from
  the worker pool list.
- Logic: the same `find_events` query and the same transition-event meaning
  as `OctoLintUnavailableTargets`, with the worker's ID as `regarding`.
  Workers do record `MachineHealthy` events (message "Worker X became
  healthy", related to the worker and its pool).
- Safeguard: run it only when at least one unavailable worker has no event
  (with no unavailable workers, or all of them recovered, there is nothing to
  confirm). Before flagging, confirm that worker health events are recorded
  at all: one `find_events` call in the space of a worker you are about to
  flag, with `eventCategories: ["MachineHealthy"]`, no `from` and a small
  `take` (20; events are large, 100 came to 75 KB), and check that at least
  one returned event relates to a `Workers-` ID. If none does, page further
  before concluding there are none. Don't spot-check a healthy
  worker inside the 30-day window: a worker that stayed healthy has no
  recovery event to find. If no worker event exists at all, report the check
  as Error ("worker health events not found") instead of flagging every
  unavailable worker.
- Message: `The following workers are unavailable and have not recovered in the last 30 days:`
  — lines `Name (pool: Pool name)`. Add `(last worker in pool)` when no other
  worker in that pool is usable. A usable worker is enabled with
  `HealthStatus` `Healthy` or `HasWarnings`; `Unhealthy`, `Unavailable` and
  `Unknown` workers are not usable.

### OctoLintUnusedProjects
`organization/octopus_unused_projects_check.go`
- Per non-disabled project (limit `maxUnusedProjects`): `execute GET /api/tasks`
  with `project=<id>`, `spaces=<sid>`, `take=100`. Flag if no task has
  `StartTime` within `maxDaysSinceLastTask` days.
- Bulk alternative: page `execute GET /api/tasks` with `spaces=<sid>`,
  `take=1000` until `QueueTime` is older than the window, then group by
  `ProjectId`. Tasks carry no `TenantId` field, so this doesn't work for
  UnusedTenants.
- Message: `The following projects have not had any tasks in N days:`

### OctoLintUnusedTenants
`organization/octopus_unused_tenants_check.go`
- Same as above per non-disabled tenant, with `tenant=<id>` (limit
  `maxUnusedTenants`); add `fromStartDate` = the window start so each call
  returns only recent tasks, and use `take` = `"1"`: the tenant is used when
  `TotalResults` > 0, so the task bodies aren't needed. There is no bulk alternative: tasks have no
  `TenantId` field to group by.
- Message: `The following tenants have not had any tasks in N days:`

---

## Performance

### OctoLintDeploymentQueuedTime
`performance/octopus_deployment_queued_time_check.go`
- `find_events` with `eventCategories: ["DeploymentQueued","DeploymentStarted"]`,
  `take: maxDeploymentTasks` (default 100), `excludeDifference: true`.
- Match queued/started events by the `Deployments-*` ID in `RelatedDocumentIds`.
  Queue time = started − queued, or now − queued if not started. Collect those > 1
  minute.
- **Warning only if 10 or more**; otherwise OK (still list them).
- Label deployments with no `DeploymentStarted` event "(never started — likely
  blocked by a policy, precondition or approval, not queue pressure)". Octolint
  counts them as now − queued, which overstates queue time.
- Project and release IDs can be read from the event's `RelatedDocumentIds`
  instead of fetching each deployment.
- Message: `Found N deployments that were queued for longer than 1 minutes. Consider increasing the task cap or adding a HA node to reduce task queue times:` — lines `<server>/app#/{sid}/projects/{projectId}/deployments/releases/{releaseId}/deployments/{deploymentId} (<queued at> <minutes>m)` (deployment via `execute GET /api/{sid}/deployments/{id}`).

---

## Naming (each skipped when its regex option is empty)

### OctoLintProjectContainerImageName — `containerImageRegex`
Per project: every action with a non-empty `Container.Image` that doesn't match →
`Project/Action: image`. Message: `The following project actions do not match the regex R:`

### OctoLintInvalidVariableNames — `variableNameRegex`
Per project: project variables (not ignored) whose names don't match →
`Project: Var`. Message: `The following variables do not match the regex R:`
(Octolint runs this one even with an empty regex, which matches everything —
treat empty as skip.)

### OctoLintInvalidTargetNames — `targetNameRegex`
Targets whose names don't match. Message: `The following target names do not match the regex R:`

### OctoLintInvalidTargetRoles — `targetRoleRegex`
Per target, roles that don't match → `Target - role1,role2`.
Message: `The following target roles do not match the regex R:`

### OctoLintProjectReleaseTemplate — `projectReleaseTemplateRegex`
Projects whose `VersioningStrategy.Template` doesn't match → `Project - template`.
Message: `The following project release templates do not match the regex R:`

### OctoLintProjectWorkerPool — `projectStepWorkerPoolRegex`
Per action, skipping actions with a `WorkerPoolVariable`: if `WorkerPoolId` is
empty and the space's single default pool (`IsDefault`) doesn't match →
`Project/Action: Pool (default)`; otherwise resolve the pool name and flag if it
doesn't match. Message: `The following project actions use worker pools that do not match the regex R:`

### OctoLintInvalidLifecycleNames — `lifecycleNameRegex`
Lifecycles whose names don't match. Message: `The following lifecycle names do not match the regex R:`

### OctoLintProjectDefaultStepNames — no regex, always runs
Per project: actions whose `Name` is in the default step names list →
`Project/Action`. Like the binary, include disabled projects, steps and
actions, but tag them with one tag, the widest that applies:
`(project disabled)` if the project is disabled, else `(step disabled)` if
the whole step is disabled (see "Disabled step" in the shared helpers), else
`(action disabled)`. Data: see "Where processes come from" in the shared
helpers. Scan limit: `maxDefaultStepNameProjects` (default 100). Message: `The following project actions use the default step names:`
