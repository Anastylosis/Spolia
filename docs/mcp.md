# For AI apps

`spolia mcp` lets an AI app such as Claude Desktop use Spolia for you: "what is in
this album?", "download it", "anything new from the creators I follow?". It is a
[Model Context Protocol](https://modelcontextprotocol.io) server over stdio.
Agents with a shell can use the skill in [llm/](../llm/README.md).

## What it can and cannot do

| Tool | What it does | Changes files |
|---|---|---|
| `check_link` | whether a link is supported, and by which site; makes no request | no |
| `preview_download` | files, sizes, and where they would go | no |
| `download` | downloads links into your download folder | adds only |
| `list_following` | the links you follow, and when each was last fetched | no |
| `sync_following` | fetches what is new on them | adds only |
| `job_status` | how a preview, download or sync is going | no |
| `stop_job` | stops it; the next download goes on from there | no |
| `check_setup` | config, folder, state, cookies, logins and library | no |

- It takes only links of the [supported sites](sites.md), and refuses files that
  a site's page places on your own computer or network. Behind a proxy
  (`HTTPS_PROXY`) that last check is off.
- It never replaces or deletes a file. Where another file has the name, that
  download fails and says so. If the site does not give a file's size, any file of
  that name counts as already there. On the command line Spolia replaces a file
  whose size differs from the site's.
- The one file it changes in your download folder is `post-links.txt`, Spolia's own list of the links in a
  creator's posts: new ones are added at the top.
- The AI cannot choose the folder, change your config, follow or unfollow, or give
  passwords and cookies. It uses the logins and cookies in your
  [config](configuration.md); for an album with a password, run
  `spolia --password` yourself.
- The download folder must exist. Spolia does not create it here, since a missing
  one may be a disk or NAS that is offline.

The AI can choose, as on the command line, only what is new (`--new`), only
videos your library lacks (`--missing`), post dates and kinds of file.

**What the AI sees leaves your computer** when the AI runs in the cloud: links,
album and file names, the list of links you follow, and for only-missing downloads
the names of similar videos in your library go to the company behind it. To keep
the follow list out, use `--disable list_following,sync_following`.

## Setup

Use the full path to `spolia` if the app does not find it.

Claude Desktop, in `claude_desktop_config.json` (Settings → Developer → Edit Config),
then restart the app:

```json
{
  "mcpServers": {
    "spolia": {
      "command": "spolia",
      "args": ["mcp"]
    }
  }
}
```

Claude Code:

```sh
claude mcp add spolia -- spolia mcp
```

Other apps that run local MCP servers take the same command and arguments.
Apps started from a menu do not see variables set in your shell. If your config
names one, such as `password_env`, add it under `"env"` beside `"args"`. Changes to
the config count after the app restarts the server.

| Option | |
|---|---|
| `--output`, `-o` | download folder, instead of the config's |
| `--state` | state file, instead of the config's |
| `--disable tool,tool` | leave tools out; without `download` and `sync_following` the AI can only look |
| `--debug`, `-d` | log to stderr |

## Long downloads

A preview, download or sync is a job. The call that starts it answers after at
most 25 seconds, and the job goes on; ask the AI how it is going, or to stop it.
One job runs at a time. **Closing the app stops the job.** Downloading the same links
again goes on where it stopped, as after Ctrl-C.

Unfinished files end in `.spolia-part` here, so that somebody else's `.part` file
is never touched. The command line goes on with them too; a `.part` file the
command line left is not used here, and that file starts over.

Do not download the same links from two places at once, such as here and in a
[scheduled sync](background.md): both would write the same partial file.

## Errors

A failed call returns `{"code": "...", "message": "..."}`, and so does each link
that failed. Arguments of the wrong type get the protocol's own plain-text error
instead. The codes are those of [`--format json`](json-output.md#error-codes), and
`busy` (a job is still running), `folder_unavailable` (the folder or the state file
is missing or does not answer), `nothing_followed` and `internal`.
