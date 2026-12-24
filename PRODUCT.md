# Product

<!-- impeccable:product-schema 1 -->

## Platform

adaptive

Desktop, not mobile: one Wails v3 app (Go backend, React web view in `desktop/frontend`) whose chrome and controls follow each OS. macOS and Windows are the design targets; Linux stays supported with a neutral fallback that gets no dedicated design effort.

## Users

Developers who pay for one or more agent-CLI subscriptions (Claude Code, Codex, opencode) and use them across several projects. Two jobs carry equal weight:

- **Chat:** talk to an agent CLI inside one project, under a chosen account, read-only or with edit rights, and watch files and diffs change.
- **Cockpit:** monitor everything at once: live sessions across projects, prompts sent, token usage and quota, run history.

## Product Purpose

openroute hands a task to the agent CLIs the user already pays for, chosen by the kind of task, with a fallback list for when one is missing or out of quota. The desktop app gives the same features as the terminal UI (accounts, routes, run brief, history) plus chats, a Sessions cockpit and token-usage analytics. Success: the user spends subscriptions they already have instead of paying per token, and always knows what is running, where, and what it costs.

## Positioning

Routing by task kind across existing subscriptions, with the same guard rails on every run: a size-limited brief, a TTL, a required `STATUS:` report, a run ledger, and per-project knowledge that never leaks between repos. In chat, the model picker unlocks stronger models only as the chat's confidence score allows.

## Operating Context

- Used next to an editor and terminal, often for long stretches, often in dark mode.
- Every page is filtered by the selected project in the sidebar, or "All projects".
- Reads and writes the same config, knowledge and run-log files as the `openroute` CLI and TUI (`~/.openrouting/`).

## Capabilities and Constraints

- Pages: Chat, Sessions (Live / Prompts / Sessions), Usage, History, Run brief, Accounts, Routes, API (the local OpenAI-compatible server and its keys). Right panel: project files and uncommitted diff.
- Stack: Wails v3, React 18, Vite, plain CSS (`desktop/frontend/src/styles.css`); no UI kit. Bindings in `desktop/frontend/bindings` are generated; do not hand-edit.
- Window chrome is set in `desktop/main.go` (macOS currently uses a hidden inset title bar and a translucent backdrop).
- Appearance settings exist today: accent theme (eucalyptus, claude, breeze), light/dark/system mode, wide layout; stored in localStorage `openroute.appearance`.
- Release builds: macOS, Windows and Linux on x64 and ARM64.

## Brand Commitments

- Name is written lowercase: `openroute` (the binary and app); the repository is `openrouting`.
- App icon and glyph: `desktop/build/appicon.png`, `desktop/build/appicon.icon/Assets/openroute_glyph.svg`.

## Evidence on Hand

Real data comes from the user's own runs, chats and usage logs. There are no testimonials, customers or benchmarks; do not invent any.

## Product Principles

1. Feel native on each OS: respect platform chrome, fonts, controls and shortcuts rather than one lookalike skin.
2. Chat and cockpit are peers: neither is buried under the other.
3. Cost and state are always visible: what is running, on which account, how much quota is left.
4. The desktop app adds no hidden behavior: it routes, logs and checks exactly like the CLI.

## Accessibility & Inclusion

No product-specific requirement established beyond keyboard operability (parity with the keyboard-driven TUI) and following system light/dark mode.
