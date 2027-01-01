# For AI apps

`spolia mcp` lets an AI app such as Claude Desktop use Spolia for you: "what is in
this album?", "download it", "anything new from the creators I follow?". It is a
[Model Context Protocol](https://modelcontextprotocol.io) server over stdio.
Agents with a shell can use the skill in [llm/](../llm/README.md).

## Quick start

You need Spolia [installed](../README.md#install) and an app that can start local MCP servers.

**1. Check the setup in a terminal.** `spolia doctor` names your download folder, and every line
should have a `✓`. The folder has to exist. To choose another one, run `spolia config init` and set
`download_dir` in the file it names.

**2. Connect the app.** For Claude Code:

```sh
claude mcp add spolia -- spolia mcp
```

[Setup](#setup) has the other apps.

**3. Restart the app and ask.** "Can Spolia download `<link>`? How many files are in it, and how much
space do they need?" The assistant should call `check_link` and `preview_download`, and tell you before it
downloads anything.

**4. Allow more, if you want it.** So far the assistant can look, and add files to your download
folder. To let it also change the list of links you follow, add this to the
[config](configuration.md) and restart the app:

```yaml
mcp:
  allow: [follow]
```

Then ask "Follow `<link>`", look at what it shows you, and say yes. "Take that back" undoes it. See
[Changing the follow list](#changing-the-follow-list).

### Things to ask

- "Preview `<link>`, only videos since 2026-01-01. Is there enough space for them?"
- "Which videos in it do I not have yet?" This needs a [library](usage.md#only-what-you-are-missing) in the config.
- "Why is Market Day not in the list?" Every file that is left out has a reason.
- "What would a sync fetch now?"
- "Which of the links I follow are gone from their site?"
- "How is the download going?" and "Stop it."

### If something does not work

- **The app says that the server failed to start.** Run `spolia mcp` in a terminal. A mistake in the config
  or an unknown group is named there. If it starts and waits, it works; stop it with Ctrl-C.
- **The app does not find `spolia`.** Apps often do not see your shell's `PATH`. Give the full path as the
  command: `command -v spolia` prints it on Linux and macOS, `where.exe spolia` on Windows.
- **You changed the config and nothing happened.** It is read when the server starts. Restart the app.
- **`folder_unavailable`.** The download folder does not exist, or its disk or NAS is offline.
- **`auth_required`.** The link needs a password, login or cookies, which only you can give: with
  `spolia --password <password> <link>` in a terminal, or in the [config](configuration.md).
- **`no_preview`.** A preview works once, for an hour, and until the app closes. Ask for a new one.

## What it can and cannot do

| Tool | What it does | Changes |
|---|---|---|
| `check_link` | whether a link is supported, and by which site; makes no request | nothing |
| `preview_download` | how many files, their size, the free space, and where they would go | nothing |
| `download` | downloads links into your download folder | adds files only |
| `list_following` | the links you follow, and when each was last fetched | nothing |
| `preview_sync` | what a sync would fetch now | nothing |
| `sync_following` | fetches what is new on the links you follow | adds files only |
| `preview_follow_list` | what following, unfollowing or taking back links would change | nothing |
| `job_status` | how a preview, download or sync is going, and why files were left out | nothing |
| `stop_job` | stops it; the next download goes on from there | nothing |
| `check_setup` | config, folder, state, cookies, logins and library, as `spolia doctor` | nothing |

This one exists only with the group `follow` in [`mcp.allow`](#changing-the-follow-list):

| Tool | What it does | Changes |
|---|---|---|
| `change_follow_list` | makes the changes that a preview showed | the follow list |

- It takes only links of the [supported sites](sites.md). Links with a port, a user name or spaces are
  refused, also when a page holds them.
- It never fetches from your own computer or network, wherever a site's page or a redirect points.
  Your own Stash and Cove, as the config names them, are the exception. Behind a proxy
  (`HTTPS_PROXY`) it can judge only names and addresses, such as `localhost`, `192.168.1.1` or
  `nas.local`; a public name that leads to a local address is then the proxy's to refuse.
- It never replaces or deletes a file. Where another file has the name, that
  download fails and says so. If the site does not give a file's size, any file of
  that name counts as already there. On the command line Spolia replaces a file
  whose size differs from the site's.
- The one file it changes in your download folder is `post-links.txt`, Spolia's own list of the links in a
  creator's posts: new ones are added at the top.
- The AI cannot choose the folder or the layout, change your config, or give
  passwords and cookies. It uses the logins and cookies in your
  [config](configuration.md); for an album with a password, run
  `spolia --password` yourself.
- The download folder must exist. Spolia does not create it here, since a missing
  one may be a disk or NAS that is offline.

### What is fetched

`preview_download`, `download`, `preview_sync` and `sync_following` take these options, which do the
same as the [flags](usage.md#cli-flags):

| Option | Flag |
|---|---|
| `types` | `--type` |
| `since`, `until` | `--since`, `--until` |
| `only_missing`, with `libraries`, `include_maybe` and `performer` | `--missing`, its value, `--maybe`, `--performer` |
| `quality` | `--quality` |
| `thumbnails` | `--thumbnails` |
| `only_new` (a sync always does this) | `--new` |
| `full`, with `only_new` or for a sync | `--full` |

`libraries` takes the names of Stash and Cove servers in your config, or `all`. A folder is
compared with only if `library.source` names it; the assistant cannot choose one.

The options of a preview do not carry over: the assistant has to pass them to the download again.

### How much, and why not

A preview says how many files a download would fetch (`to_download`), their size as far as the site gives it
(`planned_size`, `files_of_unknown_size`), how much of that an unfinished download already
left (`bytes_fetched_before`), and the free space on that disk. It says so when the space is not enough.

`left_out` counts what is not fetched, by reason. `job_status` with `left_out: true` lists those files,
and `left_out_why` picks one reason:

| Reason | Meaning |
|---|---|
| `other_type`, `outside_dates` | `types`, `since` or `until` leave it out |
| `fetched_before` | an earlier run fetched it (`only_new`, or a sync) |
| `in_an_earlier_link` | another link of the same call has it |
| `in_the_library`, `maybe_in_the_library` | your library has it, or something that resembles it; `detail` says what |
| `already_there` | the file is in the download folder |
| `name_taken` | another file has this name there, so the download of this one would fail |
| `link_not_supported` | a link in a post that no supported site takes |
| `failed` | it was tried and failed; `detail` says why |

A link marked `stopped_early` was read only down to the posts an earlier run saw. `full` reads on.

## Changing the follow list

Without a group, `preview_follow_list` says what would change and gives the commands that do it, for you to
run in a terminal. With `follow` in the config, the assistant can do it:

```yaml
mcp:
  allow: [follow]
```

A name that is not a group makes `spolia mcp` refuse to start. The change always takes two steps:

1. `preview_follow_list` takes links in `follow`, `unfollow` and `take_back`, at most 20 together. It lists every
   link with what would happen to it, or why nothing would, and returns a `preview_id`.
2. After your yes, `change_follow_list` takes that id, and `only` to pick some of the changes. It takes nothing
   else, so it can do no more than you were shown. A link that changed since is left alone and marked
   `changed`.

A preview works once, for an hour, until the next preview or until the app closes. The server cannot see
whether you were asked, so keep the app's approval prompt on for `change_follow_list`.

- **Following** fetches nothing at once, but every later sync does, also a [scheduled](background.md) one. The first
  sync fetches everything on the link.
- **Unfollowing** leaves your files and what Spolia remembers of them. The link is set aside with its password, so
  that it can be taken back as it was: by the assistant with `take_back`, or by you:

  ```sh
  spolia following --unfollowed
  spolia follow --take-back <link>
  ```

  To forget it for good, run `spolia unfollow <link>`.
- A password is never taken or shown. The lists say only that a link has one. To follow a link with a
  password, run `spolia follow --password <password> <link>`.

## What the AI sees

**What the AI sees leaves your computer** when the AI runs in the cloud: links,
album and file names, the list of links you follow, and for only-missing downloads
the names of similar videos in your library go to the company behind it. To keep
the follow list out, use `--disable list_following,preview_sync,sync_following,preview_follow_list`.

Passwords, tokens and cookies that Spolia knows are taken out of every answer. In links that you gave or
follow, the user name, and every part of the query and fragment that could be a password, are shown as
`[hidden]`. Characters that cannot be seen but change how a text reads are written out, as `[U+202E]`.

Album names, titles and errors come from the sites. A hostile one can hold text that reads like an
instruction, or like your consent. The server tells the AI to treat them as data, but a
model can be misled. It still could only download from supported sites, add files, and change the
follow list if you allowed that.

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
| `--disable tool,tool` | leave tools out; without `download` and `sync_following` the AI can only look, unless the config allows more. `change_follow_list` goes with `preview_follow_list` |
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
is missing or does not answer), `nothing_followed`, `no_preview` (the preview was used, replaced or is
too old) and `internal`.
