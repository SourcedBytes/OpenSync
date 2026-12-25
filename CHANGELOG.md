# Changelog

What changed in each version of openroute, newest first. The desktop app and
`openroute changelog` show these notes, and each GitHub release starts with them.

Add a line under Unreleased with every change people will notice. When the
version is bumped, rename that heading to the new version and date; a test
fails if the current version has no notes.

## 0.10.1 (2026-12-25)

A small release that fixes updating the desktop app from inside the app.

### Fixed

- **Updating from inside the app works with the published Mac download.** That download held a hidden file that broke the app's signature, so macOS updates were undone.
- **openroute tells you when an update couldn't be finished.** It used to restart on the old version without a word. Now it says which version wasn't installed and links to the download page.

If you have 0.10.0, the app can install this version for you on macOS and Windows. From 0.9.2 or older, install it by hand once. Updating from inside the app was tested on macOS; on Windows it was only tested automatically.

Configs written for 0.9.x and 0.10.0 work unchanged.

## 0.10.0 (2026-12-24)

openroute now tells you when there is a new version, shows what changed, and can update the desktop app for you.

### New

- **The desktop app tells you when there is a new version**, shows what changed, and on macOS and Windows can install it and restart. On Linux it opens the download page. You can turn the check off in the settings menu at the bottom of the sidebar.
- **What's new:** after an update, the app shows the notes for the version you now have.
- **`openroute changelog`** prints the notes for your version. In a terminal, `openroute` also mentions a new version at most once a day; set `OPENROUTE_NO_UPDATE_CHECK=1` to turn that off.

Install this version by hand one last time: 0.9.2 and older can't update themselves. The command-line version tells you about updates but doesn't install them. Updating from inside the app was tested on macOS; on Windows it was only tested automatically.

Configs written for 0.9.x work unchanged.

## 0.9.2 (2026-12-24)

A small release: openroute now has a licence, and the downloads include the licences of the software they are built with.

### Changed

- **openroute is open source under the Apache License 2.0.** You can use, change and share it under those terms.
- **The licences of third-party software are included.** They are inside the macOS app and the Linux desktop archives. The other downloads are single files, so the text is attached to this release as `THIRD_PARTY_NOTICES.txt`.

### Fixed

- **Windows desktop app:** when another program already uses the API server's port, the app now recognises it and says so clearly. This was tested automatically on Windows, not by hand.

Configs written for 0.9.0 and 0.9.1 work unchanged.

## 0.9.1 (2026-12-24)

Two visual fixes for the desktop app. The command-line version has no changes other than the version number.

### Fixed

- **Light mode is readable when your system is in dark mode.** The window's see-through background followed the system instead of the app's own setting, which put dark text on dark glass. It now follows the System, Light or Dark choice you make in the app. This fix covers macOS and Windows, and was tested on macOS.
- **Dropdowns on macOS no longer have a glossy gradient.** They are flat, like the rest of the app.

Configs written for 0.9.0 work unchanged. See the [0.9.0 notes](https://github.com/SourcedBytes/OpenSync/releases/tag/v0.9.0) for the features added in that release.

## 0.9.0 (2026-12-24)

openroute can now check an agent's work before calling it done, pick a model to fit each brief, and follow an organization's policy. The desktop app has a new look and can run the API server.

The checks, automatic model choice, escalation and chat failover are all off until you turn them on. Configs written for 0.8.x work unchanged.

### New: checks behind DONE

- **`openroute verify`** runs the checks you configure for a project (tests, linters, scanners) and reports the results.
- **Verification gate:** set `verify` on a kind and `openroute run` runs those checks itself after the agent reports DONE. If one fails, the run is recorded as UNVERIFIED and exits 5.
- **Evidence:** the `file:line` citations in an agent's report are checked against the project, and each run records which files it changed. A bad citation is a warning unless you set `evidence.strict`.
- **Failure reasons:** runs that don't finish now say why: quota, auth, rate limit, timeout, crash and more.

### New: routing that fits the brief

- **`openroute preflight`** sizes a brief from local evidence, with no model call: complexity, risk, a model tier and which checks to run.
- **Model choice** (`routing.preflight.enabled`, or `run --preflight`): each route step uses the model for that tier. Your route's order and fallbacks stay the same.
- **Escalation** (`routing.escalation.enabled`): a run that fails its checks is retried, on a stronger model where the settings say so.
- **For unclear briefs:** a local index of similar labelled briefs (`routing.semantic`) or a classifier model (`routing.classifier`) can help choose the tier.
- **`openroute stats --routing`** and **`openroute eval`** show how routing performs.

### New: organization policy

A `policy.json` in the openroute home, or the file in `OPENROUTING_POLICY`, can limit backends, models, projects and daily cost, ask for approval, redact secrets, and keep an audit log. It guards `openroute run`. **It does not cover desktop chats or API server requests yet.** A run it refuses exits 6.

### New: tracing

Runs and verifications can be exported to any OpenTelemetry collector. Nothing is sent unless you set an `OTEL_EXPORTER_OTLP_*` endpoint.

### Desktop app

- **Redesign:** a native look on each system, a project switcher, a status bar showing what is running, and a command palette (Cmd+K or Ctrl+K).
- **API page:** start and stop the API server, manage its keys, and copy model names and examples.
- **Chats:** attach project files with `+` or `@`, and accept or reject each file a chat changed.
- **Chat failover** (`chat.failover`): when an account hits a limit, another account can take over the chat. If the failed turn left partial edits, it asks first.
- **History** shows each run's checks, citations and changed files.

The [README](https://github.com/SourcedBytes/OpenSync#readme) covers all of these.

## 0.8.0 (2026-12-16)

Use your signed-in Claude Code and Codex accounts from any program, through an OpenAI-compatible API on your own computer.

### New: `openroute serve`

```sh
openroute key create my-script   # prints the key once; save it
openroute serve                  # http://127.0.0.1:8787/v1
```

Anything that accepts an OpenAI base URL and API key can then call it, such as `curl`, the OpenAI SDKs, or editors and tools with a custom OpenAI endpoint. The desktop app doesn't need to be open.

- **Endpoints:** `GET /v1/models` and `POST /v1/chat/completions`, with streaming (`stream: true`, `stream_options.include_usage`).
- **Models:** an account name (`claude`, `codex-2`) uses that CLI's default model. `account/model` (`claude/haiku`, `codex/gpt-6-luna`) picks one of the models under `chat.tiers`. `openroute serve` prints the list.
- **How it runs:** each request starts the account's CLI once, read-only, in an empty folder. Earlier messages in the request are sent along as a transcript, and token counts come back in `usage`.
  - At most 4 requests run at once (`--max-concurrent`).
  - A client that disconnects stops its run.
  - A CLI failure, such as an account that isn't signed in, returns HTTP 502 with the CLI's message.
- **Access:**
  - It listens on 127.0.0.1 only (`--port` or `OPENROUTE_PORT`, default 8787), and every request needs a key.
  - `openroute key list` shows your keys and when each was last used. `openroute key revoke NAME` turns one off at once.
  - Keys are stored only as hashes, in `~/.openrouting/api-keys.json`.

Requests count against your subscriptions' limits like any other use of the CLIs. Messages take text only.

### Fixed

- Codex chats in the desktop app no longer fail on a temporary "Reconnecting... N/5" notice while Codex is still retrying.

Configs written for 0.7.x work unchanged.

## 0.7.0 (2026-12-15)

The first release of the **openroute desktop app** for macOS, Windows and Linux. (0.6.0 was never published, so this covers it too.) The `openroute` command line is unchanged apart from its version.

### Desktop app

- **Chats** with Claude Code or Codex in a project, under one of your accounts, read-only or allowed to edit files.
  - The model picker unlocks stronger models only as the chat's confidence score allows.
  - Each chat shows its context use and token budget.
  - Type while a turn runs to steer it, or stop it.
  - Replies render as markdown, with tool calls folded into steps.
  - A right panel shows the project's files and its uncommitted changes as a diff.
- **Sessions cockpit** across all projects:
  - **Live:** running and recent chats with their meters, Steer, Stop and a model picker. It suggests a cheaper unlocked model when one would do.
  - **Prompts:** what you sent from the app, Claude Code and Codex. Search by text and filter by project, account and period.
  - **Sessions:** recent chats and CLI sessions with their tokens.
- **Usage:** a year heatmap of the tokens Claude Code and Codex used, across every account folder, with breakdowns by account, model and project.
- **New run** and **History**, like the terminal UI's Run and History tabs.
- **Accounts:** add, sign in, test and remove accounts. **Routes:** edit each kind's steps.
- Three themes (Eucalyptus, Claude, Breeze), each in light or dark mode, chosen from the menu at the bottom of the sidebar.

The app sends nothing itself. Chats and runs send your prompts to the model through your agent CLIs, as using those CLIs directly would. It finds the CLIs on your login shell's PATH, so install them and sign in to them as you would for the command line.

Model costs used for the cheaper-model suggestion are relative weights, not prices. Change them under `chat.tiers` in the config. Configs written for 0.5.x work unchanged.

## 0.5.0 (2026-12-11)

Run briefs and look back at past runs from the interactive UI. Open it with `openroute` (or `openroute tui`) in a terminal. The tabs are now Overview, Accounts, Routes, **Run**, **History** and Help (keys 1–6).

### New

- **Run tab.**
  - `e` opens a form for the brief (Task, Context, Done when, Budget, Evidence required). Its size is checked against your limits as you type.
  - Pick a kind with the arrow keys to see its route and each backend's sign-in status.
  - `p` previews the prompt (nothing is sent). `enter` runs it; write-mode kinds ask first.
  - The output shows as it arrives, including each fallback and the final STATUS. `c` cancels.
- **History tab.**
  - This project's runs, newest first, with the same totals `openroute stats` prints.
  - The newest memory notes, and `n` to add one (like `openroute remember`).

Runs from the UI go through `openroute run`, so they're checked, routed, logged and given exit codes exactly like scripted runs. `openroute run` itself is unchanged, and so is `openroute` alone without a terminal (a usage error, exit 2).

Configs written for 0.4.x work unchanged.

## 0.4.2 (2026-12-10)

`account add` now asks where to save a new account.

### Changed

- **`openroute account add` asks whether to save the account globally or for this project only.** In a terminal it asks "Where should NAME be saved?", offering the global config (every project) or this project's config (named, with its folder).
  - Enter keeps it global, as before.
  - Esc or ctrl+c cancels without saving anything.
  - `--global` (new) and `--project` answer up front.
  - Without a terminal there's no question and the account goes to the global config, so scripts behave as before.
- **The interactive UI's add-account form asks the same question in the same words** and names the project.

An account saved for one project is only known in that project. Run its `login` and `test` from that project's folder, or with `-C <folder>`.

Configs written for 0.4.x work unchanged.

## 0.4.1 (2026-12-10)

Two fixes for 0.4.0.

### Fixed

- **`account add` can repair a broken config.** When a route named a backend that no longer existed, every command failed with `unknown backend '…'`, including `openroute account add`, which could have fixed it. Adding that account now works: the result is checked before it is saved, so an add that leaves another problem in place is still refused and nothing is written.
- **`init --force` keeps a backup.** It used to replace `~/.openrouting/config.json` without a copy. The old file is now kept as `config.json.bak-<time>`, and `init` prints where.

Configs written for 0.4.0 work unchanged.

## 0.4.0 (2026-12-10)

Manage accounts and routes without editing JSON, from the command line or an interactive UI in the terminal.

### What's new

- **Interactive UI.** Run `openroute` with no command in a terminal (or `openroute tui`):
  - **Overview:** the project, its config files, each kind's route and where it is set.
  - **Accounts:** every backend's login folder and sign-in status. `a` adds an account, `l` signs in with the CLI's own login, `t` sends a tiny read-only test brief, `d` removes one.
  - **Routes:** reorder steps with `J`/`K`, add or remove one, or change a model, in the global or the project config. `w` saves.

  Scripts and agents are unaffected: without a terminal, `openroute` alone still exits 2, and `openroute run` works as before.
- **Account commands.** Add a second Claude or Codex subscription in three steps:
  ```sh
  openroute account add claude claude-2 --kinds review,architect --model opus
  openroute account login claude-2
  openroute account test claude-2
  ```
  `account list` shows every backend with its login folder and sign-in status; `account remove` takes one out again and leaves its login folder alone. For Codex, `account add` also sets the new folder to keep its login in a file, which a second account needs.
- **Route commands.** `openroute route show | set | add | remove | move | reset`, with `--project` to change only the current project.
- **Safe saves.** Every change is checked before it is written; one that would not load (an unknown backend, an empty route) is refused and the file is left alone. The previous file is kept as `config.json.bak-<time>` (the newest five). Key order and `$comment` keys are kept; the file is rewritten with two-space indents.
- **Command line on cobra.** New `openroute completion bash|zsh|fish|powershell`; `OPENROUTE_TTL` and `OPENROUTE_CWD` set defaults for `--ttl` and `-C`; `-C` also works after the command name; `--help` on every command.

### Changes to note

- Abbreviated options such as `--def` for `--defaults` are no longer accepted. Help and usage messages look different; usage errors still exit 2.
- The Python version is frozen at 0.3.0 and does not have these features. To get them, use these binaries. Your config, knowledge and run log work with both.
- The binary is larger: about 10–11 MB, up from about 3 MB.

Configs written for 0.3.0 work unchanged.

## 0.3.0 (2026-12-10)

Use several subscriptions of the same agent CLI, such as two Claude accounts, in one project. When one account runs out, the run falls back to the next.

### What's new

- **Backend `extends`.** A backend can start from a copy of another and change only what differs. A second Claude account needs only its own login folder:
  ```json
  "backends": {
    "claude-work": { "extends": "claude", "env": { "CLAUDE_CONFIG_DIR": "~/.claude-work" } }
  },
  "kinds": {
    "code": { "route": [{"backend": "claude", "model": "sonnet"}, {"backend": "claude-work", "model": "sonnet"}] }
  }
  ```
  Sign the second account in once with `CLAUDE_CONFIG_DIR=~/.claude-work claude auth login` (PowerShell: `$env:CLAUDE_CONFIG_DIR = "$HOME\.claude-work"; claude auth login`). Each account is its own backend, so `stats`, `doctor` and `--backend` treat them separately. Put the routes in a project's `config.json` to use them for that project only. The README has a "Several accounts or subscriptions" section.
- **`~` in `env` values.** A leading `~` means your home folder, so the same config works on macOS, Linux and Windows.
- **Claude Code 2.x limits are detected.** "You've hit your session limit", the weekly and per-model limits, and "You're out of extra usage" now count as limits, so the run falls back instead of failing.

Configs written for 0.2.0 work unchanged.

## 0.2.0 (2026-12-10)

Adds per-step `agent` and `env` to routes, stops agents from adding attribution lines, and makes a rejected opencode API key fall back to the next backend.

### What's new

- **Route steps can set `agent` and `env`.** `agent` works with backends that define `agent_args`; the built-in opencode backend passes it as `--agent NAME`, in place of the read/write default. `env` is merged over the backend's own `env`. One opencode backend can now serve several kinds:
  ```json
  "kinds": {
    "review": { "route": [{"backend": "opencode", "model": "provider/large", "agent": "review"}] },
    "code":   { "route": [{"backend": "opencode", "model": "provider/fast", "agent": "build"}] }
  }
  ```
  Give read kinds a read-only agent. `openroute kinds`, dry runs and the run log show the agent, and `--backend` keeps the kind's agent and env for that backend. An invalid `agent` or `env` is reported as a config error.
- **No-attribution rule.** Every brief now tells the agent not to add `Co-Authored-By` trailers or "Generated by/with" lines to code, docs or commit messages.
- **Bad API keys fall back.** opencode's default `limit_patterns` now include `incorrect api key` and `invalid api key`, so a rejected key moves on to the next backend instead of failing the run.

Configs written for 0.1.0 work unchanged.

## 0.1.0 (2026-12-10)

First release of `openroute`, a router that hands self-contained coding tasks to the agent CLIs you already subscribe to (codex, claude, opencode). It picks a backend by task kind and falls back to the next one when a backend is missing or out of quota. Project knowledge is kept centrally, separate for each project.

These binaries are the Go build. They have no dependencies and use the same config, knowledge and run-log files as the Python version, so you can switch between the two.
