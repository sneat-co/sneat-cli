# sneat-cli

Text-based User Interface for [Sneat.app](https://sneat.app)

## Install

No Go installation is needed.

### Ask an AI agent

Send this prompt to your agent:

```text
Install and set up the Sneat.app CLI on this machine.

Follow the official instructions:
https://sneat.app/en/agent-instructions/install/
```

### Homebrew (macOS)

```shell
brew install --cask sneat-co/tap/sneat
```

### Direct install (macOS or Linux)

```shell
(p=$(mktemp) && trap 'rm -f "$p"' EXIT && curl -fsSL https://sneat.ai/install/get-cli -o "$p" && sh "$p")
```

### Direct install (Windows PowerShell, amd64)

```powershell
$p=Join-Path $env:TEMP ("sneat-"+[guid]::NewGuid()+".ps1"); try { irm https://sneat.ai/install/get-cli.ps1 -OutFile $p -EA Stop; & $p } finally { Remove-Item $p -EA SilentlyContinue }
```

The direct installers select the current operating system and architecture,
download the latest official GitHub release, and verify its SHA-256 checksum
before replacing `sneat`. See all options at [sneat.app/en/install/](https://sneat.app/en/install/).

## Commands

Human-facing commands (`auth`, `space`/`spaces`, `contact`/`contacts`, `chat`, `ui`, `convo`) work
against Firestore directly or the sneat-go API and print a table by default (`--format json|yaml|csv`
to switch). The Action Protocol family below is agent-facing: every command prints JSON by default,
talks to `api.sneat.cloud/v0/sneatai/*` (see
[sneat-ai-backend](https://github.com/sneat-co/sneat-ai-backend)), and holds a pending action as a
local draft file (`<UserConfigDir>/sneat/actions/<actionID>.json`) unless `--server` is given.

| Command | Flags | Does |
|---|---|---|
| `sneat action new` | `--json`, `--utterance`, `--language`, `--space`, `--server` | Start an action from a semantic candidate; validates it (client-held) or creates it on the server (`--server`) |
| `sneat action add <id>` | `--json`, `--utterance`, `--language` | Apply a semantic patch — merged locally and re-validated for a client-held draft, sent to `action_patch` for a server-held one |
| `sneat action show <id>` | — | Print the local draft, or fetch a server-held action |
| `sneat action validate <id>` | — | Re-run validation without changing the semantic candidate |
| `sneat action commit <id>` | — | Commit the action; exits 2 with `{"error": "..."}` on stdout when the server refuses because validation still needs input |
| `sneat action cancel <id>` | — | Cancel the action (deletes the local draft, or calls `action_cancel`) |
| `sneat action list` | — | List local action drafts (client-held and server-held index entries) |
| `sneat action schema` | `--offline` | Print the Action Protocol's machine-readable semantic schema (fetched by default, or compiled-in with `--offline`) |
| `sneat context` | `--space` | Print a Space snapshot (contacts, lists, happenings, now/today) for an agent to read before acting |
| `sneat query` | `--json`, `--space` | Ask what to buy/schedule for contacts before a horizon |

## Connect an AI assistant

`sneat mcp` lets an assistant on your computer, such as Claude Desktop or Claude Code, use your Spaces
over the [Model Context Protocol](https://modelcontextprotocol.io).

You can ask it to add ingredients to a list, tell you what is on this week, put an appointment in the
calendar, say when the car insurance ends, or check whether a Space is saved to a private GitHub
repository. It can read lists, events, assets and GitHub saving status, add to them, mark list
items as done and change the details of an asset. It has no tool to connect or stop GitHub saving,
cancel, delete, transfer or invite.

```shell
sneat auth login   # sign in, if you have not yet
sneat mcp on       # turn the connection on, and show what to paste into your assistant
sneat mcp status   # show the sign-in, whether the connection is on, and how often it was used
sneat mcp off      # refuse every call from now on
```

The connection is off until you turn it on. Turning it on or off also works for an assistant that is
running. The assistant starts `sneat mcp serve --stdio` itself. The running connection stays bound
to the first signed-in account it uses. After switching accounts, restart the assistant's local
Sneat connection before using the new account.

**What is sent where**

- Your assistant calls this program on your computer. The program calls `api.sneat.cloud` with your
  sign-in. It never gives your sign-in to the assistant.
- Everything that a tool returns goes to the assistant, and so to the company that provides it. That
  includes the names of items, events and assets, and the notes of an asset that it opens.
- What the assistant adds is visible to the other members of the Space.
- Other members write some of the text that the assistant reads. The program marks it as data, but an
  assistant can still be misled by it. Look at what it wants to change before you allow it.

**If there is no answer**, the program repeats a change for up to 45 seconds. Then it tells the assistant
that the result is unknown, and that it may make the same call again. For 10 minutes the same call carries
the same ID, so that Sneat recognises a change that it has already made and does not make it twice. The
program remembers this in memory only, so it is forgotten when the assistant restarts the program.

If the assistant stops waiting before it gets any answer, the change may have been made. It is told to look
at the list, the calendar or the asset first, and to repeat the call only if the change is not there.

**What is counted.** A file on your computer, `mcp-usage.json`, counts for each day and each tool how many
calls succeeded and how many failed, by the kind of failure. It has no names, titles, IDs or other text.
It is never sent anywhere. `sneat mcp status` shows where it is.

<!-- dev-approach:v1 -->
## Our approach to development

We build with our own tooling:

- **[SpecsCore](https://specscore.org)** — specify requirements as `SpecsCore.md` artifacts
- **[SpecStudio](https://specscore.studio)** — author & manage specs across their lifecycle
- **[inGitDB](https://ingitdb.com)** — store structured data in Git where applicable
- **[DALgo](https://dalgo.io)** — data access layer for Go
- **[cover100.dev](https://cover100.dev)** — drive toward 100% test coverage
- **[DataTug](https://datatug.io)** — query & explore data
<!-- /dev-approach -->

## Pull request reviews

[GitHub Copilot review](https://github.com/sneat-co/sneat-cli/rules/28545456)
is configured for eligible ready pull requests targeting the default branch.
The repository rule requests another review after new pushes and does not
request reviews while a pull request is a draft. Execution depends on Copilot
access and available AI credits or organization funding.

Review Copilot's feedback alongside the required CI results before landing.
Existing approval requirements still apply. Open and land pull requests through
[Workbench (WB)](https://github.com/sneat-dev/wb), the platform’s CLI for managed
worktrees, checks and pull request delivery.
