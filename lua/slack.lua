-- slack.lua — Native Rex integration for slack-rex
-- Install via `slack-rex rex-install`, then add `require("slack")` to ~/.config/rex/init.lua.

local M = {}

M.bin = "slack-rex"

local function exec_json(argv)
  local r, err = rex.exec(argv, { timeout = 15 })
  if r == nil then
    error("slack-rex failed to start: " .. tostring(err), 0)
  end
  if not r.ok then
    local msg = r.stderr ~= "" and r.stderr or r.stdout
    error("slack-rex error: " .. msg, 0)
  end
  if r.stdout == "" then
    return nil
  end
  local data, derr = rex.json.decode(r.stdout)
  if derr ~= nil then
    error("slack-rex invalid json: " .. tostring(derr), 0)
  end
  return data
end

local function open_full_tab(title)
  local _, err = rex.session.new_window{
    label = title or "Slack",
    layout = rex.layout.block{
      flavor = "com.superlogical.terminal.shell",
      label = title or "Slack",
      options = {
        command = { M.bin, "tui" },
        shell = "none",
      },
    },
  }
  if err ~= nil then error(err, 0) end
end

local function open_or_focus_session()
  local res = rex.call("session.list", {})
  if res and res.sessions then
    for _, s in ipairs(res.sessions) do
      local lbl = string.lower(s.label or "")
      if lbl == "slack" then
        rex.invoke("session.select", { session_id = s.session_id })
        return
      end
    end
  end

  local created, err = rex.call("session.create", {
    label = "Slack",
    initial_windows = {
      {
        window_label = "Slack",
        layout = rex.layout.block{
          flavor = "com.superlogical.terminal.shell",
          label = "Slack",
          options = {
            command = { M.bin, "tui" },
            shell = "none",
          },
        },
      },
    },
  })
  if err ~= nil or not created or not created.session_id then
    error("Failed to create Slack session: " .. tostring(err), 0)
  end
  rex.invoke("session.select", { session_id = created.session_id })
end

local function popout_tab(title, team_id, channel_id, thread_ts)
  local cmd = { M.bin, "tui", "--channel", channel_id }
  if team_id and team_id ~= "" then
    table.insert(cmd, "--team")
    table.insert(cmd, team_id)
  end
  if thread_ts and thread_ts ~= "" then
    table.insert(cmd, "--thread")
    table.insert(cmd, thread_ts)
  end
  local _, err = rex.session.new_window{
    label = title,
    layout = rex.layout.block{
      flavor = "com.superlogical.terminal.shell",
      label = title,
      options = {
        command = cmd,
        shell = "none",
      },
    },
  }
  if err ~= nil then error(err, 0) end
end

local function open_float(title, team_id, channel_id, thread_ts)
  local cmd = { M.bin, "tui" }
  if channel_id and channel_id ~= "" then
    table.insert(cmd, "--channel")
    table.insert(cmd, channel_id)
  end
  if team_id and team_id ~= "" then
    table.insert(cmd, "--team")
    table.insert(cmd, team_id)
  end
  if thread_ts and thread_ts ~= "" then
    table.insert(cmd, "--thread")
    table.insert(cmd, thread_ts)
  end
  local _, err = rex.session.new_layer{
    bounds = { 0.12, 0.08, 0.76, 0.84 },
    focus = true,
    layout = rex.layout.block{
      flavor = "com.superlogical.terminal.shell",
      label = title or "Slack",
      options = {
        command = cmd,
        shell = "none",
      },
    },
  }
  if err ~= nil then error(err, 0) end
end

local function icon_for_kind(kind, priority)
  if priority == "mention" then return "star" end
  if priority == "draft" then return "document" end
  if kind == "dm" or kind == "mpim" then return "person" end
  return "tag"
end

local function run_send_flow()
  local chans = exec_json({ M.bin, "channels", "--json" }) or {}
  local by_id = {}
  local items = {}
  for _, c in ipairs(chans) do
    local key = c.team_id .. "|" .. c.id
    by_id[key] = c
    table.insert(items, {
      id = key,
      title = c.display_name or c.name or c.id,
      subtitle = c.topic ~= "" and c.topic or c.team_name,
      detail = c.unread_count > 0 and (tostring(c.unread_count) .. " unread") or nil,
      icon = icon_for_kind(c.kind, nil),
    })
  end
  local chosen = rex.ui.pick{
    title = "Slack: Choose Channel or DM",
    placeholder = "Search channels and people…",
    items = items,
  }
  if chosen == nil then return end
  local c = by_id[chosen]

  local text = rex.ui.input{
    title = "Message " .. (c.display_name or c.id),
    placeholder = "Type message… (or /open, /float)",
    confirm = "Send",
  }
  if text == nil or text == "" then return end
  if text == "/open" then
    popout_tab(c.display_name or c.id, c.team_id, c.id, nil)
    return
  elseif text == "/float" then
    open_float(c.display_name or c.id, c.team_id, c.id, nil)
    return
  end
  local r, err = rex.exec({ M.bin, "send", "--team", c.team_id, c.id, text }, { timeout = 15 })
  if r == nil or not r.ok then
    error("Failed to send Slack message: " .. tostring(err or (r and r.stderr)), 0)
  end
end

-- 0. Open (or focus existing) dedicated full-screen Slack session in Rex
rex.action{
  name = "slack_open",
  title = "Slack: Open Session",
  category = "Slack",
  keywords = "slack open session full switch focus launch",
  run = function(ctx, args)
    open_or_focus_session()
  end,
}

-- 0b. Open full Slack TUI as a tab in the current Rex session
rex.action{
  name = "slack_tab",
  title = "Slack: Open Tab",
  category = "Slack",
  keywords = "slack open tab window full tui",
  run = function(ctx, args)
    open_full_tab("Slack")
  end,
}

-- 1. Global Inbox Quick-Triage & Quick-Reply (from any pane on Mac or iOS)
rex.action{
  name = "slack_inbox",
  title = "Slack: Inbox & Quick Reply…",
  category = "Slack",
  keywords = "slack inbox unread dm mention reply triage",
  run = function(ctx, args)
    local inbox = exec_json({ M.bin, "inbox", "--json" }) or {}
    if #inbox == 0 then
      local open_anyway = rex.ui.pick{
        title = "Slack — Inbox Zero",
        placeholder = "No unread mentions or DMs",
        items = {
          { id = "float", title = "Open Slack overlay", icon = "terminal" },
          { id = "send", title = "Send a message to any channel/DM…", icon = "person" },
        },
      }
      if open_anyway == "float" then
        open_float("Slack", nil, nil, nil)
      elseif open_anyway == "send" then
        run_send_flow()
      end
      return
    end

    local by_id = {}
    local items = {}
    for _, it in ipairs(inbox) do
      local key = it.team_id .. "|" .. it.channel_id
      by_id[key] = it
      local detail = ""
      if it.mention_count and it.mention_count > 0 then
        detail = "@" .. tostring(it.mention_count)
      elseif it.draft_text and it.draft_text ~= "" then
        detail = "DRAFT"
      elseif it.unread_count and it.unread_count > 0 then
        detail = tostring(it.unread_count) .. " unread"
      end
      local subtitle = it.preview or ""
      if it.author and it.author ~= "" and it.kind ~= "dm" then
        subtitle = it.author .. ": " .. subtitle
      end
      if it.draft_text and it.draft_text ~= "" then
        subtitle = "[Draft] " .. it.draft_text
      end
      table.insert(items, {
        id = key,
        title = it.channel_name,
        subtitle = subtitle,
        detail = detail,
        icon = icon_for_kind(it.kind, it.priority),
      })
    end

    local chosen = rex.ui.pick{
      title = "Slack Inbox",
      placeholder = "Filter unread DMs, mentions & drafts…",
      items = items,
    }
    if chosen == nil then return end

    local it = by_id[chosen]
    local reply = rex.ui.input{
      title = "Reply to " .. it.channel_name,
      placeholder = "Message… (or /open, /float, /read, /react thumbsup)",
      value = it.draft_text or "",
      confirm = "Send",
    }
    if reply == nil or reply == "" then return end

    if reply == "/open" then
      popout_tab(it.channel_name, it.team_id, it.channel_id, it.thread_ts)
      return
    elseif reply == "/float" then
      open_float(it.channel_name, it.team_id, it.channel_id, it.thread_ts)
      return
    elseif reply == "/read" then
      rex.exec({ M.bin, "mark-read", "--team", it.team_id, it.channel_id }, { timeout = 10 })
      return
    elseif reply:sub(1, 7) == "/react " then
      local emoji = reply:sub(8)
      if it.latest_ts and it.latest_ts ~= "" then
        rex.exec({ M.bin, "react", "--team", it.team_id, it.channel_id, it.latest_ts, emoji }, { timeout = 10 })
      end
      return
    end

    local cmd = { M.bin, "send", "--team", it.team_id }
    if it.thread_ts and it.thread_ts ~= "" then
      table.insert(cmd, "--thread")
      table.insert(cmd, it.thread_ts)
    end
    table.insert(cmd, it.channel_id)
    table.insert(cmd, reply)
    local r, err = rex.exec(cmd, { timeout = 15 })
    if r == nil or not r.ok then
      error("Failed to send Slack reply: " .. tostring(err or (r and r.stderr)), 0)
    end
  end,
}

-- 2. Send a message to any channel or DM without leaving your current pane
rex.action{
  name = "slack_send",
  title = "Slack: Send Message…",
  category = "Slack",
  keywords = "slack send message dm channel",
  run = function(ctx, args)
    run_send_flow()
  end,
}

-- 3. Open Slack TUI as a floating overlay in the current window
rex.action{
  name = "slack_toggle",
  title = "Slack: Open Floating Overlay",
  category = "Slack",
  keywords = "slack overlay float popup tui",
  run = function(ctx, args)
    open_float("Slack", nil, nil, nil)
  end,
}

-- 4. Pop out a specific channel or DM into its own native Rex tab
rex.action{
  name = "slack_popout",
  title = "Slack: Pop Out Channel Tab…",
  category = "Slack",
  keywords = "slack popout tab window channel dm",
  run = function(ctx, args)
    local chans = exec_json({ M.bin, "channels", "--json" }) or {}
    local by_id = {}
    local items = {}
    for _, c in ipairs(chans) do
      local key = c.team_id .. "|" .. c.id
      by_id[key] = c
      table.insert(items, {
        id = key,
        title = c.display_name or c.name or c.id,
        subtitle = c.team_name,
        icon = icon_for_kind(c.kind, nil),
      })
    end
    local chosen = rex.ui.pick{
      title = "Slack: Pop Out to Rex Tab",
      placeholder = "Pick channel or DM…",
      items = items,
    }
    if chosen == nil then return end
    local c = by_id[chosen]
    popout_tab(c.display_name or c.id, c.team_id, c.id, nil)
  end,
}

-- 5. Review and approve/send agent-staged drafts
rex.action{
  name = "slack_drafts",
  title = "Slack: Review Staged Drafts…",
  category = "Slack",
  keywords = "slack draft agent review approve send",
  run = function(ctx, args)
    local drafts = exec_json({ M.bin, "drafts", "--json" }) or {}
    if #drafts == 0 then return end
    local by_id = {}
    local items = {}
    for _, d in ipairs(drafts) do
      local key = tostring(d.id)
      by_id[key] = d
      table.insert(items, {
        id = key,
        title = d.channel_id .. (d.thread_ts ~= "" and (" (thread " .. d.thread_ts .. ")") or ""),
        subtitle = d.text,
        detail = d.source,
        icon = "document",
      })
    end
    local chosen = rex.ui.pick{
      title = "Slack Staged Drafts",
      placeholder = "Pick a draft to edit & send…",
      items = items,
    }
    if chosen == nil then return end
    local d = by_id[chosen]
    local edited = rex.ui.input{
      title = "Review Draft (" .. d.channel_id .. ")",
      value = d.text,
      placeholder = "Edit message or type /discard",
      confirm = "Send Draft",
    }
    if edited == nil or edited == "" then return end
    if edited == "/discard" then
      rex.exec({ M.bin, "draft", "--delete", "--team", d.team_id, "--thread", d.thread_ts, d.channel_id }, { timeout = 10 })
      return
    end
    local cmd = { M.bin, "send", "--team", d.team_id }
    if d.thread_ts and d.thread_ts ~= "" then
      table.insert(cmd, "--thread")
      table.insert(cmd, d.thread_ts)
    end
    table.insert(cmd, d.channel_id)
    table.insert(cmd, edited)
    rex.exec(cmd, { timeout = 15 })
  end,
}

-- 6. Toggle Zen / Focus Mode from any Rex pane
rex.action{
  name = "slack_zen",
  title = "Slack: Zen / Focus Mode…",
  category = "Slack",
  keywords = "slack zen focus snooze dnd pause mute notifications",
  run = function(ctx, args)
    local chosen = rex.ui.pick{
      title = "Slack Zen / Focus Mode",
      placeholder = "Pause notifications & Rex unread pills…",
      items = {
        { id = "30m", title = "30 minutes", subtitle = "Short focus sprint", icon = "clock" },
        { id = "1h", title = "1 hour", subtitle = "Deep work block", icon = "clock" },
        { id = "2h", title = "2 hours", subtitle = "Extended focus session", icon = "clock" },
        { id = "tomorrow", title = "Until tomorrow 9:00 AM", subtitle = "Done with Slack for the day", icon = "clock" },
        { id = "on", title = "Indefinite", subtitle = "Pause until you turn Zen off", icon = "clock" },
        { id = "off", title = "End Zen & Open Priority Triage", subtitle = "Resume notifications and review missed items", icon = "star" },
      },
    }
    if chosen == nil then return end
    rex.exec({ M.bin, "zen", chosen }, { timeout = 10 })
    if chosen == "off" then
      rex.exec({ M.bin, "jump", "--triage" }, { timeout = 10 })
    end
  end,
}

-- 7. Open Priority Triage Queue directly in Slack
rex.action{
  name = "slack_triage",
  title = "Slack: Priority Triage Queue",
  category = "Slack",
  keywords = "slack triage missed priority catchup review inbox",
  run = function(ctx, args)
    open_or_focus_session()
    rex.exec({ M.bin, "jump", "--triage", "--no-focus" }, { timeout = 10 })
  end,
}

-- Optional Slack key mode + default shortcuts (override in init.lua if desired)
function M.setup(opts)
  opts = opts or {}
  if opts.bin then M.bin = opts.bin end

  if opts.bindings ~= false then
    rex.bind(opts.open_key or "alt+cmd+l", "slack_open")
    rex.bind(opts.inbox_key or "alt+cmd+s", "slack_inbox")
    rex.bind(opts.send_key or "alt+cmd+m", "slack_send")
    rex.bind(opts.toggle_key or "alt+cmd+k", "slack_toggle")
    rex.bind(opts.popout_key or "alt+cmd+o", "slack_popout")
  end

  rex.mode("slack")
  rex.bind("slack/l", "slack_open")
  rex.bind("slack/t", "slack_tab")
  rex.bind("slack/i", "slack_inbox")
  rex.bind("slack/r", "slack_triage")
  rex.bind("slack/z", "slack_zen")
  rex.bind("slack/m", "slack_send")
  rex.bind("slack/k", "slack_toggle")
  rex.bind("slack/o", "slack_popout")
  rex.bind("slack/d", "slack_drafts")
  rex.bind("slack/escape", "client.mode.exit")
end

return M
