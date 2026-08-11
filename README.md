# vsmonitor

A single-purpose Discord bot that reports the status of Vintage Story servers.

Add servers with a chat command and it keeps an embed per server permanently up
to date, posting an alert when one changes state. Single static binary, no
runtime to install.

## Why two signals

Vintage Story has no direct query protocol — no A2S, no HTTP status endpoint. The
only published source of server data is the public master server list, which a
server appears on by setting `AdvertiseServer: true` in `serverconfig.json`.

Monitoring that list alone is ambiguous: a server missing from it might be off,
or might be running perfectly while failing to advertise. Those look identical
but need completely different fixes.

vsmonitor checks both the master server listing *and* whether the game port
accepts a TCP connection, so it can tell you which:

| Advertised | Port open | State | Meaning |
|---|---|---|---|
| yes | yes | `up` | Healthy |
| no | yes | `not_advertising` | Running, but nobody can find it in the public list. Check `AdvertiseServer` and `ServerName`. |
| yes | no | `stale_listing` | Just went down; the master server has not expired the entry yet. |
| no | no | `down` | Off. |
| — | — | `unknown` | The master server itself is unreachable, and neither is the game port. |

Player counts, version, mod count, and the password/whitelist flags come from the
listing, so they are only available while the server is advertised. The embed says
so explicitly rather than showing a misleading `0/0`.

## Quick start

```powershell
copy config.example.json config.json
notepad config.json          # set discord_token
.\vsmonitor.exe
```

Then add servers from Discord — no config editing and no restart:

```
/vs add host:198.73.57.187 port:27504
/vs add host:vs.example.com name:Client Server
/vs list
/vs remove host:198.73.57.187 port:27504
```

## Chat commands

| Command | What it does |
|---|---|
| `/vs add host:<addr> [port:] [name:] [master_server_url:]` | Monitors a server in the current channel and posts its status message |
| `/vs remove host:<addr> [port:]` | Stops monitoring it and deletes its status message |
| `/vs list` | Lists the servers monitored in this channel, with their current state |

Details worth knowing:

- **`port` defaults to 42420**, and `host` accepts `host:port` pasted straight
  from a connect string, so `/vs add host:198.73.57.187:27504` works.
- **Servers are per channel.** Adding, removing and listing all apply to the
  channel the command was run in, and the same server can be tracked from more
  than one channel.
- **Replies are ephemeral** — only the person running the command sees them, so
  the channel stays clean.
- **Restricted to members with Manage Server.** Otherwise anyone could point the
  bot at arbitrary hosts and ports.
- **A newly added server is checked immediately**, so its status message appears
  at once instead of at the next poll.

Monitored servers live in `servers.json`, which also holds each one's message id
and last state. It is written atomically, so an interrupted write cannot corrupt
it.

## Diagnosing without Discord

`-check` runs one check, prints the result, and exits. No token or channel needed,
so it works before anything is configured and is the fastest way to answer
"is the server actually up?":

```powershell
.\vsmonitor.exe -check -host 198.73.57.187 -port 27504
```

```
198.73.57.187:27504
  state:      up (Online)
  advertised: true
  port open:  true (98ms)
  name:       mants PVE VS Serv
  players:    3 / 8
  version:    1.22.6
  password:   true
  whitelist:  false
  mods:       118
```

Exit code is `0` when players can connect and `2` otherwise, so it drops straight
into a scheduled task or health check.

## Discord setup

1. Create an application at <https://discord.com/developers/applications>, add a
   Bot, and copy the token.
2. Start vsmonitor. If the bot has not been invited yet it prints its own invite
   link — no need to assemble one by hand:

```
the bot has not been added to any Discord server

Invite it with this link, then use /vs add in the channel where you want the
status messages to appear:

    https://discord.com/api/oauth2/authorize?client_id=...&permissions=19456&scope=bot%20applications.commands
```

Being uninvited is not fatal. vsmonitor keeps polling and begins posting as soon
as it gains access, so no restart is needed after accepting the invite. A bad
token is reported differently, since an invite cannot fix it.

The link carries View Channel, Send Messages and Embed Links, plus the
`applications.commands` scope. That scope is what makes `/vs` appear; without it
the bot can post but has no commands.

No privileged intents are needed. vsmonitor opens a gateway connection to
receive slash commands, using only the non-privileged Guilds intent, so nothing
needs enabling in the Developer Portal beyond creating the bot.

Give vsmonitor its own bot application rather than sharing a token with another
bot. Two processes on one token each hold a gateway session and both register
commands, which gets confusing quickly.

## Configuration

Only `discord_token` is required. Servers are added with `/vs add`.

| Key | Default | Meaning |
|---|---|---|
| `discord_token` | — | Bot token. Can be supplied via the `VSMONITOR_DISCORD_TOKEN` environment variable instead, to keep it off disk. |
| `poll_interval_seconds` | `60` | Gap between checks. |
| `probe_timeout_seconds` | `5` | TCP connect timeout. |
| `master_timeout_seconds` | `20` | Master server request timeout. |
| `alert_on_change` | `true` | Post a message when a server's state changes. Never fires on its first check. |
| `alert_mention` | — | Prefix for alerts, e.g. `<@&ROLE_ID>` or `@here`. |
| `master_server_url` | public master server | Default master server for every monitored server. The `MasterserverUrl` value from `serverconfig.json` can be pasted as-is — the trailing-slash base form is handled. `/vs add master_server_url:` overrides it per server. |
| `servers_file` | `servers.json` | Where monitored servers, message ids and last states are kept. |
| `log_file` | — | Log destination. Empty logs to the console; a service always logs to a file. |

Relative `servers_file` and `log_file` paths resolve **next to the config file**,
not to the working directory, so a service and a console run touch the same
files.

`servers.json` is why restarting doesn't spam the channel — the bot re-edits its
existing messages.

### Seeding without Discord

If the config also sets `host`, `port` and `channel_id`, that server is added to
an empty `servers.json` on first run. This is only a convenience for scripted
installs; day to day, use `/vs add`.

## Running as a Windows service

vsmonitor installs itself as a native Windows service — no NSSM or wrapper
needed. Run these from an **elevated** PowerShell (right-click → Run as
administrator); the service manager rejects them otherwise:

```powershell
.\vsmonitor.exe -service install -config .\config.json
.\vsmonitor.exe -service start
```

Other commands: `-service status`, `-service stop`, `-service uninstall`.

The service:

- is named `vsmonitor` ("Vintage Story Server Monitor" in `services.msc`)
- starts automatically at boot
- restarts itself if the process dies, backing off 30s → 60s → 120s
- stores the config path as an absolute path at install time, because services
  start with their working directory set to `C:\Windows\System32`
- logs to `vsmonitor.log` next to the config file, since there is no console

To change the config path, uninstall and reinstall with the new `-config`.

Standard service tooling works too:

```powershell
sc.exe query vsmonitor
Restart-Service vsmonitor
Get-Content .\vsmonitor.log -Wait -Tail 20
```

## Building

```powershell
go build -o vsmonitor.exe ./cmd/vsmonitor
go test ./...
```

## Releasing

`build.ps1` runs the tests, builds a stripped binary with the version stamped
in, and stages a zip under `dist\`:

```powershell
.\build.ps1 -Version 1.0.0
.\build.ps1 -Version 1.0.0 -Os linux    # if the host runs Linux
```

The package contains only `vsmonitor.exe`, `config.example.json` and this
README — about 3 MB zipped. The real `config.json` and `servers.json` are
deliberately excluded, since one holds a bot token and the other holds channel
ids. The build refuses to package if the tests fail.

Check what a release contains before sending it:

```powershell
Expand-Archive dist\vsmonitor-1.0.0-windows-amd64.zip -DestinationPath dist\check
```

To confirm which build someone is running: `vsmonitor.exe -version`.

### Installing a release

Nothing needs to be installed alongside it — no runtime, no dependencies:

1. Unzip anywhere the account can write, e.g. `C:\vsmonitor`
2. `copy config.example.json config.json`, then paste a bot token into it
3. `.\vsmonitor.exe` — it prints its invite link if the bot is not in a server yet
4. Accept the invite, then `/vs add host:... port:...` in the target channel
5. Optionally install it as a service, from an elevated prompt:
   `.\vsmonitor.exe -service install -config .\config.json`

Windows shows a SmartScreen warning the first time, because the binary is not
code-signed. "More info" -> "Run anyway", or clear the download flag first:

```powershell
Unblock-File .\vsmonitor.exe
```

### Upgrading

Stop the service, replace `vsmonitor.exe`, start it again. `config.json` and
`servers.json` are untouched, so monitored servers and their status messages
survive an upgrade.

## Layout

```
cmd/vsmonitor        entry point, flags, -check and -service modes
internal/config      config file loading and validation
internal/monitor     master server client, TCP probe, state classification
internal/store       the monitored servers, persisted to servers.json
internal/bot         slash commands, embed rendering and the update loop
internal/winsvc      Windows service install and lifecycle
```
