# openrouting

`openroute` hands a task to the agent CLIs you already pay for — Claude Code
(Claude subscription) and Codex (ChatGPT subscription), or opencode — chosen by
the **kind** of task, with a fallback list for when one is missing or out of
quota. Every run gets the same guard rails: a size-limited brief, a TTL, a
required `STATUS:` report, a run ledger, optional graphify code-graph context,
and **per-project knowledge** so notes about one repo never leak into another.

openroute is a single Go binary for Windows, macOS and Linux. A Python 3.10+
version also exists; it is frozen at 0.3.x and gets no new features, but it
reads and writes the same config, knowledge and run-log files.

## Install

You also need at least one agent CLI on your PATH and signed in:
[Claude Code](https://docs.anthropic.com/en/docs/claude-code),
[Codex](https://github.com/openai/codex) or [opencode](https://opencode.ai).

### Prebuilt binary (recommended)

Download from the [latest release](https://github.com/Curmens/openrouting/releases/latest).
Builds exist for Windows, Linux and macOS on x64 and ARM64; `SHA256SUMS.txt`
lists the checksums.

**Windows** (PowerShell; installs for your user, no admin needed):

```powershell
$dir = "$env:LOCALAPPDATA\Programs\openroute"
New-Item -ItemType Directory -Force $dir | Out-Null
Invoke-WebRequest https://github.com/Curmens/openrouting/releases/latest/download/openroute-windows-amd64.exe -OutFile "$dir\openroute.exe"
[Environment]::SetEnvironmentVariable("Path", [Environment]::GetEnvironmentVariable("Path", "User") + ";$dir", "User")
```

Open a new terminal so the PATH change takes effect. On an ARM PC use
`openroute-windows-arm64.exe`.

**macOS and Linux:**

```sh
os=$(uname -s | tr '[:upper:]' '[:lower:]')
arch=$(uname -m); case "$arch" in x86_64) arch=amd64 ;; aarch64|arm64) arch=arm64 ;; esac
curl -fsSL -o openroute "https://github.com/Curmens/openrouting/releases/latest/download/openroute-$os-$arch"
chmod +x openroute
sudo mv openroute /usr/local/bin/
```

### From source with Go

Go 1.27 or later:

```sh
git clone https://github.com/Curmens/openrouting.git
cd openrouting
go build -o openroute ./cmd/openroute    # openroute.exe on Windows
```

Then move the binary onto your PATH. (`go install github.com/...` does not work
yet, because the module is named `openrouting` rather than by its GitHub path.)

### With pip (frozen at 0.3.x)

The Python version has the features of 0.3.0 and no later ones. Python 3.10 or later:

```sh
pip install git+https://github.com/Curmens/openrouting.git@v0.3.0
```

### Shell completion

```sh
openroute completion zsh > "${fpath[1]}/_openroute"   # zsh; also bash, fish, powershell
```

`openroute completion --help` shows how to load it for each shell.

### First run

From inside a project you want to route tasks for:

```powershell
openroute init      # writes ~/.openrouting/config.json and registers this project
openroute doctor    # checks config, backends on PATH, routes, graphify
openroute kinds     # shows which backend each kind of task goes to
```

`doctor` exits 1 when a backend used by a route is not installed. Quota is
only discovered when a run starts; `openroute account list` shows which
logins are signed in.

## Interactive UI

In a terminal, `openroute` with no command (or `openroute tui`) opens a
keyboard-driven UI for the current project:

- **Overview**: the project, the config files in effect, each kind's route and
  where it is set, which CLIs are installed and how many logins are signed in.
- **Accounts**: every backend with its CLI, login folder and sign-in status.
  `a` adds an account (a form asks for the CLI, name, login folder, routes,
  model, and whether to save it globally or for this project only), `l` signs
  in (the CLI's own login runs in the terminal, then you come back), `t` sends
  a tiny read-only test brief, `d` removes one.
- **Routes**: pick a kind and edit its steps: `J`/`K` reorder, `a` add, `m`
  change the model, `d` remove. `p` switches between the global config and the
  project's; `w` saves after checking that the result loads, `u` discards.
- **Run**: `e` opens a form for the brief (Task, Context, Done when, Budget,
  Evidence required) with its size checked against the limits as you type.
  Pick a kind with the arrow keys to see its route and each backend's sign-in
  status. `p` previews the prompt (`run --dry-run`, nothing is sent); `enter`
  runs it, asking first for write-mode kinds. The output shows as it arrives,
  including each fallback and the final STATUS; `c` cancels, `esc` goes back
  and `o` shows the last output again. Each run goes through `openroute run`
  in a child process, so it is checked, routed and logged exactly like a
  scripted run.
- **History**: this project's runs, newest first, with the totals that
  `openroute stats` prints; `n` adds a memory note (`openroute remember`).
- **Help**: the keys, and the matching commands.

When stdin or stdout is not a terminal (scripts, agents), `openroute` alone
still prints a usage error and exits 2, and `openroute run` is unchanged.

## Desktop app

A desktop app for macOS, Windows and Linux with the same features as the
interactive UI, plus chats with your agent CLIs, a Sessions cockpit and
token-usage analytics. Pick a project in the sidebar, or "All projects", and
open a page:

- **Chats**: chat with Claude Code or Codex in the selected project, under one
  of your accounts, read-only or allowed to edit files. The model picker only
  unlocks stronger models as the chat's confidence score allows, and each chat
  shows its context use and token budget. Type while a turn runs to steer it,
  or stop it. Replies render as markdown, with tool calls folded into steps.
  The right panel shows the project's files and its uncommitted changes as a
  diff.
- **Sessions**: a cockpit for every project at once. **Live** shows running
  and recent chats with their meters, Steer and Stop, a model picker and a
  suggestion when a cheaper unlocked model would do; **Prompts** lists the
  prompts you sent from the app, Claude Code and Codex, searchable by text,
  project, account and period; **Sessions** lists recent chats and CLI
  sessions with their tokens. Model costs are relative weights you can change
  under `chat.tiers` in the config.

- **Chat failover**: with `chat.failover.enabled` and an ordered
  `chat.failover.accounts` list, a chat turn that fails because its account
  hit a limit or lost its sign-in (the account's `limit_patterns`) is taken
  over by the next account in the list, which can use the other CLI. The new
  account starts a fresh session. It gets the last turns of the chat, built
  locally with no model call, plus the message to answer, and the chat shows
  who took over and why. A read-only chat hands over on its own. An edit chat
  hands over on its own only when the failed turn changed no files: its
  before and after snapshots must match. Otherwise the chat waits until you
  press **Let it take over**. The app refuses that too if the files changed
  again since the failure. An account is not tried twice for the same message.

- **Usage**: tokens used per day by Claude Code and Codex, read from the
  session logs of every account folder (`~/.claude`, `~/.codex`, and the login
  folders of your extra accounts). A heatmap shows the last year; hover over or
  focus a day to see its total, split into input, cache and output, by
  account. Click a day for its sessions. Filters pick accounts, tools, a year,
  and whether cache reads count; tiles show the busiest day and streaks, and
  charts break usage down by account, model and project. Runs that went
  through openroute show as a count, not as extra tokens. Counts are cached in
  `~/.openrouting/usage-cache.json`, which keeps days whose logs the CLIs have
  since deleted.
- **New run**: write a brief, see the kind's route and each backend's sign-in
  status, preview the prompt, and run it, with the output shown as it arrives.
  Runs go through `openroute run`, so they're checked, routed and logged like
  scripted runs.
- **History**: runs across projects or for one project, with totals, run
  details and memory notes. A run's details show its verification checks
  (with the output of any that failed), the `file:line` citations under its
  EVIDENCE and whether each was found, and the files it changed. Runs whose
  checks failed after a DONE show as UNVERIFIED and don't count as done.
- **Accounts**: add, sign in, test and remove accounts. Sign-in runs the CLI's
  own login and shows its output; links open in your browser, a box sends a
  pasted code to it, and "Open in Terminal instead" is there for logins that
  need a real terminal.
- **Routes**: reorder, change, add and remove each kind's steps in the global
  config or the selected project's. Every save is checked first.
- **API**: start and stop the [API server](#api-server) while the app is
  open (optionally whenever it opens), create and revoke keys, and copy the
  model names and ready-made curl and Python examples. It uses the same keys
  as `openroute serve`; run one or the other on a given port.

**Updates:** the app asks GitHub for new versions when it starts and every six
hours. When there is one, **Update to X** appears in the status bar; it opens
the patch notes, and on macOS and Windows it can download the update, check it
against the release's checksums, install it and restart. It won't restart while
a chat, a run or an API request is going. On Linux it opens the download page.
After an update the app shows what's new; if an update couldn't be finished, it
says so and links to the download page. Check by hand, reread the notes or turn
the check off in the menu at the bottom of the sidebar.

Apart from that check, which includes no account or usage data, the app itself
sends nothing anywhere: it reads local logs and configs, and runs your agent
CLIs only when you start a chat, a run, a test or a sign-in.
Chats and runs send your prompts to the model through those CLIs, as using
them directly would. Themes (Eucalyptus, Claude, Breeze) and light or dark
mode are in the menu at the bottom of the sidebar.

**Download** from the [latest release](https://github.com/Curmens/openrouting/releases/latest):

| Platform | File |
|---|---|
| macOS (Apple silicon and Intel) | `openroute-desktop-darwin-universal.zip` |
| Windows x64 | `openroute-desktop-windows-amd64.exe` |
| Windows ARM64 | `openroute-desktop-windows-arm64.exe` |
| Linux x64 | `openroute-desktop-linux-amd64.tar.gz` |
| Linux ARM64 | `openroute-desktop-linux-arm64.tar.gz` |

The builds are not signed by Apple or Microsoft, so the first start needs one
extra step:

- **macOS 12 or later**: unzip and move `openroute.app` to Applications. Open
  it once; when macOS says it can't check the app, go to System Settings ›
  Privacy & Security and click **Open Anyway** (on macOS 14 and earlier,
  right-click the app and choose **Open** instead). Or run
  `xattr -dr com.apple.quarantine /Applications/openroute.app`.
- **Windows 10 or 11**: run the `.exe`; if SmartScreen stops it, click **More
  info**, then **Run anyway**. The app needs the WebView2 runtime, which
  Windows 10 and 11 normally include.
- **Linux** (Debian 12, Ubuntu 24.04, Fedora 38 or later): needs GTK 3 and
  WebKitGTK 4.1 (`libwebkit2gtk-4.1-0` on Debian and Ubuntu, `webkit2gtk4.1`
  on Fedora). Unpack the archive and run
  `./openroute-desktop/install.sh`, which installs
  `~/.local/bin/openroute-desktop` with a menu entry and icon.

The desktop app finds your agent CLIs on the PATH your login shell sets up, so
install and sign in to them as for the command line. It doesn't install the
`openroute` command; get that separately (see [Install](#install)) to script
runs.

To build it yourself you need Go, Node.js and the
[Wails 3](https://v3.wails.io) CLI; run `desktop/build.sh darwin`, `windows` or
`linux` (Linux builds in Docker). The files go to `desktop/release/`.

## API server

`openroute serve` runs an OpenAI-compatible API on this computer, so scripts,
apps and tools that accept an OpenAI base URL can use your signed-in Claude
Code and Codex accounts with an API key. The desktop app doesn't need to be
open.

```sh
openroute key create my-script   # prints the key once; save it
openroute serve                  # http://127.0.0.1:8787/v1
```

```sh
curl http://127.0.0.1:8787/v1/chat/completions \
  -H "Authorization: Bearer $OPENROUTE_API_KEY" \
  -d '{"model": "claude/sonnet", "messages": [{"role": "user", "content": "Hello"}]}'
```

```python
from openai import OpenAI
client = OpenAI(base_url="http://127.0.0.1:8787/v1", api_key="or-...")
reply = client.chat.completions.create(model="codex-2", messages=[{"role": "user", "content": "Hello"}])
```

- **Endpoints:** `GET /v1/models` and `POST /v1/chat/completions`, with
  `stream: true` (server-sent events, plus `stream_options.include_usage`).
  Messages take text only; tools, images and other request options are
  ignored or refused.
- **Models:** an account name (`claude`, `codex-2`) uses that CLI's default
  model; `account/model` (`claude/haiku`, `codex/gpt-6-luna`) picks one of the
  models under `chat.tiers`. `openroute serve` prints the list at start. Only
  Claude Code and Codex accounts are served.
- **How it runs:** each request starts the account's CLI once, read-only, in
  an empty folder (`~/.openrouting/api-workdir`, or `--dir`), with no memory
  between requests: earlier messages in the request are sent along as a
  transcript. Token counts come from the CLI. At most 4 requests run at once
  (`--max-concurrent`); a client that disconnects stops its run.
- **Access:** it listens on 127.0.0.1 only (port `--port` or `OPENROUTE_PORT`),
  so only programs on this computer can reach it, and every request needs a
  key. Keys are stored as SHA-256 hashes in `~/.openrouting/api-keys.json`;
  `openroute key list` shows them with when each was last used, and
  `openroute key revoke NAME` turns one off at once.

Requests use your subscriptions' limits like any other use of the CLIs.

## Running a task

A brief is plain text with four required fields:

```text
Task: add a --json flag to `openroute stats`
Done when: `openroute stats --json` prints valid JSON and tests pass
Budget: 3 attempts at the test suite
Evidence required: test output
Context: (optional) files, constraints, what you already tried
```

```powershell
openroute run code brief.txt            # brief from a file
Get-Content brief.txt | openroute run review
openroute run architect "Task: ...`nDone when: ...`nBudget: ...`nEvidence required: ..."
openroute run code brief.txt --dry-run  # print the assembled prompt, run nothing
openroute run code brief.txt --backend claude --model opus   # bypass the route
```

Other flags: `--ttl SECONDS`, `--no-knowledge`, `--no-graph`, `-C DIR` (act on
another project directory). `OPENROUTE_TTL` and `OPENROUTE_CWD` set defaults
for `--ttl` and `-C`; a flag on the command line wins. `openroute run --help`
lists everything.

### Kinds and fallback

| kind | mode | default route | graph |
|---|---|---|---|
| review | read | codex → claude (opus) | no |
| architect | read | claude (opus) → codex | yes |
| code | write | codex → claude (sonnet) | no |
| debug | write | claude (sonnet) → codex | no |

`openroute kinds` prints the effective table. A later backend is tried **only**
when the earlier one is not on PATH or looks out of quota / logged out (its
`limit_patterns` matched). A run that simply fails, times out or forgets its
`STATUS:` line is not retried elsewhere. For write kinds, if the failed attempt
already changed the working tree (git status/diff fingerprint), fallback stops
so two agents never stack edits; check `git status` and rerun with `--backend`.

### Why a run didn't finish

Each ledger line has a `failure` class, or null for a plain DONE. Each try in
the route also gets its own line under `attempts`, with its backend, model,
outcome, failure, time and reason. `openroute stats` and the TUI's History tab
count the classes (`not done: quota 2, auth 1`).

| failure | meaning |
|---|---|
| `quota` | usage limit reached or out of credit |
| `auth` | signed out, login expired or bad API key |
| `rate_limit` | too many requests; try again shortly |
| `provider_error` | the model service failed or is overloaded |
| `missing` | the CLI isn't on PATH |
| `start_error` | the CLI couldn't be started or is set up wrong |
| `timeout` | the TTL ran out |
| `no_status` | exited cleanly without a `STATUS:` report |
| `crash` | exited with an error, or was killed, without a report |
| `blocked` / `budget` | reported BLOCKED or BUDGET_EXHAUSTED |
| `unverified` | reported DONE, but checks or evidence failed |

Quota, auth, rate limit and provider errors are told apart by which of the
backend's `limit_patterns` matched. Runs logged before this field existed show
`unavailable` for all four.

### Limits

| limit | default | key |
|---|---|---|
| brief size (refused above) | 10000 bytes | `limits.max_brief_bytes` |
| brief size (warning) | 6000 bytes | `limits.warn_brief_bytes` |
| project knowledge in prompt | 2500 bytes | `limits.knowledge_bytes` |
| `remember` notes included | 15 most recent | `limits.memory_notes` |
| wall clock per attempt | 900 s | `limits.ttl_seconds` |
| graph query budget | 800 | `graph.budget` |

On timeout the whole process tree is killed (`taskkill /T` on Windows,
process group on POSIX). A run started from inside a routed run is refused
(`OPENROUTING_DEPTH`), so agents can't recurse into each other.

### Exit codes

| code | meaning |
|---|---|
| 0 | the backend reported `STATUS:` (DONE, BLOCKED or BUDGET_EXHAUSTED — read it) |
| 2 | usage error, bad brief, bad config, or nested run |
| 3 | backend ended without a `STATUS:` line |
| 4 | no backend in the route was available |
| 5 | the backend reported DONE, but a verification check failed |
| 6 | the organization policy did not allow the run (see [Policy](#policy)) |
| 124 | TTL reached |
| 130 | interrupted |
| other | the backend's own non-zero exit code |

## Verification

`openroute verify` runs the checks you configure for a project (tests, type
checker, linter, security scanner) and reports machine-checked evidence: each
check's result, how long it took, the end of its output when it failed, and
the files changed in the working tree. The model proposes; these checks, which
don't depend on any model, decide whether the work holds up.

Add suites to the global config or a project's `config.json`:

```json
{
  "verification": {
    "ttl_seconds": 600,
    "output_bytes": 4000,
    "suites": {
      "code": ["go test ./...", "go vet ./..."],
      "web": ["npm test", "npm run lint"],
      "security": [["semgrep", "scan", "--config", "auto", "--error"]]
    }
  }
}
```

A string check runs through the shell (`/bin/sh -c`, or `cmd /c` on Windows);
a list runs as is, with no shell. Checks run one after another in the project's
root folder, and every check runs even after one fails. `ttl_seconds` limits
each check (the whole process tree is killed when it runs out), and
`output_bytes` limits how much output a check keeps. Suites merge across config
layers by name, so a project can add a suite or replace one.

```sh
openroute verify                 # every suite
openroute verify code security   # only these
openroute verify --json          # the report as JSON
openroute verify --ttl 120       # a shorter limit per check
```

Exit codes: 0 when every check passed, 1 when one failed, 2 when no suites are
configured or the config is wrong.

### Verification gate

A kind's `verify` makes its runs earn their DONE: `true` runs every suite, a
list runs the named ones.

```json
"kinds": {
  "code":  { "verify": ["code"] },
  "debug": { "verify": true }
}
```

The prompt then lists the checks and asks the agent to run them before it
reports DONE. When the backend reports `STATUS: DONE`, openroute runs the
checks itself. If every check passes, the run is done. If one fails, the run's
outcome becomes `unverified` and `openroute run` exits 5. The ledger keeps the
check results (failed checks keep the end of their output), `stats` doesn't
count the run as DONE, and History shows it as UNVERIFIED. A BLOCKED or
BUDGET_EXHAUSTED report, or a run with no report, is left as it is. `--no-verify`
skips the checks for one run, and `--dry-run` shows which ones would run. `openroute doctor` lists the configured
suites. Semgrep isn't installed with openroute; add a security suite only where
it is.

### Evidence

Every report ends with an `EVIDENCE:` line, and the prompt asks the agent to
cite files as `path:line` (or `path:start-end`) from the project root. After a
run that ends with a report, openroute reads the citations under `EVIDENCE:`
and checks each one against the project. The file has to exist inside the
project and have that many lines. For write kinds it also records what the run
changed: each file's git status and added and removed lines. Files that were
already changed before the run are marked `preexisting` and left out of the
totals.

```text
openroute: evidence: 3 citations, 1 not found; 2 files changed (+18 -4)
openroute:   citation internal/runner/runer.go:679: no such file
```

The ledger keeps all of it under `evidence`. By default a bad citation is only
a warning. With `"evidence": {"strict": true}`, a DONE whose citations don't
all hold becomes `unverified` and exits 5, just like a failed check. A citation
only shows that a line exists. It doesn't show that the line says what the
agent claims.

## Tracing

openroute can send an OpenTelemetry trace of every `openroute run` and
`openroute verify` to any OTLP collector (Jaeger, Grafana Tempo, Honeycomb,
Datadog and others). It's off unless an endpoint is set:

```sh
export OTEL_EXPORTER_OTLP_ENDPOINT=http://localhost:4318   # OTLP over HTTP
openroute run code brief.txt
```

The usual `OTEL_EXPORTER_OTLP_*` variables (headers, traces endpoint,
timeout) apply, and `OTEL_SDK_DISABLED=true` turns tracing off.

- **`openroute run KIND` span**: project, kind, mode, brief and prompt bytes,
  exit code, final backend, outcome, failure class, evidence counts, changed
  files and lines, and whether verification passed.
- **`invoke_agent BACKEND` span**, one per attempt, timed as it ran. It uses
  the GenAI conventions: `gen_ai.operation.name`, `gen_ai.agent.name`,
  `gen_ai.request.model`, `gen_ai.provider.name` (anthropic for claude, openai
  for codex) and `gen_ai.usage.input_tokens` / `output_tokens` / cache tokens.
  It also carries the cost, outcome and failure class.
- **`verify SUITE` span**, one per check, with its command, exit code and
  result.

Spans never carry the brief, prompt, reply or check output. If the collector
can't be reached, openroute prints a warning and the run's result doesn't
change.

## Policy

An organization can guard every routed run with a policy file:
`OPENROUTING_POLICY`, or `policy.json` in the openroute home. It sits outside
the layered config, so a project's config cannot loosen it. A broken policy
file refuses every run instead of being ignored. Before anything executes,
`openroute run` gets a decision. Unknown fields are rejected, and every field
is optional:

```json
{
  "backends": ["claude", "codex"],
  "models": ["claude:sonnet", "claude:haiku", "codex:*"],
  "max_tier": "strong",
  "budget": {"daily_cost_usd": 50, "max_prompt_bytes": 200000},
  "projects": {"allow": ["github-com-acme-app", "C:/work/*"], "write": ["github-com-acme-app"]},
  "approval": {"write": false, "risk": ["high"]},
  "secrets": "redact",
  "pii": false,
  "audit": {"path": ""},
  "retention": {"ledger_days": 90}
}
```

- **Backends and models** are allowlists. Route steps outside them are
  skipped, and the run is refused when no step is left. Escalation and the
  classifier respect them too.
- **`max_tier`** caps dynamic routing and escalation. A stricter
  `routing.max_tier` in the config still applies.
- **Budget**: a run is refused once today's runs, across every project's
  ledger, have cost `daily_cost_usd`, or when the prompt is larger than
  `max_prompt_bytes`.
- **Projects**: `allow` limits which projects may run at all, and `write`
  limits which may run kinds that edit files. Each entry is a project id or a
  glob on the project root.
- **Approval**: write-mode runs, or runs that preflight rates at the listed
  risk levels, need a person to pass `--approve`.
- **Secrets and PII**: `redact` replaces private keys, cloud and API tokens and
  password assignments in the prompt, including an escalation's prompt, with
  `[REDACTED ...]`. With `pii`, email addresses and phone numbers are replaced
  as well. `block` refuses a prompt that contains any of them.
- **Audit**: one JSON line per decision goes to `audit.jsonl` in the home, or
  to `audit.path` (set it to `"off"` to disable). Each line records the time,
  project, kind, mode, risk, route, allow or deny with the reasons, skipped
  steps, what was redacted, whether it was approved, and whether it was a dry
  run. The prompt is never logged. A run that cannot write its audit line is
  refused.
- **Retention**: after each run, ledger lines older than `ledger_days` are
  dropped.

The ledger's `policy` field records the decision for each run.
`openroute stats --routing` gives the analytics, `openroute policy show`
prints the policy in effect, and `openroute doctor` names it. Chats in the
desktop app and API server requests are not covered yet.

## Configuration

Layers, later wins: built-in defaults (`openroute config --defaults`) <
`~/.openrouting/config.json` < the project's `config.json`. Objects merge key
by key; lists (routes, commands) replace. Keys starting with `$` are comments.
`OPENROUTING_HOME` moves the home folder. `openroute config` prints the merged
result for the current project.

Routes can be changed from the command line (or the UI) instead of by hand. A
step is `BACKEND` or `BACKEND:MODEL`; `--project` writes the project's config,
whose route then replaces the global one for that kind:

```sh
openroute route show                      # each kind's route and where it is set
openroute route set code codex claude:sonnet
openroute route add review claude-2:opus --at 2
openroute route move review codex 1
openroute route remove review claude-2
openroute route reset review --project    # back to the global route
```

Every change is checked before it is written: if the result would not load
(an unknown backend, an empty route), nothing is saved. The old file is kept
as `config.json.bak-<time>` (the newest five), and the new file is written with
two-space indents, keeping key order and `$` comments.

Example: Claude Max for design and debugging, ChatGPT/Codex for the bulk of
coding and reviews, opencode as last resort:

```json
{
  "limits": { "ttl_seconds": 1200 },
  "kinds": {
    "review":    { "route": [{"backend": "codex"}, {"backend": "claude", "model": "opus"}] },
    "architect": { "route": [{"backend": "claude", "model": "opus"}, {"backend": "codex", "model": "gpt-5"}] },
    "code":      { "route": [{"backend": "codex"}, {"backend": "claude", "model": "sonnet"}, {"backend": "opencode"}] },
    "debug":     { "route": [{"backend": "claude", "model": "sonnet"}, {"backend": "codex"}] },
    "docs": {
      "description": "Write or update documentation",
      "mode": "write",
      "route": [{"backend": "claude", "model": "haiku"}],
      "graph": false
    }
  }
}
```

New kinds are just new keys. A new backend is a command template:

```json
"backends": {
  "gemini": {
    "command": ["gemini", "{model_args}", "{mode_args}", "-p", "{prompt}"],
    "model_args": ["-m", "{model}"],
    "modes": { "read": [], "write": ["--yolo"] },
    "prompt_via": "arg",
    "output": "text",
    "limit_patterns": ["quota", "rate limit"]
  }
}
```

Placeholders: `{model_args}` (dropped when no model is set), `{mode_args}`,
`{prompt}` (with `prompt_via: "arg"`), `{cwd}`. `output` is `text` (streamed
live; tokens via `usage_regex`) or `claude-json` (Claude Code's
`--output-format json`; tokens and cost read from it). `env` adds environment
variables for that backend.

A route step can also set `agent` and `env`. `agent` works with backends that
define `agent_args` (built in: opencode, as `--agent NAME`) and replaces the
mode args, so give read kinds a read-only agent. `env` is merged over the
backend's `env`. One opencode backend can then serve several kinds:

```json
"kinds": {
  "review": { "route": [{"backend": "opencode", "model": "provider/large", "agent": "review"}] },
  "code":   { "route": [{"backend": "opencode", "model": "provider/fast", "agent": "build",
                         "env": {"OPENCODE_DISABLE_CLAUDE_CODE_PROMPT": "1"}}] }
}
```

### Several accounts or subscriptions

The quick way, for Claude Code and Codex:

```sh
openroute account add claude claude-2 --kinds review,architect --model opus
openroute account login claude-2    # runs `claude auth login` with CLAUDE_CONFIG_DIR=~/.claude-2
openroute account test claude-2     # a tiny read-only brief; exit 0 when it answers
openroute account list              # every backend, its login folder and sign-in status
```

`account add` writes the backend and route steps described below. In a
terminal it asks whether to save the account in the global config (every
project) or in this project's config only; `--global` or `--project` answer
up front, and without a terminal it goes to the global config. An account
saved for one project is only known there, so run its `login` and `test`
from that project's folder (or with `-C`). It also creates the login folder
(`--dir`, default `~/.NAME`) and, for Codex, sets it to keep the login in a
file. `account remove NAME` takes the backend and its route steps out again;
the login folder is left alone.

Under the hood, each account is its own backend with `"extends"`. The backend starts from a
copy of the one it names and merges its own keys over it (dicts merge, lists
replace), so an account usually sets only `env`, pointing the CLI at that
account's login. A leading `~` in an `env` value means your home folder.

List the accounts in order in a route. When one hits its usage limit, the run
falls back to the next. Each account is a separate backend, so `openroute stats`
counts them separately, `doctor` lists them, and `--backend NAME` picks one.
Add as many as you have. To use them for one project only, put them in that
project's `config.json` (`openroute project` shows where it is).

| CLI | Where it keeps the login | Several accounts |
|---|---|---|
| Claude Code | the folder in `CLAUDE_CONFIG_DIR` (default `~/.claude`) | Yes, one folder per account |
| Codex | the folder in `CODEX_HOME` (default `~/.codex`) | Yes, one folder per account, with file credential storage |
| Antigravity (`agy`) | the OS keyring | Subscriptions: one at a time. Gemini API keys: several |

#### Claude Code

Sign each extra account in once, in its own folder:

```sh
CLAUDE_CONFIG_DIR=~/.claude-2 claude auth login
```

In PowerShell: `$env:CLAUDE_CONFIG_DIR = "$HOME\.claude-2"; claude auth login`.

```json
{
  "backends": {
    "claude-2": { "extends": "claude", "env": { "CLAUDE_CONFIG_DIR": "~/.claude-2" } }
  },
  "kinds": {
    "code": { "route": [{"backend": "claude", "model": "sonnet"}, {"backend": "claude-2", "model": "sonnet"}] }
  }
}
```

A second `CLAUDE_CONFIG_DIR` also has its own settings, `CLAUDE.md` and
plugins. openroute only needs the login.

#### Codex

Codex keeps its config and login in `CODEX_HOME`. Its
`cli_auth_credentials_store` setting can instead put the login in the OS
keyring, which every folder shares, so set each extra account's folder to
`file` before signing in (`openroute account add codex ...` does this for you):

```sh
mkdir -p ~/.codex-2
echo 'cli_auth_credentials_store = "file"' >> ~/.codex-2/config.toml
CODEX_HOME=~/.codex-2 codex login
```

In PowerShell, create `$HOME\.codex-2\config.toml` with the same line, then
run `$env:CODEX_HOME = "$HOME\.codex-2"; codex login`. The new folder starts
empty: copy over any other settings from `~/.codex/config.toml` that you need.

```json
{
  "backends": {
    "codex-2": { "extends": "codex", "env": { "CODEX_HOME": "~/.codex-2" } }
  },
  "kinds": {
    "code": { "route": [{"backend": "codex"}, {"backend": "codex-2"}] }
  }
}
```

#### Antigravity

openroute has no built-in Antigravity backend, so add one. It uses the CLI's
headless mode (`agy -p`). Like the Codex entry, it hasn't been run here, so
try a small read-only run first. Google's docs don't promise that `plan` mode
never edits files.

```json
{
  "backends": {
    "antigravity": {
      "description": "Antigravity CLI (agy)",
      "command": ["agy", "{model_args}", "{mode_args}", "-p", "{prompt}"],
      "model_args": ["--model", "{model}"],
      "modes": { "read": ["--mode", "plan"], "write": ["--mode", "auto"] },
      "prompt_via": "arg",
      "output": "text",
      "limit_patterns": ["authentication required", "quota", "rate limit", "resource_exhausted"]
    }
  }
}
```

`agy` keeps its subscription login in the OS keyring and has no setting or
environment variable to use a different one. So openroute can use only one
Antigravity subscription at a time: signing in to another account replaces the
login for every run on the machine.

Several Gemini API keys do work. With `"modelProvider": "gemini"` in
`~/.gemini/antigravity-cli/settings.json`, `agy` reads `GEMINI_API_KEY` from
its environment, so each backend can carry its own key. Add the first key to
the `antigravity` backend above, and one backend for each extra key:

```json
{
  "backends": {
    "antigravity":   { "env": { "GEMINI_API_KEY": "<first key>" } },
    "antigravity-2": { "extends": "antigravity", "env": { "GEMINI_API_KEY": "<second key>" } }
  }
}
```

That setting switches every `agy` run on the machine from the subscription to
API keys, which are billed per use. The keys are stored in plain text in
openroute's `config.json`, so keep that file private.

> **Codex flags are unverified.** The default `codex` entry
> (`codex exec --skip-git-repo-check --sandbox read-only|workspace-write -m MODEL -`)
> follows the Codex CLI docs but was not run here (codex wasn't installed).
> Try a small read-only run first (`openroute run review brief.txt --backend codex`)
> and override `backends.codex.command` / `modes` if your version differs.

## Project knowledge

Each project gets its own folder under `~/.openrouting/projects/<id>/`:

| file | purpose |
|---|---|
| `knowledge.md` | curated facts: stack, commands, conventions, pitfalls (edit by hand) |
| `memory.md` | dated notes appended by `openroute remember` |
| `config.json` | per-project overrides (routes, limits) |
| `runs.jsonl` | ledger of every run |
| `project.json` | id, root, remote |

The id is the normalized git remote (`github.com/me/app` → `github-com-me-app`),
so clones and worktrees share knowledge; without a remote it is the folder name
plus a hash of its path. Force one with `OPENROUTING_PROJECT=name`.

Before each run the non-empty sections of `knowledge.md` plus the latest
notes are put ahead of the brief, trimmed to `limits.knowledge_bytes`.
Template comments and empty headings are dropped, so an untouched template
adds nothing.

```powershell
openroute remember "integration tests need docker running"
openroute knowledge         # what the next prompt will include
openroute project           # id, root, paths
openroute project path      # the project's folder
openroute project list
```

## Graphify

For kinds with `"graph": true` (default: architect), when
[graphify](https://pypi.org/project/graphifyy/) is installed and the project is
a git repo, `openroute` builds `graphify-out/` locally (`GRAPHIFY_BACKEND=none`,
no model calls), keeps it out of git via `.git/info/exclude`, refreshes it on
later runs, and appends the query result for the brief's `Task:` line under
`## Code graph (partial; verify in the files)`. A graph the repo commits is
queried but never rewritten. Any failure just skips the section. Disable with
`"graph": {"enabled": false}` or `--no-graph`.

## Stats and agent instructions

### Routing baseline

Each ledger line records how its route was picked. `routing.selected_by` is
`route`, `user_backend` (`--backend`) or `user_model` (`--model`). The line
also records the route steps and the prompt's size by part (`context`: brief,
knowledge, graph and the rest). `openroute stats --routing` totals the runs
per backend and model, for measuring routing changes against:

```text
routing baseline: 42 runs (github-com-me-app)
backend      model           runs   done verified    fb  user    avg s    avg tok    cost $
claude       sonnet            18    83%    12/14     2     3     95.2      41210      6.12
               not done: unverified 2, budget 1
```

`--json` prints the same numbers for scripts, and `--all` covers every project.

### Preflight

`openroute preflight KIND [BRIEF]` sizes a brief before anything runs. It
calls no model and changes nothing. It reads only local evidence:

- the brief's size and the files and folders it names (checked against the project)
- the packages those files are in, and whether tests sit next to them
- the working tree's current diff
- words that point to security-sensitive work (auth, tokens, secrets, payments and so on)
- words that point to work that can lose data (delete, drop, migrate and so on)
- words that point to broad work (refactor, architecture, concurrency) or to small fixes (typo, rename)
- the kind's verification suites
- how often this kind's earlier runs in this project failed to end done

It prints a complexity and a risk (low, medium or high), a model tier (cheap,
medium, strong or strongest) with the route's backend and model for that tier,
a confidence, a rough token budget, the verification suites to run (a
`security` suite is added for security-sensitive work), and the reasons.
`--json` prints all of it, including the raw signals.

```text
code: complexity high, risk medium -> strong tier: claude (opus), confidence 0.85
estimated tokens: about 66387
reasons:
  - crosses 4 packages
  - asks for broad work (refactor)
  - touches security-sensitive code (auth, session)
```

Tiers map to models per backend or CLI under `routing.models`. The defaults
are haiku, sonnet, opus and opus for claude, and the `chat.tiers` models for
codex. Accounts that `extends` a CLI use that CLI's map. When the confidence is
below `routing.preflight.max_auto_confidence` (0.85), the tier is raised to at
least `routing.preflight.ambiguous_tier` (medium).

`openroute eval routing [FILE]` runs preflight on every case in the dataset
below and scores complexity, risk, tier (too cheap or too strong) and
verification suites against the labels. `--all` lists the cases that matched
too.

### Graph signals

When the kind uses the graph (`graph: true` and `graph.enabled`), preflight
also reads `graphify-out/graph.json`, if there is one. Preflight never builds
or refreshes the graph. It takes the nodes in the files the brief names, and
the nodes whose names the brief uses, and measures from them:

- the files, packages, relationships and graph communities within two hops
- the longest chain of dependents, capped at 4

These raise the complexity only when the graph is **fresh**. A graph is stale
when the last commit is newer than it, or when a working-tree file changed
after it was built, and the reasons then say so. The graph section of a run's
prompt now begins with a provenance line: when the graph was built, the
commit, and whether it is fresh. The ledger's `routing.graph` records the
same.

### Similar briefs (semantic routing)

`routing.semantic.enabled` turns on a local TF-IDF index over the labelled
dataset: `routing-eval.jsonl`, or the file in `routing.semantic.dataset`.
There is no model, no network and no hosted vector database. Preflight lists
the `neighbours` (5) most similar briefs of the same kind at or above
`min_similarity` (0.35). It uses them only when its own confidence is below
`max_auto_confidence`, at least `min_neighbours` (2) briefs agree, and their
similarity-weighted vote reaches `min_agreement` (0.6). In that case the tier
moves one step at most toward theirs, and it never drops for a high-risk
brief. Similar briefs are a hint for picking a model. They never allow edits
and never stand in for verification. `eval routing` leaves each case out of
the index while scoring it.

### Classifier for unclear briefs

`routing.classifier.enabled` lets a model size a brief when preflight is
unsure, meaning its confidence is below `max_confidence` (0.7). It runs only
then, in read mode, on `backend` and `model`. When those are empty it uses the
kind's first route step at its cheap tier. It sees the brief and preflight's
findings, never the files, and must reply with strict JSON:
`complexity`, `risk`, `tier`, `confidence`, `uncertain` and `reasons`. Each
result has a fallback:

| result | what happens |
|---|---|
| a valid, confident answer | its tier is used; for a high-risk brief it never goes below preflight's tier |
| it says it is uncertain, or its confidence is below `max_confidence` | one tier stronger than preflight's, the safer side |
| an answer that is not the strict JSON | ignored |
| the backend does not run or answer (missing, limit, timeout) | the deterministic route |

The ledger's `routing.classifier` records the backend, model, outcome, tier
and the answer, and `selected_by` becomes `classifier` when it changed the
tier. `openroute preflight --classify` asks it too, which costs a model call.
Plain `preflight` never asks.

### Dynamic model selection

With `routing.preflight.enabled` set to true, or with `openroute run --preflight`,
every run first gets a preflight. The run keeps the kind's route as
configured, with the same backends, order and fallbacks. Only each step's
model changes, to the one `routing.models` gives that backend at the
preflight's tier. A step whose backend has no model for the tier keeps its
own model. `routing.max_tier` caps the tier to limit cost, for example
`"medium"`. `--backend`, `--model` and `--no-preflight` skip dynamic routing,
and the run uses the route as written. The preflight's verification suites
replace the kind's suites for the run.

stderr shows the decision:

```text
openroute: preflight: complexity medium, risk high -> strong tier (confidence 0.70): claude(opus) -> codex
```

The ledger's `routing` records it as `selected_by: "preflight"` with the
`complexity`, `risk`, `tier`, `confidence`, `reasons` and both the route that
ran and the `static_route`. `stats --routing` then compares the outcomes.

### Escalation after a failed check

With `routing.escalation.enabled`, a run that reports DONE but fails a
verification check is tried again, up to `max_attempts` more times (2 by
default). A failed check counts as security if its suite or command mentions
security, semgrep, gosec, bandit, audit and the like. It counts as a test if
it mentions test, pytest, vitest, jest and the like. Anything else is a
verification failure. Each kind of failure has its own policy:

| setting | default | what happens |
|---|---|---|
| `on_verification_failure` | `stronger_model` | the next tier up for the same backend |
| `on_security_failure` | `strongest_model` | the `strongest` tier |
| `on_test_failure` | `same_model_then_escalate` | the same model once, then the next tier up |

`same_model` and `stop` are also accepted. When several checks fail, the
strongest policy applies. Models come from `routing.models` and are capped by
`routing.max_tier`. Escalation stops when there is no stronger model.

The next attempt does not get the conversation. It gets the original prompt
plus a "Previous attempt" section: the failed agent's final report, the
failed checks with their output, the diff so far and the changed files. In
write mode the earlier changes stay in the working tree. The ledger lists
every attempt and an `escalations` list (`from`, `to`, `failed`, `policy`,
`tier`). The run's verification result is the last attempt's.

### Routing evaluation dataset

`openroute eval check [FILE]` validates a JSON Lines file of real, anonymized
briefs labelled with what they should get. By default the file is
`routing-eval.jsonl` in the project's folder. Each line has an `id`, a `kind`
and the `brief`, plus any of `complexity` / `risk` (low, medium, high), `tier`
(cheap, medium, strong, strongest), `verification` (suite names), `outcome`
(success, failure) and `notes`. The command reports problems by line number
and counts each label. [`eval/routing-eval.example.jsonl`](eval/routing-eval.example.jsonl)
shows the format with synthetic cases. Replace them with your own before
relying on any score.


```powershell
openroute stats         # runs, DONE rate, minutes, tokens by backend and kind (this project)
openroute stats --all   # every project
openroute instructions  # text to paste into CLAUDE.md / AGENTS.md telling an agent how to delegate
```

### Release notes and update notices

`openroute changelog` shows the installed version's release notes. Use
`openroute changelog VERSION` for a specific release (with or without `v`),
or `openroute changelog --all` for every release.

In a terminal, openroute checks for new releases and can print a notice on
stderr at most once a day. Set `OPENROUTE_NO_UPDATE_CHECK=1` to disable it.

## Tests

```powershell
go test ./...                               # needs Python for the fake backend
python -m unittest discover -s tests -t .   # frozen Python version
```

The tests use a fake backend script, so no real CLI or quota is needed.

## License

openroute is licensed under the [Apache License 2.0](LICENSE). The open-source
software it includes is listed, with its licences, in
[THIRD_PARTY_NOTICES.txt](THIRD_PARTY_NOTICES.txt).

After changing a Go or npm dependency, run `npm ci` and `npm run build` in
`desktop/frontend`, then update that file from the repo root:

```sh
go run ./internal/tools/notices
```
