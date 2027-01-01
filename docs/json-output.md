# JSON output

`spolia --format json` writes [JSON Lines](https://jsonlines.org/) to stdout:
one line when each link finishes, then one summary line. Each line is written
as soon as its link ends. Everything meant for a person still goes to stderr,
without the terminal status line. The shapes follow FSS's
[JSON output](https://github.com/Anastylosis/FSS/blob/master/docs/json-output.md),
so one script can read both.

## Lines

Link line:

```json
{"formatVersion":1,"command":"download","type":"link","ok":true,"result":{"url":"https://bunkr.cr/a/abc","site":"bunkr","album":"Trip","kind":"host","status":"done","files":12,"downloaded":10,"present":2,"failed":0,"duplicates":0,"before":0,"excluded":0,"owned":0,"bytes":1288490188,"elapsedSeconds":84.2},"error":null}
```

Summary line, always last:

```json
{"formatVersion":1,"command":"download","type":"summary","ok":false,"result":{"links":3,"done":2,"partial":0,"failed":1,"skipped":0,"interrupted":false,"downloaded":24,"present":2,"bytes":3010000000},"error":{"code":"not_found","message":"1 of 3 links did not finish"}}
```

- `formatVersion` changes only when a field is removed or changes meaning. New
  fields can appear at any time, so ignore keys you do not know.
- `ok` on the summary is true exactly when the exit code is 0.
- `error` is `null` or `{"code", "message", "httpStatus"?}`. Branch on `code`;
  the message is for people.
- An error before any link runs (a bad flag, no links, an unreadable config)
  prints only a summary with `links` 0.

## Link fields

| Field | Meaning |
|---|---|
| `url` | The link as given. |
| `site` | Handler that took it; absent for `unsupported_url`. |
| `album`, `kind` | Album or creator name, and `host` or `creator`. Absent when the link never resolved. |
| `status` | `done`, `partial`, `failed`, `interrupted` or `skipped` (see below). |
| `files` | Files this link set out to fetch, after the skips below. |
| `downloaded`, `present`, `failed` | Of those: fetched now, already complete on disk, failed. |
| `duplicates` | Files skipped because an earlier link of the run already had them. |
| `stoppedEarly` | Present and true when `--new` stopped a creator listing at posts an earlier run listed. |
| `notFoundRuns`, `notFoundSince` | On a link that was not found: how many runs in a row it has not been found, this one included, and since when. Kept in the [state](state.md); reset once the link works again. |
| `before` | Files `--new` skipped because an earlier run fetched them. |
| `excluded` | Files outside `--since`, `--until` or `--type`. |
| `stateError` | Present when the state could not be updated; the downloads still count. |
| `owned` | Videos `--missing` found in the library. |
| `maybe` | Videos that resemble a library entry: `name`, `url` (their page), `like` (the entry) and `how`. Fetched only with `--maybe`. |
| `bytes` | Bytes written by this run. |
| `failures` | Files that failed: `name`, `path` (relative to the output directory), `error`. |
| `recordFailures` | Files that downloaded but whose source record could not be written: `name`, `path`, `error`. They count as downloaded. |
| `links` | On an expanded link, such as a forum post: the links it added to the run. Each comes after it as a `link` line of its own. |
| `notFollowed` | On an expanded link: links it held that no handler takes. They are not failures. |
| `planned` | With `--dry-run`: every file's `name`, its public page `url` when the site has one, planned `path` and `size`. With `--missing` this is the list of what you lack. |
| `elapsedSeconds` | Wall time for the link. |

| Status | `ok` | Meaning |
|---|---|---|
| `done` | true | Every file is present. |
| `partial` | false | Some files were fetched, some failed. |
| `failed` | false | The link could not be resolved, or every file failed. |
| `interrupted` | false | The run was stopped while this link was running. |
| `skipped` | false | Not started because the run was stopped. |

## Error codes

| `code` | Meaning |
|---|---|
| `invalid_args` | Bad flag, argument, link file line or layout pattern. |
| `config` | The config file could not be read. |
| `library` | `--missing` could not read the library (Stash or Cove unreachable, a folder that does not exist); one that fails stops the run. |
| `unsupported_url` | No handler matches the link. |
| `not_found` | The album, file or creator does not exist. |
| `auth_required` | A password, token or account is needed. |
| `rate_limited` | The site throttled the run. |
| `site_changed` | The site's pages or API no longer match the handler. |
| `transport` | A request failed; see `httpStatus`. |
| `interrupted` | The run was stopped. |
| `error` | Anything else; read `message`. |

## Other commands

`spolia sync --format json` writes the same link lines and summary as a
download run (`"command":"download"`).

`spolia doctor --format json` writes one envelope whose result lists the
checks; `ok` is false, and the exit code 1, when any failed:

```json
{"formatVersion":1,"command":"doctor","type":"result","ok":true,"result":[{"name":"config","ok":true,"detail":"/home/me/.config/spolia/config.yaml"},{"name":"login pornnerd","ok":true,"detail":"the members area accepted the login"}],"error":null}
```

`spolia following --format json` lists the follow list. With `--unfollowed` it lists what an AI app took off
it, each with the time in `unfollowed`:

```json
{"formatVersion":1,"command":"following","type":"result","ok":true,"result":[{"url":"https://kemono.cr/patreon/user/1","added":"2026-12-18T10:00:00Z","lastDone":"2026-12-18T11:00:00Z"}],"error":null}
```
