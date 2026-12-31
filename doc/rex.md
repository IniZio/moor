# Boxes as rex hosts

[rex](https://www.superlogical.com/rex) is a terminal multiplexer that reaches other machines by name, as hosts. A Box is a fresh sandbox with a repository checked out, and moor gives each one the ssh name `<name>.moor`. A short Lua file for rex turns the first into the second. Every running Box then shows in rex as a host, with no `rex hosts add`. So `rex -S t2602 session ls` reaches it, and so does rex's own host picker. moor has no code for rex. The file uses two things moor already has, `moor boxes -json` and the ssh name.

## Set it up

1. Install moor and run `moor login`. It signs you in and writes the `*.moor` block into `~/.ssh/config`, which is how `ssh t2602.moor` finds the Box. If it says ssh was not set up, run `moor ssh-config` once you have fixed what it names.
2. Save the Lua below as `~/.config/rex/moor.lua` and add `require("moor")` to `~/.config/rex/init.lua`. Then run `rex config reload`.

```lua
local function say(msg) io.stderr:write("moor.lua: " .. msg .. "\n") end

local function running_boxes()
  local r, err = rex.exec({ "moor", "boxes", "-json" }, { timeout = 8 })
  if not (r and r.ok) then
    say("moor boxes failed, no Boxes declared: " .. (err or r.stderr):gsub("%s+$", ""))
    return {}
  end
  local ok, data = pcall(rex.json.decode, r.stdout)
  if not ok or type(data) ~= "table" then
    say("moor boxes -json printed something else, no Boxes declared")
    return {}
  end
  local running = {}
  for _, b in ipairs(data.boxes or {}) do
    if b.state == "running" and b.ssh then running[#running + 1] = b end
  end
  return running
end

for _, b in ipairs(running_boxes()) do
  rex.host{ label = b.name, endpoint = "ssh://" .. b.ssh }
end

rex.action{
  name = "moor_open_box",
  title = "moor: open a Box",
  args = { ssh = "string?" },
  run = function(ctx, args)
    local ssh = args.ssh
    if not ssh then
      local items = {}
      for _, b in ipairs(running_boxes()) do
        items[#items + 1] = { id = b.ssh, title = b.name, subtitle = b.title }
      end
      if #items == 0 then error("no running Box", 0) end
      ssh = rex.ui.pick{ title = "Open a Box", items = items }
      if not ssh then return end
    end
    local _, err = rex.session.new_window{
      layout = rex.layout.block{
        flavor = "com.superlogical.terminal.shell",
        options = { command = { "ssh", ssh } },
      },
    }
    if err then error(err, 0) end
  end,
}
```

`rex hosts list` now shows one row per running Box, labelled with the Box's name and with the address `ssh://<name>.moor`.

```
LABEL       ENDPOINTS              SOURCE
t2601       ssh://t2601.moor       moor.lua:22
t2601-base  ssh://t2601-base.moor  moor.lua:22
```

An asleep Box is left out. It cannot be entered until it runs again, so a host for it would only fail. It comes back at the first reload after it runs. A Box with no ssh name, such as one a person made on the Boxes page, is left out too.

## A new Box

rex reads its hosts only when the configuration loads. A Box that starts after that shows at the next `rex config reload`, and a Box that ended goes away at the same time. No timer does this for you.

## Getting rex into a Box

`rex -S t2602 ...` starts rex on the far side, so the Box needs a rex binary at `~/.local/bin/rex`. Copy the one you have:

```sh
ssh t2602.moor 'mkdir -p ~/.local/bin'
scp "$(command -v rex)" t2602.moor:.local/bin/rex
```

rex's own installer fails inside a Box unless the repository's allowed hosts include rex's download address.

## Open a Box from the picker

The file also adds the action `moor_open_box`. In the command palette, search for `moor`. It lists the running Boxes, each with the title of its task. It opens the one you choose in a new window. The window is a plain `ssh <name>.moor`, so it works in a Box that has no rex. `rex do -s SESSION moor_open_box ssh=t2602.moor` opens one without the picker.

## When moor is not there

If `moor` is not installed, not signed in, or prints something other than the Boxes, rex still starts. The file declares no host and writes one line to the server's log, which `rex server logs` shows:

```
moor.lua: moor boxes failed, no Boxes declared: moor: not signed in
```

## What was run

On 30 Dec 2026, against a live moor, from a private rex server with the file above:

- With four Boxes running, `rex hosts list` showed four hosts, the same names `moor boxes` printed as running.
- A task started after that. Its Box `t2607` showed as a host after `rex config reload`.
- `rex -S t2607 session ls` said rex was not in the Box. After the copy above, `rex -S t2607 new livecheck` made a session in the checkout and `session ls` listed it. The copy of 49 MB took 23 to 42 seconds.

With a stand-in `moor`, each failure in the section above left rex up with no hosts. The action's open step ran with a stand-in `ssh`.

The picker itself needs a rex app to show the list, and `rex do` cannot show it, so it was not run.

## Limits

- The file runs on the machine of the rex server. `moor` must be on that server's `PATH`, which a server started by a service may not have.
- Loading waits for `moor boxes` for up to 8 seconds, so a slow answer delays rex's start by that long.
- On rex 0.1.0-preview.23, `rex.log` lines from the configuration did not reach the server's log, so the file writes to standard error, which does.
- A Box without a rex binary is a host that fails when you use it. The open action does not need rex in the Box.
- A host's label is the Box's name. A host you added by hand with the same label hides the Box's host, and `rex hosts list --json` shows a warning.
