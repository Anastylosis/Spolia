# Usage Manual

Technical reference for running `spolia`.

- [CLI flags](#cli-flags)
- [Several links](#several-links)
- [Only what you are missing](#only-what-you-are-missing)
- [Only what is new](#only-what-is-new)
- [Following links](#following-links)
- [Checking the setup](#checking-the-setup)
- [Examples](#examples)
- [Output behavior](#output-behavior)
- [Resume behavior](#resume-behavior)
- [Errors](#errors)
- [Development commands](#development-commands)

## CLI Flags

`spolia [flags] <url>...`

| Flag | Type | Default | Description |
|---|---|---|---|
| `--input`, `-i` | file | none | Read links from a file, one per line; `-` reads stdin. Repeatable. See [Several links](#several-links). |
| `--output`, `-o` | string | user Downloads directory | Directory where downloads are written. Supports `~`, `$HOME`, environment variables, and `${XDG_DOWNLOAD_DIR}`. |
| `--concurrency`, `-c` | int | site default | Max concurrent downloads per site. |
| `--max-connections` | int | 8 | Max downloads at once across all sites. Config: `max_connections`. |
| `--request-delay` | duration | site default | Delay between download requests, for example `500ms`, `2s`, `1m`. |
| `--cookies` | file | none | A `cookies.txt` exported from your browser, for sites that need your login (Instagram). Each site gets only its own cookies. Repeatable; config: `cookies`. |
| `--password` | string | empty | Password for every link that does not carry its own `password=` option. |
| `--no-resume` | bool | false | Ignore existing `.part` files and restart downloads. |
| `--layout` | pattern | see [Output behavior](#output-behavior) | Where files go under the output directory, for every link. |
| `--no-records` | bool | false | Do not write `.spolia.json` source records. |
| `--missing` | source | off | Fetch only videos your library lacks. Alone it uses the configured library; `--missing=stash`, `--missing=cove`, `--missing=DIR` or a name from the config choose one, `--missing=stash,cove` several, and `--missing=all` every server. See [Only what you are missing](#only-what-you-are-missing). |
| `--maybe` | bool | false | With `--missing`, also fetch videos that only resemble a library entry. |
| `--performer` | name | none | With `--missing`, compare near matches only against this performer's entries. |
| `--new` | bool | false | Skip files any earlier run fetched, even if they have moved, and stop creator listings at posts seen before. See [Only what is new](#only-what-is-new). |
| `--full` | bool | false | With `--new`, walk every creator listing to the end. |
| `--since`, `--until` | date | none | Only creator posts from / up to and including this date (`2025-03-05`). Files without a post date are kept. |
| `--type` | list | all | Only these kinds of file: `video`, `image`, `other`, comma-separated. |
| `--state` | path | data folder | The [state](state.md) file. Config: `state`. |
| `--no-state` | bool | false | Neither read nor write the state for this run. |
| `--dry-run` | bool | false | Resolve every link and print each file's planned path and size, without downloading. |
| `--format` | string | `text` | `json` writes one JSON line per link and a summary to stdout. See [json-output.md](json-output.md). |
| `--quality` | string | best | For studio sites: `best`, `smallest`, or the largest rendition at most this tall (`720`). Anything else is an error. |
| `--thumbnails` | bool | false | Download previews instead of originals from creator sites that have them: Kemono/Coomer/Pawchive thumbnails and Redgifs posters. Preview files get their own names (` (thumbnail)` before the extension), so they never stand in for the originals. `--kemono-thumbnails` still works as an alias. |
| `--debug`, `-d` | count | 0 | Enable debug logs on stderr. Stackable. |
| `--help`, `-h` | bool | false | Show command help. |
| `--version` | bool | false | Print version, commit, and build date. |

## Several Links

Pass any number of links, from any mix of sites, as arguments, in link files
with `-i`, or on stdin with `-` (as an argument or as `-i -`):

```bash
spolia 'https://bunkr.cr/a/<id>' 'https://gofile.io/d/<id>' 'https://kemono.cr/patreon/user/<id>'
spolia -i links.txt
grep bunkr notes.txt | spolia -i -
```

A link file holds one link per line. Blank lines and lines starting with `#`
are skipped. After the URL a line can carry options as `key=value`:

```text
# Holiday albums
https://bunkr.cr/a/<id>
https://gofile.io/d/<id> password=s3cret
```

| Option | Meaning |
|---|---|
| `password` | Password for this link's album or folder. Overrides `--password`. |

How a run works:

- Each site gets its own queue. Its links run one after another, at the site's
  own pace and concurrency; different sites download at the same time.
- `--max-connections` caps the downloads running at once across every site.
- A link given twice is fetched once. A file that two links share (the same file
  ID on the same site) is fetched by the first and skipped by the second.
- One link failing does not stop the others.
- On a terminal, one status line at the bottom shows the run's progress. Each
  link prints a line when it is resolved and when it finishes, then a summary
  closes the run.
- Ctrl-C stops the run: links that were running are reported as interrupted,
  links not started yet as not started. `.part` files stay, so the next run
  resumes them.

Exit codes, as in FSS:

| Code | Meaning |
|---|---|
| `0` | Every link finished with all its files present. |
| `1` | A link failed or left files missing, or the arguments were invalid. |
| `3` | Interrupted. |

## Only What You Are Missing

`--missing` compares every video of a link against your library before
downloading, and fetches only the ones it does not find. The library is Stash,
Cove or a plain folder:

```bash
spolia --missing 'https://bunkr.cr/a/<id>'                # the library in the config file
spolia --missing=cove 'https://bunkr.cr/a/<id>'
spolia --missing=~/Videos 'https://filester.si/f/<slug>'  # every video under a folder
spolia --missing --dry-run -i links.txt                   # see what would be fetched
```

File hosts rarely publish hashes, so a remote file is judged by its name, and by
its size when the site gives exact bytes (Bunkr rounds them, so Bunkr files are
judged by name alone). Each video gets one of three verdicts:

| Verdict | When | Fetched |
|---|---|---|
| owned | Same byte size as a library file, or the same title once both are normalised | no |
| maybe | A truncation, extra or dropped words, or every word of the name present in one entry | only with `--maybe` |
| missing | Nothing in the library resembles it | yes |

Normalising lowercases, strips accents, punctuation, bracketed tags, site names,
resolution and format markers (`1080p`, `mp4`), leading dates, the random upload
IDs some hosts append, and a leading performer name the library knows. There is
deliberately no fuzzy similarity score: near-identical titles are often
different releases (`Part 1`, `Part 2`), so anything short of an exact match is
`maybe`, never owned. Each `maybe` is printed with the entry it resembles so you
can decide; `--maybe` fetches them all.

`--performer NAME` limits the `maybe` candidates to that performer's entries,
which removes look-alike titles from everyone else. Use it when an album
belongs to one performer. Owned matches still check the whole library, so a
file whose scene lacks the performer tag still counts as owned.

`--missing` judges videos only, since a library holds videos: other files
(images, archives) are downloaded as usual, and files already on disk are
skipped as always. For a folder library, a video's `.spolia.json` record adds the name the
site gave it, so a file renamed after download is still recognised.

The library is read once per run. Configure it in the config file:

```yaml
library:
  stash:
    url: http://localhost:9999
    api_key_env: STASH_API_KEY    # name of the variable holding the key
  cove:
    url: http://localhost:5073
    username: me
    password_env: COVE_PASSWORD   # or api_token_env: COVE_TOKEN
  # source: stash                 # which one --missing uses; default cove if
                                  # cove.url is set, else stash
```

### Several libraries

A video is owned when any of the libraries you name has it:

```bash
spolia --missing=stash,cove 'https://bunkr.cr/a/<id>'
spolia --missing=cove,~/Videos 'https://bunkr.cr/a/<id>'   # a server and a folder
spolia --missing=all 'https://bunkr.cr/a/<id>'             # every Stash and Cove in the config
```

A second Stash or Cove goes under `servers`, with a name you choose. `source` takes a
list too, so that a bare `--missing` reads them all:

```yaml
library:
  source: [all, ~/Videos]
  cove:
    url: http://localhost:5073
  servers:
    attic:
      type: stash
      url: http://attic.example:9999
      api_key_env: ATTIC_API_KEY
```

`all` means the servers, not folders; name those as well. A folder called like a server, or
`all`, is written as `./all`. If one library cannot be read, the run stops before it
downloads anything, since it would fetch again what that library has. With `--performer`,
videos in a folder are never `maybe`, because a folder knows no performers.

## Only What Is New

Spolia remembers every file it fetched in a small [state](state.md) database.
`--new` skips them all, even after they have moved out of the download folder:

```bash
spolia --new -i creators.txt                     # each run fetches only what is new
spolia --new --since 2025-01-01 --type video \
  'https://kemono.cr/patreon/user/<id>'          # videos from posts of 2025 on
spolia --new --full -i creators.txt              # also look past the early stop
```

On creator pages `--new` also stops listing once it reaches a page of posts an
earlier run already listed, so a run with nothing new takes a second, not the
whole listing. It does so only after a clean earlier run with the same
filters; [state.md](state.md#--new) explains when, and why `--full` is worth
running now and then.

`--since`, `--until` and `--type` work without `--new` too.

## Following Links

Keep the links you want to stay up to date with in Spolia instead of a links
file:

```bash
spolia follow 'https://kemono.cr/patreon/user/<id>' 'https://www.wickedsexymelanie.com/members/new/'
spolia follow -i links.txt              # a links file, options and all
spolia following                        # the list, with each link's last clean run
spolia unfollow 'https://kemono.cr/patreon/user/<id>'
spolia sync                             # fetch what is new on every followed link
```

`sync` is a download run over the follow list with `--new` always on, and it
takes the same flags as a download (`-o`, `--type`, `--quality`, `--dry-run`,
`--format json`, ...). It is the command to schedule; [background.md](background.md)
has timers. The follow list lives in the [state](state.md), so `--state`
picks which one. `following` also shows links that keep coming back not found,
so they are easy to unfollow.

An [AI app](mcp.md#changing-the-follow-list) can change the list too, if you allow it. What it took off is
kept, with its password, until you decide:

```bash
spolia following --unfollowed                 # what can be taken back
spolia follow --take-back 'https://kemono.cr/patreon/user/<id>'
spolia unfollow 'https://kemono.cr/patreon/user/<id>'     # forget it for good
```

## Checking the Setup

```bash
spolia config path     # where the config file is (or would be)
spolia config init     # write a commented starter config there (--force to replace one)
spolia doctor          # check everything a run needs
```

`doctor` checks that the config and its layout patterns parse, the output folder is writable, the
state opens, every `cookies:` file reads and still holds valid cookies, each
configured login is accepted by its site (one request), every configured Stash
and Cove answers, a library folder exists, and `mcp.allow` names only known groups. It changes nothing and exits 1 when a check fails;
`--format json` lists the checks for scripts.

## Examples

Preview a URL:

```bash
spolia --dry-run 'https://pixeldrain.com/l/<id>'
```

Download one URL:

```bash
spolia 'https://bunkr.cr/a/<id>'
```

Download into a specific directory:

```bash
spolia -o /srv/downloads 'https://turbo.cr/a/<id>'
```

Use the user's platform Downloads directory explicitly:

```bash
spolia -o '${XDG_DOWNLOAD_DIR}/spolia' 'https://turbo.cr/a/<id>'
```

Download several URLs:

```bash
spolia -o downloads \
  'https://pixeldrain.com/l/<id>' \
  'https://filester.si/f/<slug>' \
  'https://coomerfans.com/u/onlyfans/<id>/<name>'
```

Use a folder password:

```bash
spolia --password 'folder-password' 'https://gofile.io/d/<id>'
echo 'https://gofile.io/d/<id> password=folder-password' | spolia -i -
```

Use a Gofile account token through the environment:

```bash
SPOLIA_GOFILE_TOKEN='token' spolia 'https://gofile.io/d/<id>'
```

Use config-based credentials:

```yaml
sites:
  gofile:
    account_token: token
```

Download previews instead of originals:

```bash
spolia --thumbnails 'https://pawchive.pw/patreon/user/<id>'
```

Reduce pressure on a site:

```bash
spolia --concurrency 1 --request-delay 5s 'https://gofile.io/d/<id>'
```

## Output Behavior

Files are placed under the output directory by a layout pattern. The defaults:

| Link | Pattern | Example |
|---|---|---|
| File host album or file | `{site}/{album}/{folder}/{file}` | `bunkr/Trip/clip.mp4` |
| Creator page or post | `{site}/{creator}/{file}` | `kemono/patreon-123-jane/2025-03-05 - Title - 1 - 01 - a.jpg` |
| Studio (members area) | `{site}/{album}/{folder}/{file}` | `pornnerd/Wicked Sexy Melanie/2026-12-17 - Title - 2715.mp4`, photos in `…/Photos/4/` |

Creator handlers already start each filename with the post date, so the default
creator pattern does not add it again.

Tokens:

| Token | Value |
|---|---|
| `{site}` | handler name, such as `bunkr` |
| `{album}` | album or folder name from the site |
| `{creator}` | creator name, for creator pages |
| `{folder}` | the file's folder inside the album, for hosts with nested folders; must be a whole part of the path on its own |
| `{post_id}`, `{post_title}`, `{post_date}` | the creator post's ID, title and date (`2006-01-02`) |
| `{file}` | the filename; required, in the last part |
| `{id}` | the file's ID on the site |

An album or creator name that starts with the site's own name, such as
`redgifs-user-jane` or `coomerfans-onlyfans-jane`, loses that prefix in
`{album}` and `{creator}`, since `{site}` already says it: `redgifs/user-jane/`.
Source records keep the full name.

A part whose tokens are all empty is left out, so an album without a name puts
its files straight into `{site}/`. Inside a part, an empty token also drops one
neighbouring separator (`_`, `-`, space or `.`): `{post_date}_{file}` becomes
`{file}` for a file with no post date. Two files that would land on the same
path get ` (2)`, ` (3)` and so on before the extension.

Set the patterns in the config file (`layout.host`, `layout.creator`) or pass
one pattern for every link with `--layout`:

```bash
spolia --layout '{album}/{file}' 'https://bunkr.cr/a/<id>'
```

If neither `--output` nor `download_dir` is set, Spolia uses the user's Downloads
directory, including localized XDG user-dirs on Linux.

Filenames are sanitized for common filesystem restrictions:

- `/` and `\` become `_`
- Windows-reserved characters are replaced
- reserved device names are prefixed
- names are truncated to fit common filesystem limits

For creator/archive sites that expose source posts, Spolia writes:

```text
post-links.txt
```

This file is informational and contains one source post URL per line. It goes
in the deepest directory that holds all of the link's files.

## Source Records

Beside every downloaded file Spolia writes `<file>.spolia.json`: the site, the
album or creator page, the file's public page, its original name and size, the
post it belongs to, and when it was fetched. Other tools read it to identify the
file later. See [records.md](records.md) for the format. `--no-records` (or
`records: false`) turns them off.

## Resume Behavior

Downloads are written as:

```text
filename.ext.part
```

When the download completes, the `.part` file is renamed to the final filename.

Default behavior:

- If the final file exists and size matches, Spolia skips it.
- If a `.spolia-part` file exists, left by a download through an
  [AI app](mcp.md), Spolia goes on with it.
- If a `.part` file exists, Spolia tries an HTTP range request and resumes.
- If the server rejects the range, Spolia restarts that file.

Use `--no-resume` to force fresh downloads.

## Errors

Spolia maps site handler errors into user-facing messages:

| Error | Meaning | What to try |
|---|---|---|
| `album or file not found` | URL does not exist or parser found no files. | Check the URL in a browser. |
| `authentication required` | Password, token, account, or premium access is needed. | Give the link a `password=` option or use `--password`, or configure site credentials. |
| `rate limited by site` | Site throttled or blocked the current IP/session. | Wait, lower concurrency, increase delay, or use credentials. |
| `no site handler matches this URL` | No handler knows this URL shape. | Check [sites.md](sites.md) for the supported ones. |
| `site structure changed` | The handler could not parse the current HTML/API. | Run with `-d` and report the URL shape. |

## Development Commands

Build:

```bash
make build
```

Run unit tests:

```bash
make test
```

Run vet and lint:

```bash
make lint
```

Run live integration smoke tests:

```bash
make smoke
make smoke-one SITE=gofile
```

Smoke tests use real network requests and are intentionally not part of normal CI.
