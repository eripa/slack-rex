# slack-rex

> **Never open Electron Slack again.**  
> A fast, single-binary, multi-workspace Slack client & AI-agent bridge built natively for **[Rex](https://www.superlogical.com/rex)** (and works in Ghostty, Kitty, and any modern terminal).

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
- **Real Inline Images & Custom Workspace Emojis** — Renders Slack photos, screenshots, and custom workspace emojis inline using **Kitty Graphics Protocol virtual placements (`U=1`)** with automatic viewport clipping, fullscreen zoom (`v`), drag-and-drop file upload, and `Ctrl+V` macOS clipboard screenshot paste.
- **Faithful Slack Rendering** — Full Slack Block Kit (`header`, `section`, `rich_text`, `context`, `actions`, `image`), colored GitHub/Linear/Sentry attachment cards, Linear/Notion smart-link pills (`attachment_mention`), clickable **OSC 8** hyperlinks, visual emoji picker (`+` / `Alt+E`), and channel muting (`M`, synced back to Slack).
- **Unreads-First Sidebar + Full Mouse Support** — Opens directly to your unread mentions, DMs, drafts, and channels (`u` toggles All). Click channels, messages, thread hints, tabs, emojis, or composer; double-click any message to open its thread; wheel-scroll any pane under the pointer.
- **Native Rex Superpowers** — Live unread/mention badges via **OSC 7501**, automatic tab restoration via **OSC 7577**, pop-out any channel or thread into its own Rex tab (`p`) or floating overlay (`f`), and global Command Palette triage/reply (`Alt+Cmd+S`) from *any* Rex pane without switching context.
- **Built for AI Coding Agents** — Persistent local daemon with a pure-Go **SQLite WAL + FTS5** cache and Unix-socket RPC (`<10ms` CLI queries). Claude Code, Codex, or Antigravity can summarize your inbox (`slack-rex digest --json`) and stage drafts (`slack-rex draft set --source agent`) that show up in the TUI for one-keypress human approval — agents never send messages behind your back.

---

## 30-Second Quickstart

### 1. Install

```sh
go install github.com/kvkenyon/slack-rex/cmd/slack-rex@latest
```

Or build from source:

```sh
git clone https://github.com/kvkenyon/slack-rex.git
cd slack-rex
go build -o /usr/local/bin/slack-rex ./cmd/slack-rex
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

### 3. Install Rex Integration *(optional — works standalone in Ghostty/Kitty too!)*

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

### 4. Install Background Daemon & Launch

```sh
# Install OS-managed daemon (launchd on macOS / systemd --user on Linux)
# Pass --auto-update to automatically install new GitHub Releases & restart
slack-rex service install --auto-update

# Launch inside Rex
rex new slack -- slack-rex

# Or directly in Ghostty / Kitty / any modern terminal
slack-rex
```

### Live Updates

```sh
slack-rex update --check    # Check for a newer GitHub Release
slack-rex update            # Verify SHA-256, atomically swap binary, and restart daemon
slack-rex service status    # Check launchd / systemd daemon status
```

Open TUI sessions automatically reconnect when the daemon restarts (and you can press `U` inside the TUI to update on demand).

---

## Keyboard & Mouse Controls

| Input | Action |
|---|---|
| **Mouse** | Click sidebar tabs/channels, messages (`2×` click opens thread), composer, emojis; wheel scrolls pane under pointer |
| `u` | Toggle sidebar: **Unreads Only** ↔ **All Channels & DMs** |
| `Ctrl+K` | Quick Switcher across all workspaces, channels & DMs |
| `j` / `k` / `↑` / `↓` | Move cursor through channels or messages (`g` top, `G` bottom) |
| `i` / `a` | Focus message composer (`Enter` send, `Alt+Enter` newline, `Esc` cancel) |
| `Tab` | Autocomplete `@user`, `#channel`, `:emoji:` in composer (or cycle panes) |
| `Ctrl+E` | Compose long message in `$EDITOR` |
| `t` / `Enter` | Open thread drawer for selected message (`Esc` closes) |
| `+` / `Alt+E` | Visual emoji picker (standard Unicode + custom workspace emojis!) |
| `v` / `o` | Fullscreen Kitty image zoom (`v`) · Open link, Huddle, or file via `rex open` (`o`) |
| `Ctrl+V` / `V` | Paste screenshot directly from macOS clipboard and upload |
| Drag & Drop / `A` | Drop any screenshot or file onto the pane to attach & upload |
| `m` / `M` | Mark channel read (`m`) · Mute / unmute channel synced to Slack (`M`) |
| `e` / `d` | Edit or delete selected message |
| `/` | Search local SQLite FTS5 cache (`Ctrl+R` toggles Slack remote search) |
| `p` / `f` | Pop out active channel/thread to a Rex **Tab** (`p`) or **Floating Pane** (`f`) |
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

## CLI & AI Agent Hooks

`slack-rex` runs a single lightweight background daemon (`slack-rex daemon`) with a pure-Go SQLite FTS5 cache and Unix-socket JSON-RPC server. Both the TUI and CLI talk to the daemon in `<10ms`:

```sh
slack-rex status                         # Daemon health, workspaces, unread & mention counts
slack-rex inbox --json                   # Ranked unread mentions, DMs, drafts, and channels
slack-rex digest --json                  # Structured unread summary with recent message context
slack-rex search "deployment"            # Instant local SQLite FTS5 search (--remote for Slack API)
slack-rex send "#engineering" "Shipped!" # Send a message (supports --thread <ts>)
slack-rex mute "#noisy-alerts"           # Mute / --unmute a channel (syncs to Slack prefs)
slack-rex draft set "#general" --source agent "Draft reply for review"
slack-rex watch                          # Headless OSC 7501 watcher (zero UI, pure Rex badges)
```

See [docs/agent-skill.md](docs/agent-skill.md) for a ready-to-drop agent skill so Claude Code, Codex, or Antigravity can summarize your Slack and stage reviewable drafts.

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

- **Local-only credentials:** Your `xoxc-` token and `d=xoxd-` cookie are stored in **macOS Keychain** (`security` framework) and never written to plaintext config files or logs.
- **Direct connection:** `slack-rex` talks directly to `slack.com` over HTTPS/WSS — zero proxy servers, zero telemetry, zero analytics.
- **No CGo required:** Compiles to a single static Go binary (`modernc.org/sqlite`).

## Contributing

Issues, PRs, and terminal compatibility reports are very welcome! Please target the **`develop`** branch for all pull requests — see [CONTRIBUTING.md](CONTRIBUTING.md) for the full guide.

```sh
gofmt -w . && go vet ./... && go test -race -count=1 ./...
```

## License

[MIT](LICENSE)
