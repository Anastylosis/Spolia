# State

Spolia keeps a small database of every file it has fetched. It is what lets
`--new` skip files after they have left the download folder, which is the
usual way: download, then import into Stash or Cove, which moves or renames
the files.

## Where it is

| Platform | Path |
|---|---|
| Linux | `$XDG_DATA_HOME/spolia/state.db`, else `~/.local/share/spolia/state.db` |
| macOS | `~/Library/Application Support/spolia/state.db` |
| Windows | `%LOCALAPPDATA%\spolia\state.db` |
| Docker | `/state/spolia/state.db`; mount `/state` (see [docker.md](docker.md#state-volume)) |

`--state PATH` or the `state:` config key moves it. `--no-state` neither
reads nor writes it for one run. A dry run reads it but never creates or
changes it. Several Spolia runs can share one state at the same time.

## What it records

- Every file that ends complete: downloaded, already on disk, or (with
  `--missing`) found in the library. By site and the file's ID on the site,
  with the link, album, post, path and size.
- For each link: whether its last run finished with every file fetched, which
  filters it used, and the posts it listed.

- Links that were not found: how many runs in a row, and since when. A run
  shows it next to the error (`not found on the last 4 runs, since
  2026-12-01`), so a dead link in a scheduled list stands out. The count resets
  as soon as the link works again.

- The links you [follow](usage.md#following-links), with the album password if you gave one, and those an
  [AI app](mcp.md#changing-the-follow-list) took off the list, until you take them back or unfollow them yourself.

It never records logins, tokens or download links. Because of the album passwords, a new state file is
readable by you alone.

## --new

`--new` leaves out every file the state has, whichever link it came from:

```bash
spolia --new -i creators.txt
```

For creator pages it also stops listing early. Sites list posts newest first,
so once a whole page holds only posts that an earlier run of the same link
listed, the rest is older and already done. Spolia stops early only when that
earlier run:

- finished with every file fetched (not interrupted, nothing failed), and
- used the same filters (`--since`, `--until`, `--type`, `--missing`,
  `--maybe`, `--performer`, `--thumbnails`).

Otherwise it walks the whole listing again and still skips what it has.
`--full` forces a whole walk. Run it now and then: a site that adds an old post
later (an archive importing a creator's back catalogue) puts it deep in the
listing, where an early stop never looks.

## Scheduled runs

```bash
spolia --new -i ~/.config/spolia/creators.txt
```

run from cron, a systemd timer or launchd fetches only what is new each time.
[background.md](background.md) has ready-made timers.
