# slack-rex

> **Never open Electron Slack again.**  
> A fast, single-binary, multi-workspace Slack terminal client & AI-agent bridge — works standalone in **Ghostty, Kitty, WezTerm, Alacritty, iTerm2, tmux, Zellij**, and any modern terminal, with optional deep integration for **[Rex](https://www.superlogical.com/rex)**.

[![CI](https://github.com/kvkenyon/slack-rex/actions/workflows/ci.yml/badge.svg)](https://github.com/kvkenyon/slack-rex/actions/workflows/ci.yml)
[![Go](https://img.shields.io/badge/Go-1.27+-00ADD8?logo=go&logoColor=white)](https://go.dev)
[![Bubble Tea v2](https://img.shields.io/badge/Bubble%20Tea-v2%20%2B%20Ultraviolet-FF69B4)](https://charm.land)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)
[![Zero Admin Approval](https://img.shields.io/badge/Slack%20Admin%20Approval-Not%20Required-2cbe4e)](#2-authenticate-zero-admin-approval)

<p align="center">
  <img src="docs/preview.svg" alt="slack-rex 3-pane terminal UI with inline Kitty image, GitHub PR card, Linear links, and thread drawer" width="100%" />
</p>

## Why `slack-rex`?

Most terminal Slack clients require workspace admin approval for a custom OAuth app, render raw JSON or mangled `<url|text>`, break on emoji widths, can't display screenshots, and know nothing about your terminal workflow.

`slack-rex` is built to be an **actual daily-driver replacement** for the 1.5 GB Electron app:

- **Zero Admin Approval & Multi-Workspace** — Imports your already signed-in macOS Slack Desktop session in one command (`slack-rex auth --desktop`, decrypted locally via macOS Keychain) or from a browser `Copy as cURL` snippet (`slack-rex auth --curl`). Credentials live exclusively in macOS Keychain.
- **Game-Loop Framebuffer (Bubble Tea v2 + Ultraviolet)** — Double-buffered 2D cell grid with cell-level diffing, **DEC Mode 2026 Synchronized Output**, and cached message-list rendering. Zero tearing, zero flicker, silky 1-line macOS trackpad momentum scrolling.
- **Works in Any Terminal (No Rex Required)** — Runs standalone on macOS & Linux in **Ghostty, Kitty, WezTerm, iTerm2, Alacritty, Terminal.app, tmux, and Zellij**. Inline images & sender avatars render via Kitty Graphics Protocol where supported and automatically fall back to crisp colored half-blocks (`▀`) everywhere else. Pop-out tabs (`p`) and floating panes (`f`) adapt natively to **tmux**, **Zellij**, **Kitty**, **WezTerm**, and **Rex**.
- **Sender Avatars, Inline Images & Custom Workspace Emojis** — Renders user & bot/app profile icons, photos, screenshots, and custom emojis inline with automatic viewport clipping, fullscreen zoom (`v`), drag-and-drop file upload, and `Ctrl+V` clipboard screenshot paste (macOS & Linux Wayland/X11).
- **Vim Ergonomics + Full Mouse Support** — Unified agnostic **Unreads feed** (channels, DMs & unread threads together), live online presence (`●`/`○`), on-demand `/` fuzzy sidebar filter, inline `@user` / `#channel` / `:emoji:` autocomplete, native macOS/Linux desktop notifications, **drag-to-select copy** + Vim yank (`y`/`Y`), Back/Forward history (`b`/`B`), interactive **Settings screen** (`,` / `S`), and safe **iCloud Drive / Google Drive** SQLite snapshot sync (`slack-rex cloud`).
- **Optional Rex Superpowers** — When running inside Rex, automatically enables live unread/mention session pills (**OSC 7501**), session auto-resume (**OSC 7577**), and global Command Palette triage/reply (`Alt+Cmd+L` / `Alt+Cmd+S`).
- **Built for AI Coding Agents** — Persistent local daemon with a pure-Go **SQLite WAL + FTS5** cache and Unix-socket RPC (`<10ms` CLI queries). Claude Code, Codex, or Antigravity can summarize your inbox (`slack-rex digest --json`) and stage drafts (`slack-rex draft set --source agent`) that show up in the TUI for one-keypress human approval — agents never send messages behind your back.

---

## 30-Second Quickstart

### 1. Install

**One-line installer (macOS & Linux, SHA-256 verified):**
```sh
curl -fsSL https://raw.githubusercontent.com/kvkenyon/slack-rex/main/install.sh | sh
```

**Homebrew (macOS & Linux):**
```sh
brew tap kvkenyon/slack-rex https://github.com/kvkenyon/slack-rex
brew install slack-rex
```

**Or with Go:**
```sh
go install github.com/kvkenyon/slack-rex/cmd/slack-rex@latest
```

### 2. Authenticate (Zero Admin Approval)

**Option A — One-command import from Slack Desktop (macOS):**
```sh
slack-rex auth --desktop
```
Reads your active signed-in Slack workspaces from Slack Desktop and stores the session credentials securely in macOS Keychain. You can quit Electron Slack right after.

**Option B — From your browser (any workspace / OS):**  
Open `https://app.slack.com` → DevTools → Network → right-click any `/api/` request → **Copy as cURL**, then run:
```sh
slack-rex auth --curl
```
*(Run again for additional workspaces.)*

### 3. Install Background Daemon & Launch (Any Terminal)

```sh
# Install OS-managed daemon (launchd on macOS / systemd --user on Linux)
# Pass --auto-update to automatically install new GitHub Releases & restart
slack-rex service install --auto-update

# Launch directly in Ghostty, Kitty, WezTerm, Alacritty, iTerm2, tmux, or Zellij!
slack-rex
```

*(Launching `slack-rex` also auto-starts the background daemon if you skip `service install`.)*

### 4. Optional: Rex Integration

If you use [Rex](https://www.superlogical.com/rex), install the Lua plugin for global shortcuts (`Alt+Cmd+L` Open Slack Session, `Alt+Cmd+S` Quick Inbox Reply) and OSC 7501/7577 integration:

```sh
slack-rex rex-install
```

Add the printed snippet to `~/.config/rex/init.lua` and run `rex config reload`:

```lua
local slack = require("slack")
slack.setup({ bin = "/usr/local/bin/slack-rex" })
rex.set("resume.trust.slack_rex", {
  command = { "/usr/local/bin/slack-rex", "tui" },
  flags = {
    ["--team"]    = { "keep", values = 1 },
    ["--channel"] = { "keep", values = 1 },
    ["--thread"]  = { "keep", values = 1 },
  },
})
```

### Live Updates & Cloud Sync

```sh
slack-rex update --check        # Check for a newer GitHub Release
slack-rex update                # Verify SHA-256, atomically swap binary, and restart daemon
slack-rex cloud setup --icloud  # Safe WAL-free VACUUM INTO snapshots (also --gdrive or --dir)
slack-rex service status        # Check launchd / systemd daemon status
```

Open TUI sessions automatically reconnect when the daemon restarts (press `U` inside the TUI to update on demand, or `,` / `S` to open Settings).

---

## Keyboard & Mouse Controls

| Input | Action |
|---|---|
| **Mouse** | Click sidebar/messages (`2×` click = thread), drag text to **copy on select**, wheel scrolls pane under pointer |
| `u` | Toggle sidebar: **Unreads Only** ↔ **All Channels & DMs** |
| `Ctrl+K` | Quick Switcher across all workspaces, channels & DMs |
| `j` / `k` / `h` / `l` | Navigate messages & panes (`g` top, `G` bottom, `h`/`l` between sidebar, timeline & thread) |
| `b` / `B` (`Alt+←`/`→`) | Navigate **Back** / **Forward** across channel & search history |
| `y` / `Y` | **Yank (copy)** message text (`y`) or link/quote (`Y`) via OSC 52 + clipboard |
| `i` / `a` | Focus message composer (`Enter` send, `Alt+Enter` newline, `Esc` cancel, inline `@`/`#`/`:` autocomplete) |
| `Tab` / `↑` / `↓` | Navigate & insert inline `@user`, `#channel`, `:emoji:` autocomplete suggestions |
| `Ctrl+E` | Compose long message in `$EDITOR` |
| `t` / `Enter` | Open thread drawer for selected message (`Esc` closes) |
| `+` / `Alt+E` | Visual emoji picker (standard Unicode + custom workspace emojis!) |
| `v` / `o` | Fullscreen image zoom (`v`) · Open link, Huddle, or file (`o`) |
| `Ctrl+V` / `V` | Paste screenshot directly from clipboard (macOS & Linux Wayland/X11) |
| Drag & Drop / `Ctrl+U` | Drop any screenshot or file onto the pane to attach & upload |
| `m` / `M` | Mark channel read (`m`) · Mute / unmute channel synced to Slack (`M`) |
| `e` / `d` | Edit or delete selected message |
| `/` | Telescope **Search** (Hybrid FTS5 + Semantic vectors + Slack Remote; `in:#chan`, `from:@user`, `is:thread`, `has:file`) |
| `A` / `Ctrl+A` | **Agent Handoff** — open interactive Claude / Codex / Agy / OpenCode in a split pane with full thread context + live draft-back |
| `T` | **Priority Triage Queue** — Superhuman/Linear ranked review (`P0`–`P3`): `e`/`Space` done, `r` reply, `1`/`2`/`3` ack, `E` sweep bots |
| `Z` | **Zen / Focus Mode** — pause desktop notifications & Rex pills with a timer (`30m`/`1h`/`2h`/`tomorrow`/`indefinite`) + end-of-session Triage |
| `p` / `f` | Pop out active channel/thread to a **Tab** (`p`) or **Floating Pane** (`f`) in Rex, tmux, Zellij, Kitty, or WezTerm |
| `,` / `S` | Open interactive **Settings** screen (notifications, copy-on-select, auto-update, cloud sync, daemon) |
| `[` / `w` / `r` / `U` | Toggle sidebar (`[`) · Cycle workspace (`w`) · Refresh (`r`) · Live update (`U`) |
| `?` / `q` | Help modal (`?`) · Quit with confirmation dialog (`q`) |

### Global Rex Shortcuts (from *any* Rex pane)

| Shortcut | Action |
|---|---|
| `Alt+Cmd+L` | **Open Slack Session** — jump to your dedicated `Slack` session in Rex (or create it if closed) |
| `Alt+Cmd+S` | **Triage & Quick Reply** — pick an unread DM/mention in `rex.ui.pick`, reply immediately in `rex.ui.input` |
| `Alt+Cmd+K` | **Floating Slack** — summon/toggle a floating Slack overlay pane |
| `Alt+Cmd+O` | **Quick Jump** — pick any channel/DM and pop it out as a focused pane |
| `Alt+Cmd+M` | **Send Message** — pick any channel/DM and send from the Command Palette |

---

## AI Integration (MCP Server, Agent Skill & In-TUI Copilot)

### 1. Built-in MCP Server (`slack-rex mcp`)

Connect **Claude Code, Antigravity, Codex, Cursor, or Claude Desktop** directly to your local `slack-rex` daemon — zero Slack OAuth app needed, `<10ms` local hybrid/semantic search, and **safe draft-by-default** (`slack_send` is disabled unless you explicitly pass `--allow-send`):

```json
{
  "mcpServers": {
    "slack-rex": {
      "command": "slack-rex",
      "args": ["mcp"]
    }
  }
}
```

Exposed MCP tools: `slack_status`, `slack_inbox`, `slack_digest`, `slack_channels`, `slack_read`, `slack_search` (`hybrid`/`local`/`semantic`/`remote`), `slack_stage_draft`, `slack_list_drafts`, `slack_mark_read`, `slack_react` (plus opt-in `slack_send` with `--allow-send`), and resources `slack://inbox` and `slack://drafts`.

### 2. Agent Skill (`SKILL.md`)

Drop [skills/slack-rex/SKILL.md](skills/slack-rex/SKILL.md) into `~/.agents/skills/slack-rex/` (or run `slack-rex` CLI directly with `--json`):

```sh
slack-rex status                         # Daemon health, workspaces, unread & mention counts
slack-rex inbox --json                   # Ranked unread mentions, DMs, threads, drafts, and channels
slack-rex digest --json                  # Structured unread summary with recent message context
slack-rex search --mode hybrid "deploy"  # Hybrid FTS5 + Semantic vector search (or local/semantic/remote)
slack-rex draft set "#general" --source agent "Draft reply for human review"
slack-rex watch                          # Headless OSC 7501 watcher (zero UI, pure Rex badges)
```

### 3. Native Agent Handoff (`A` / `Ctrl+A` — Split Pane + Live Draft-Back)

Instead of a blind, slow chatbot wrapper inside Slack, press **`A`** (or **`Ctrl+A`**) on any message or thread to hand it off directly to a **real interactive coding agent** (`claude`, `codex`, `agy`, or `opencode`) in a side-by-side split pane (**Rex**, **tmux**, **Zellij**, **Kitty**, **WezTerm**, or inline subshell on bare terminals):

- **Grounded context brief:** Automatically hydrates the full thread, marks the selected message, extracts referenced URLs (GitHub PRs, Linear issues, Sentry links), includes a small sample of your own Slack voice, and gives the agent exact `slack-rex draft` / `slack-rex search` commands.
- **Full codebase & tool access:** Because it launches your real agent in your workspace directory (e.g. `~/dev`), it can inspect repos, check git/PRs/logs, search other Slack channels, and stream live while you steer it.
- **Live draft-back:** When the agent stages a reply with `slack-rex draft`, it **pops directly into your Slack composer** (`🤖 Agent draft`) for 1-click review and Enter — never sent without your approval.

Pick your preferred CLI (`auto` / `claude` / `codex` / `agy` / `opencode`) anytime in **Settings (`,`) → Agent Handoff CLI (A)** (or set `agent_command` / `agent_work_dir` in `config.json`).

---

## Architecture

```text
┌────────────────────────────────────────────────────────────────────┐
│  Rex / Ghostty / Kitty (DEC 2026 · Kitty Graphics · OSC 7501/7577) │
│                                                                    │
│  ┌──────────────────────────┐  ┌────────────────────────────────┐  │
│  │  slack-rex tui           │  │  ~/.config/rex/slack.lua       │  │
│  │  Bubble Tea v2 + UV      │  │  Global Command Palette triage │  │
│  │  Clipped Kitty Images    │  │  Floating / Tab pop-outs       │  │
│  └────────────┬─────────────┘  └───────────────┬────────────────┘  │
└───────────────┼────────────────────────────────┼───────────────────┘
                │ Unix Socket JSON-RPC + live push│
                ▼                                ▼
┌────────────────────────────────────────────────────────────────────┐
│  slack-rex daemon (persistent background process)                  │
│  • Multi-workspace WebSocket streams + REST client (xoxc + xoxd)   │
│  • Pure-Go SQLite WAL + FTS5 cache (modernc.org/sqlite, no CGo)    │
│  • Debounced conversations.mark, prefs sync, file/emoji cache      │
│  • Credentials read strictly from macOS Keychain                   │
└────────────────────────────────────────────────────────────────────┘
```

---

## Security & Privacy

- **Local-only credentials:** Your `xoxc-` token and `d=xoxd-` cookie are stored in **macOS Keychain** (`security -i` via stdin, never argv) and never silently downgraded to plaintext files. Custom `SLACK_REX_HOME` profiles use isolated Keychain service names unless `SLACK_REX_NO_KEYCHAIN=1` is explicitly set.
- **Daemon-enforced agent safety:** The daemon exposes a restricted `agent.sock` (read-only + draft staging) used by `slack-rex mcp` by default; direct send/react/upload/config RPCs require explicit `--allow-send` or the TUI/CLI `daemon.sock`.
- **Semantic search privacy:** `auto` semantic search only uses local **Ollama**. Cloud embedding providers (`openai`, `gemini`) never activate automatically from environment variables — they require explicit selection in Settings/config.
- **Cloud snapshot sync:** Credentials stay in Keychain and are never synced, **but `cache-snapshot.db` stores cached Slack messages, DMs, and drafts in plaintext** in your chosen iCloud/Google Drive/custom folder.
- **Signed updates:** `slack-rex update` verifies SHA-256 checksums and supports pinned Ed25519 signature verification (`checksums.txt.sig`) when built with `RELEASE_PUBLIC_KEY`.
- **Direct connection:** `slack-rex` talks directly to `slack.com` over HTTPS/WSS — zero proxy servers, zero telemetry, zero analytics.
- **No CGo required:** Compiles to a single static Go binary (`modernc.org/sqlite`).

## Contributing

Issues, PRs, and terminal compatibility reports are very welcome! Please target the **`develop`** branch for all pull requests — see [CONTRIBUTING.md](CONTRIBUTING.md) for the full guide.

```sh
gofmt -w . && go vet ./... && go test -race -count=1 ./...
```

## License

[MIT](LICENSE)
