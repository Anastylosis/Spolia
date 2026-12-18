# Background Runs

Spolia is a command-line downloader, not a resident daemon. To keep an album or
Instagram profile up to date, schedule Spolia to run periodically with the same URL
list. The simplest schedule is `spolia sync` over a follow list
(`spolia follow <url>`; see [usage.md](usage.md#following-links)). The recipes
below run a URL file instead and pass `--new`: Spolia then fetches only files no earlier
run fetched, even after you moved them into your library, and creator listings
stop at the posts the last run saw (see [state.md](state.md)). Partial files are
resumed.

This works well for public album, creator, and Instagram profile URLs. For
Instagram profile URLs, Spolia downloads public media returned by the profile feed,
including photos, post videos, carousels, and reels that appear in that feed.

## URL List

Create a plain text file with one URL per line:

```text
https://www.instagram.com/salmahayek/
https://www.instagram.com/reel/<shortcode>/
https://pixeldrain.com/l/<id>
```

Avoid comments or blank lines if you use the simple scripts below.

## Linux systemd User Timer

Create the URL list:

```bash
mkdir -p ~/.config/spolia
nano ~/.config/spolia/urls.txt
```

Create a wrapper script:

```bash
mkdir -p ~/.local/bin
nano ~/.local/bin/spolia-sync.sh
chmod +x ~/.local/bin/spolia-sync.sh
```

Script contents:

```bash
#!/usr/bin/env bash
set -euo pipefail

URLS="$HOME/.config/spolia/urls.txt"
OUT="${SPOLIA_DOWNLOAD_DIR:-$HOME/Downloads/spolia}"
LOCK="/tmp/spolia-sync.lock"

exec 9>"$LOCK"
flock -n 9 || exit 0

spolia --new --output "$OUT" --concurrency 1 --request-delay 2s -i "$URLS"
```

Create `~/.config/systemd/user/spolia-sync.service`:

```ini
[Unit]
Description=Spolia scheduled download run

[Service]
Type=oneshot
ExecStart=%h/.local/bin/spolia-sync.sh
```

Create `~/.config/systemd/user/spolia-sync.timer`:

```ini
[Unit]
Description=Run Spolia every 30 minutes

[Timer]
OnBootSec=5min
OnUnitActiveSec=30min
Persistent=true

[Install]
WantedBy=timers.target
```

Enable it:

```bash
systemctl --user daemon-reload
systemctl --user enable --now spolia-sync.timer
systemctl --user list-timers spolia-sync.timer
```

View logs:

```bash
journalctl --user -u spolia-sync.service -f
```

## macOS launchd

Create the URL list:

```bash
mkdir -p "$HOME/Library/Application Support/spolia"
nano "$HOME/Library/Application Support/spolia/urls.txt"
```

Create a wrapper script:

```bash
mkdir -p "$HOME/Library/Scripts"
nano "$HOME/Library/Scripts/spolia-sync.sh"
chmod +x "$HOME/Library/Scripts/spolia-sync.sh"
```

Script contents:

```bash
#!/bin/sh
set -eu

URLS="$HOME/Library/Application Support/spolia/urls.txt"
OUT="${SPOLIA_DOWNLOAD_DIR:-$HOME/Downloads/spolia}"
LOCKDIR="${TMPDIR:-/tmp}/spolia-sync.lock"

if ! mkdir "$LOCKDIR" 2>/dev/null; then
  exit 0
fi
trap 'rmdir "$LOCKDIR"' EXIT

spolia --new --output "$OUT" --concurrency 1 --request-delay 2s -i "$URLS"
```

Create `~/Library/LaunchAgents/com.local.spolia-sync.plist`:

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN"
  "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>com.local.spolia-sync</string>

  <key>ProgramArguments</key>
  <array>
    <string>/bin/sh</string>
    <string>-lc</string>
    <string>$HOME/Library/Scripts/spolia-sync.sh</string>
  </array>

  <key>StartInterval</key>
  <integer>1800</integer>

  <key>RunAtLoad</key>
  <true/>

  <key>StandardOutPath</key>
  <string>/tmp/spolia-sync.out.log</string>

  <key>StandardErrorPath</key>
  <string>/tmp/spolia-sync.err.log</string>
</dict>
</plist>
```

Enable it:

```bash
launchctl unload "$HOME/Library/LaunchAgents/com.local.spolia-sync.plist" 2>/dev/null || true
launchctl load "$HOME/Library/LaunchAgents/com.local.spolia-sync.plist"
launchctl start com.local.spolia-sync
```

View logs:

```bash
tail -f /tmp/spolia-sync.out.log /tmp/spolia-sync.err.log
```

## Windows Task Scheduler

Create the URL list at:

```text
%APPDATA%\spolia\urls.txt
```

Example PowerShell setup:

```powershell
New-Item -ItemType Directory -Force -Path "$env:APPDATA\spolia" | Out-Null
notepad "$env:APPDATA\spolia\urls.txt"
```

Create `%APPDATA%\spolia\spolia-sync.ps1`:

```powershell
$ErrorActionPreference = "Stop"

$Urls = Get-Content "$env:APPDATA\spolia\urls.txt" | Where-Object { $_.Trim() -ne "" }
$Out = if ($env:SPOLIA_DOWNLOAD_DIR) { $env:SPOLIA_DOWNLOAD_DIR } else { "$env:USERPROFILE\Downloads\spolia" }
$Lock = "$env:TEMP\spolia-sync.lock"

if (Test-Path $Lock) {
    exit 0
}

New-Item -ItemType File -Path $Lock -Force | Out-Null
try {
    spolia --new --output $Out --concurrency 1 --request-delay 2s @Urls
}
finally {
    Remove-Item $Lock -Force -ErrorAction SilentlyContinue
}
```

Register a task that runs every 30 minutes:

```powershell
$Action = New-ScheduledTaskAction `
  -Execute "powershell.exe" `
  -Argument "-NoProfile -ExecutionPolicy Bypass -File `"$env:APPDATA\spolia\spolia-sync.ps1`""

$Trigger = New-ScheduledTaskTrigger -Once -At (Get-Date).AddMinutes(1) `
  -RepetitionInterval (New-TimeSpan -Minutes 30)

Register-ScheduledTask `
  -TaskName "Spolia Sync" `
  -Action $Action `
  -Trigger $Trigger `
  -Description "Periodically download new Spolia files" `
  -Force
```

Run it once immediately:

```powershell
Start-ScheduledTask -TaskName "Spolia Sync"
```

View task status:

```powershell
Get-ScheduledTaskInfo -TaskName "Spolia Sync"
```

## Tuning

- Use `--concurrency 1` and `--request-delay 2s` or higher for Instagram and
  other sites that rate limit guest traffic.
- Increase the interval, for example to 1 to 6 hours, if a site starts returning
  rate-limit or authentication errors.
- `--new` remembers fetched files in the state, so moving them out of the output
  directory is fine. Add `--full` to an occasional run to catch old posts a
  site adds late.
- Do not use `--dry-run` in scheduled jobs unless you only want logs.
- If the scheduler cannot find `spolia`, replace `spolia` in the wrapper script with
  the absolute path from `which spolia` on Linux/macOS or `Get-Command spolia` on
  Windows.
- If a machine is forcibly powered off during a run, remove the lock file if the
  next scheduled run keeps exiting immediately.
