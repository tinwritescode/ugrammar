<div align="center">

<img src="packaging/icon.png" width="112" alt="ugrammar icon">

# ugrammar

**Grammar fixes in every text field on your Mac.**<br>
Select text, press <kbd>⌥</kbd><kbd>⌘</kbd><kbd>G</kbd>, review the diff, apply. Or let it check while you type.

[![Latest release](https://img.shields.io/github/v/release/tinwritescode/ugrammar?style=flat-square&color=4f7cff)](https://github.com/tinwritescode/ugrammar/releases/latest)
[![macOS Apple Silicon](https://img.shields.io/badge/macOS-Apple%20Silicon-111?style=flat-square&logo=apple)](https://github.com/tinwritescode/ugrammar/releases/latest)
[![Downloads](https://img.shields.io/github/downloads/tinwritescode/ugrammar/total?style=flat-square&color=2ea44f)](https://github.com/tinwritescode/ugrammar/releases)

[**Download for macOS**](https://github.com/tinwritescode/ugrammar/releases/latest/download/ugrammar-macos-arm64.zip) · [Features](#features) · [Install](#install) · [Build from source](#build-from-source)

<img src="marketing/readme-hero.png" width="100%" alt="ugrammar checks a sentence typed without a period once typing pauses, and shows each fix with its reason">

</div>

## Features

- ✍️ **Works everywhere** — A menu-bar app that reads and writes text through Accessibility: Notes, Mail, Slack, Chrome, TextEdit and most other apps.
- ⚡ **Check as you type** — Each sentence is checked when you finish it, or after a one-second pause, period or not. Fixes you skip wait in the menu bar for later.
- 🔍 **Review every fix** — A word-level diff shows what changes. Keep or skip each fix, then apply with <kbd>⌘</kbd><kbd>↩</kbd>.
- 💡 **Learn from it** — Each fix is tagged grammar, spelling, punctuation, word or style, with a short reason in your language.
- 🎭 **Rewrite the tone** — <kbd>⌥</kbd><kbd>⌘</kbd><kbd>T</kbd> rewrites a selection as Natural, Formal, Friendly or Short, translates it, or tells you how it reads to the person receiving it.
- 🗂️ **Per-app style** — Friendly in Slack, formal in Mail: each app can have its own writing style.
- 📖 **Your words stay** — Names and jargon in your dictionary are never changed.
- 📊 **Weekly stats** — Words checked, fixes applied and your most common mistakes, stored only on this Mac.
- 🔄 **Auto-update** — New versions install themselves from GitHub Releases.

### Shortcuts

| Keys | Does |
|---|---|
| <kbd>⌥</kbd><kbd>⌘</kbd><kbd>G</kbd> | Check the selected text |
| <kbd>⌥</kbd><kbd>⌘</kbd><kbd>T</kbd> | Rewrite menu for the selected text |
| <kbd>⌘</kbd><kbd>↩</kbd> | Apply the fix in the popover |

The check hotkey can be changed in Settings.

## Install

1. Download [`ugrammar-macos-arm64.zip`](https://github.com/tinwritescode/ugrammar/releases/latest/download/ugrammar-macos-arm64.zip), unzip it and move **ugrammar.app** to Applications.
2. The app is not notarized: the first time, right-click it and choose **Open**.
3. Grant **Accessibility** when the permissions screen asks.
4. Pick an engine in Settings (see below).

> [!NOTE]
> Apple Silicon only. Updates keep the Accessibility grant, since every release is signed with the same certificate.

## Engines

- **Any OpenAI-compatible endpoint**: a local model (Ollama, LM Studio…) or a hosted one. Default `http://localhost:20128/v1`, model `xpiki/gpt-6.1-sol`.
- **Claude CLI**: each check runs `claude -p` with your logged-in Claude Code account, with no tools, no MCP and no saved session. The model defaults to `haiku`.

## Privacy

- Text goes only to the engine you pick: the selection you check or, with auto-check on, the sentence you are typing.
- Password and secure fields are skipped, as are excluded apps (1Password, Terminal, iTerm and more by default).
- The API key lives in the Keychain. Settings live in `~/Library/Application Support/ugrammar/settings.json`.
- Stats stay on this Mac, and the debug log records outcomes, never text.

## Build from source

Requires [Bun](https://bun.sh), [Go](https://go.dev) 1.27 and Xcode command-line tools. Runs on macOS 13 or later.

```bash
bun install
bun run dev        # builds the Swift helper and the web UI, then launches the app
bun run test       # Go tests, with the race detector
bun run check      # go vet and the UI's types
```

Set `PROOFY_DEBUG=1` to log outcomes (never text) to `/tmp/proofy-debug.log`. Live Claude CLI test: `UGRAMMAR_LIVE_CLAUDE=1 go test -run Live ./internal/engine -v`. Set `UGRAMMAR_DATA=<folder>` to run a copy beside the installed app, with settings of its own. More in [`TESTING.md`](TESTING.md) and [`SPIKE.md`](SPIKE.md).

<details>
<summary><b>Project layout</b></summary>

- `main.go`: puts the parts together.
- `internal/app/`: what the app does: the hotkey runs, check-as-you-type, the panel, permissions, updates. It sees macOS only through interfaces, so its tests run the whole app against a fake Mac.
- `internal/desktop/`: the windows ([Wails](https://wails.io) web views), menu-bar icon, menus and notifications.
- `internal/engine/`: the OpenAI-compatible and Claude CLI engines. `internal/eval/` and `cmd/eval/` measure them. `internal/helper/` talks to the Swift helper; `internal/update/` checks and installs releases.
- `internal/{settings,history,diff,sentence,text,flow,autocheck,popover,place,i18n,ipc}/`: the platform-free logic. `internal/ipc` also writes `src/shared/bindings.ts` when its test runs.
- `src/renderer/`: the web UI (popover, tray panel), bundled into `dist/` by `scripts/build.ts`.
- `helper/`: the Swift sidecar: hotkey, Accessibility read and write, clipboard, Keychain. It speaks JSON lines over stdio.

Claude CLI settings: `claudeModel` defaults to `haiku`; an empty `claudePath` finds `claude` on PATH, `~/.local/bin`, `~/.claude/local` or Homebrew.

</details>

<details>
<summary><b>Measuring the fixes (evals)</b></summary>

After changing a prompt, or to choose a model, run the golden cases in `evals/cases.jsonl` through the app's own engine:

```bash
bun run eval -model claude:haiku                                 # one model
bun run eval -model claude:haiku evals/runs/<earlier run>.json   # next to a saved run, such as one from before the change
UGRAMMAR_API_KEY=… bun run eval -model openai:<model> -endpoint https://…/v1 -price-in 0.1 -price-out 0.4
```

It prints a table (mistakes fixed, correct text changed, names and code kept, reasons true and clear, times, price) and every answer that went wrong. Runs are saved in `evals/runs/`, which git ignores.

- The cases are 129 texts: mistakes Vietnamese speakers make, text that is already right, code, names, and traps such as an instruction inside the text. No `good` in a case means the text must come back unchanged.
- Plain code grades what it can: a known right answer, a name or code lost, correct text changed. A judge model (`-judge`, Claude Opus 5.6 by default) grades other wordings and the Vietnamese reasons. `bun run eval -check-judge` tests the judge itself on answers with known grades.
- Each share comes with its 95% interval. Two runs whose intervals mostly overlap may differ only by luck.
- Four calls run at once; use `-parallel 1` for the truest times. The Claude price is the API's; a subscription pays with its usage limit instead.

</details>

<details>
<summary><b>Packaging and releases</b></summary>

```bash
bun run package   # -> build/ugrammar.app (arm64, ad-hoc signed)
bun run release   # -> release/: signed app zips, ugrammar.app.tar.gz, latest.json
```

The version is the one in `package.json`. `bun run release` signs with the self-signed certificate in `~/.ugrammar-signing` (`key.pem`, `cert.pem`) through `rcodesign` (`cargo install apple-codesign`), and signs the updater archive with `updater.key`, after checking that installed apps trust that key. Accessibility grants follow the certificate, so they survive updates; an ad-hoc build loses them.

Upload everything in `release/` to the GitHub release tagged `v<version>`. Installed apps read `latest.json` from the latest release every six hours, install the update in place, and offer a restart from the menu bar panel.

⚠️ **Back up `~/.ugrammar-signing`.** Without those keys, installed apps reject new updates.

</details>

## Author

Made by Tín Nguyễn ([@tinwritescode](https://github.com/tinwritescode)). Issues and ideas: [github.com/tinwritescode/ugrammar/issues](https://github.com/tinwritescode/ugrammar/issues).
