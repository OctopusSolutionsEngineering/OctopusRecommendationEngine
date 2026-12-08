# Octolint skill: quickstart

The Octolint skill lets an AI assistant audit your Octopus Deploy space for configuration problems, security risks and best-practice gaps. It runs the same checks as the [Octolint CLI](../../../README.md), plus a few extra security and organization checks, through the [Octopus MCP server](https://octopus.com/docs/octopus-ai/mcp).

The skill is **read-only**. It never changes anything in Octopus, and it doesn't print secret values.

## Before you start

You need:

- An Octopus Deploy instance reachable over HTTPS.
- An AI assistant that supports skills and MCP servers, such as Claude (desktop app or Claude Code) or GitHub Copilot in VS Code.

> [!NOTE]
> The skill works best on recent versions of Octopus. On older versions, some features it relies on may not exist or may behave differently, such as Remote MCP, read-only API keys and AI service accounts. Some checks may then report errors or unexpected results. The local MCP server may also support fewer features than the remote one.

## Step 1: Create an API key

> [!TIP]
> Have an Octopus administrator do this setup and run the audit. An administrator can give the service account view access to everything, and can run the optional API key checks. With less access, the audit still runs but skips what it can't see.

Create an AI service account in Octopus and give it a **Read-only** API key. To audit everything, the account needs view access to the spaces you want to audit, plus `UserView` and `TeamView` for the user and team security checks. If the account can't see something, the skill skips it and says so.

Read-only API keys are available from Octopus 2026.3. On earlier versions, use a standard API key, and give the service account only view permissions. A key can never do more than its account can.

See [Service accounts](https://octopus.com/docs/security/users-and-teams/service-accounts) and [Create an API key](https://octopus.com/docs/api/authentication/create-an-api-key) for more information.

## Step 2: Connect the Octopus MCP server

Connect your assistant to the Octopus MCP server with the key from step 1. There are two options:

- **Remote MCP server** (recommended, Octopus 2026.3 and later): your Octopus instance hosts it, so there's nothing to install.
- **Local MCP server** (earlier versions): runs on your own machine and needs Node.js.

See [Octopus MCP](https://octopus.com/docs/octopus-ai/mcp) for setup steps for each assistant.

## Step 3: Install the skill

Download `octolint_claude_skill.zip` from the [latest release](https://github.com/OctopusSolutionsEngineering/OctopusRecommendationEngine/releases/latest). The zip holds one `octolint` folder with everything the skill needs.

Then install it for your assistant:

| Assistant | How to install |
|---|---|
| Claude desktop app (including Cowork) | Go to **Customize ➜ Skills ➜ Upload** and choose the zip. |
| Claude Code | Unzip it into `~/.claude/skills/`. See [Claude Code skills](https://code.claude.com/docs/en/skills). |
| GitHub Copilot in VS Code | Unzip it into `~/.copilot/skills/`. See [Agent skills in VS Code](https://code.visualstudio.com/docs/agent-customization/agent-skills). |

Alternatively, you can clone this repository and use the [`.claude/skills/octolint`](.) folder. Copy the folder into the same location as above. For the Claude desktop app, zip the folder first.

```bash
git clone https://github.com/OctopusSolutionsEngineering/OctopusRecommendationEngine.git
```

## Step 4: Run the audit

Start a new chat and type:

```
/octolint audit my Octopus Deploy space for configuration problems and security risks
```

The assistant asks which space to audit, and whether to also look for process template candidates: projects whose deployment processes run the same steps in roughly the same order. That comparison is optional because it adds time on large instances. The assistant also asks you to approve its calls to Octopus. On a small to medium instance, the audit takes about 10–15 minutes. You get the most serious findings first, the details for each check, and a summary table of every check.

You can narrow the audit in plain language, for example `/octolint run only the security checks on the Production space`. To include the process template comparison without being asked, say so, for example `/octolint audit the Default space, including process template candidates`.

## Optional: run the API key and failed login checks

The Octopus MCP server can't read API keys, so three checks show as **Not run** in the report: the two API key checks, and the failed login check, which names the owner of any API key used in a failed login. To run them, set a key in your own terminal (never in the chat) and run the bundled script from the `octolint` folder. The key's account must be able to view all users and the audit log, such as an Octopus administrator.

```bash
export OCTOPUS_API_KEY="API-XXXXXXXX"
python3 scripts/api_key_checks.py --url https://your-octopus-instance.com
```

On Windows, use `$env:OCTOPUS_API_KEY = "API-XXXXXXXX"` and `py` instead of `python3`.

The failed login check scans the last 30 days of the audit log. To change that, add `--days`, for example `--days 90`, or ask the assistant for a different number of days.
