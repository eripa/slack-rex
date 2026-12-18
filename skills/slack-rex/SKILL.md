---
name: slack-rex
description: Read, search (hybrid/semantic/remote), summarize, and stage draft Slack replies via the local slack-rex CLI or MCP server — zero Slack OAuth app required, human-in-the-loop safe by default. Use whenever the user asks to check Slack, catch up on unreads/mentions/threads, search past Slack conversations, or draft a Slack message or reply.
---

# slack-rex Agent Skill

Use `slack-rex` to inspect the user's Slack workspaces through the local SQLite + Hybrid/Semantic daemon (`<10ms` latency, multi-workspace, no admin OAuth app required).

## Golden Safety Rule (Human-in-the-Loop)

- **NEVER call `slack-rex send` or `slack-rex reply` unless the user explicitly says "send it" / "post this to Slack right now".**
- **Default to staging a draft** with `slack-rex draft set --source agent ...` (or MCP tool `slack_stage_draft`). The draft appears immediately inside the user's `slack-rex` TUI composer with an `🤖 Agent draft — review & press Enter to send` banner and an `✎` badge in their Unreads feed.

## Preferred Access Paths

1. **MCP Server (if configured):** Use `slack_inbox`, `slack_digest`, `slack_search`, `slack_read`, `slack_channels`, `slack_stage_draft`, `slack_list_drafts`, `slack_mark_read`, `slack_react`.
   - To register in any MCP host (Claude Code, Antigravity, Cursor, Codex, Claude Desktop):
     ```json
     {
       "mcpServers": {
         "slack-rex": { "command": "slack-rex", "args": ["mcp"] }
       }
     }
     ```
2. **CLI (always available when `slack-rex` is installed):** Pass `--json` on read/search commands for structured parsing.

## Common CLI Playbook

```sh
# 1. Check daemon health & connected workspaces
slack-rex status --json

# 2. Prioritized unread inbox (mentions, DMs, unread threads, drafts, channels)
slack-rex inbox --json

# 3. Full unread digest with recent message context (best for catch-up briefings!)
slack-rex digest --json

# 4. Search Slack (hybrid FTS5 + semantic vectors; supports in:#chan from:@user is:thread has:file)
slack-rex search --mode hybrid --json "in:#engineering deploy rollback"
slack-rex search --mode semantic --json "how do we handle pre-enroll metering"
slack-rex search --mode remote --json "production incident"

# 5. Read a specific channel or thread
slack-rex read --json --limit 30 "#engineering"
slack-rex read --json --thread 1700001000.000100 "#engineering"

# 6. List cached channels & DMs
slack-rex channels --json

# 7. Stage a reply draft for human review inside the TUI (SAFE — does NOT send!)
slack-rex draft set --source agent "#engineering" "Looks good to me — I'll merge once CI finishes."
slack-rex draft set --source agent --thread 1700001000.000100 "#engineering" "Verified the fix locally, PR incoming."

# 8. List currently staged drafts
slack-rex drafts --json
```

## Response Guidelines

- When summarizing unreads or a thread, group by **Action Required (Mentions & DMs)**, **Active Threads**, and **FYI Channels**, citing `#channel`, `@author`, and relative timestamps.
- When staging a draft, show the user the exact channel/thread and drafted text, and tell them it is ready in their `slack-rex` composer to review & press `Enter`.
- Never echo raw `xoxc-` tokens or `xoxd-` cookies if encountered anywhere.
