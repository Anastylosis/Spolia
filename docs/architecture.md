# Architecture

This document describes Spolia internals for contributors. For user-facing commands, see [usage.md](usage.md). For adding a site, see [CONTRIBUTING.md](../CONTRIBUTING.md).

## Overview

```text
cmd/spolia/             CLI: flags, config, link input, display, JSON lines, --missing
  |
internal/run/           one queue per site, sites in parallel, shared connection cap,
  |                     file dedupe across links, the --missing filter hook
  |-- site.Match()      picks the handler for each link
  |-- Site.Resolve()    link -> Album
  |-- engine.Run()      Album -> files on disk

site/
  |-- site.go           Site interface, Album, File, Post, typed errors
  |-- registry.go       global site registry
  |-- all/              imports every handler
  |-- kit/              shared HTTP helpers for handlers
  |-- sitetest/         fixture server and contract checks for handler tests
  |-- template/         host and creator templates to copy
  |-- <name>/           one handler per site

engine/                 concurrency, rate limits, retries, resume, records
layout/                 file -> path under the output directory
record/                 the .spolia.json source record
internal/input/         link files and per-link options
internal/library/       Stash, Cove and folder readers, and the matcher behind --missing
internal/config/        config file, environment, MSD fallbacks
```

## Site Registry

Site handlers register themselves at package init time:

```go
func init() { site.Register(&Gofile{}) }
```

`site/all` imports every handler package so their `init` functions run; the CLI
and other programs import `site/all`. At runtime:

```go
s := site.Match(rawURL)
```

`site.Match` iterates registered handlers and returns the first one whose `Match(url)` method accepts the URL.

## Site Interface

All handlers implement:

```go
type Site interface {
    Name() string
    Match(url string) bool
    Resolve(ctx context.Context, url string, opts Options) (*Album, error)
    DownloadRequest(ctx context.Context, file File) (*DownloadRequest, error)
    Limits() Limits
}
```

`Options` carries what the user gave for this one link: an album password,
whether to fetch previews instead of originals, and, with `--new`, a `Seen`
function that creator handlers use to stop listing at posts an earlier run
already listed (see [state.md](state.md)). `Limits` holds the site's default concurrency and its delays between
resolve and download requests.

One handler instance serves every URL it matches, and several links can be
resolved and downloaded at the same time. A handler must therefore keep
nothing from one `Resolve` for later: what `DownloadRequest` needs travels on
the `File` itself, in `File.Ref`.

`Resolve` turns a user URL into an `Album`:

```go
type Album struct {
    ID        string
    Name      string
    URL       string
    Kind      Kind // KindHost, KindCreator (KindStudio is reserved)
    Files     []File
    PostLinks []string
}
```

Each `File` carries:

| Field | Meaning |
|---|---|
| `ID` | Stable identifier on the site. Never a signed or expiring link. |
| `Name` | Filename to save as; the engine sanitises it. |
| `Size` | Exact bytes, or `-1` when unknown. |
| `URL` | The file's public page, or its post's page. Never used to download. |
| `Folder` | `/`-separated path inside the album, for hosts with nested folders. |
| `Post` | For creator pages: the post's ID, title, page URL, text and date. |
| `Ref` | Handler-private data for `DownloadRequest`, such as a resolved link. Never shown or written to disk. |

A handler can also implement `site.Expander`, for pages that only point at
files elsewhere, such as a forum post. Its `Expand` returns the page's links
and, in `Expansion.Album`, the files the page's own site serves. The run
expands such links before anything else, then queues each link found to its
own handler, as if the user had given it; see [A Run](#a-run).

`DownloadRequest` turns a `File` into a final HTTP request. This split lets handlers defer short-lived URL signing until the download starts.

## Engine

The engine is site-agnostic:

1. Works out every file's path with `layout`, making names unique in the album.
2. Writes `post-links.txt` when `Album.PostLinks` is populated.
3. Applies concurrency and download delay defaults from `Limits()`.
4. Starts one worker per file, limited by concurrency and, when set, by the
   `Gate` the run shares across every site.
5. Calls `site.DownloadRequest` just before each download.
6. Downloads to `.part`, resumes when possible, then renames to the final path.
7. Writes the file's source record (`record`), unless records are off.

`Run` returns a `Result` with counts and failures; `Download` is the same
returning only an error. The engine does not parse site HTML/API responses and
does not know about site credentials.

## A Run

`internal/run` takes the links of one invocation. It groups them by handler;
each handler's links run one after another, paced by its `ResolveDelay`, and
different handlers run at the same time. Before downloading a link it drops
files an earlier link of the run already had (same handler and `File.ID`) and,
with `--missing`, calls the filter that compares videos against the library.

Links whose handler expands them (`site.Expander`) are expanded first, one
after another and paced like resolves. The expanded link's result comes first,
listing the links it added (`Links`) and those no handler takes or that would
need expanding again (`NotFollowed`, never followed and never a failure). Its
own files, if any, follow as a link with the album already resolved, then each
link found, with the parent's options except its password.

## Config Flow

`internal/config` starts with built-in defaults, including the user's Downloads
directory, then loads YAML from the platform config path and applies environment
overrides. Download paths support `~`, normal environment variables, and the
special `${XDG_DOWNLOAD_DIR}` value.

Current precedence:

```text
CLI flags > environment variables > config file > built-in defaults
```

The CLI applies site-specific config after URL matching:

```go
applySiteConfig(s, cfg)
```

Today this wires `sites.gofile.account_token` into the Gofile handler. Future site credentials should follow the same pattern: config owns parsing and precedence, site handlers expose small setters for resolved values.

## Typed Errors

Handlers should wrap the typed errors from `site/site.go`:

| Error | Use when |
|---|---|
| `site.ErrNotFound` | URL, album, folder, or file does not exist. |
| `site.ErrAuthRequired` | Password, token, premium account, or another credential is required. |
| `site.ErrRateLimited` | The remote site returns throttling or anti-abuse responses. |
| `site.ErrSiteChanged` | Parsing failed because HTML/API shape changed. |

The CLI maps these to shorter user-facing messages.

## Handler Guidelines

- Prefer structured APIs over HTML scraping when available.
- Keep expiring CDN URLs out of persistent `Album.Files` when they can be regenerated later.
- Carry per-resolve data such as download links in `File.Ref`, never on the handler.
- Preserve original filenames where possible; the engine sanitizes filesystem names.
- Keep tokens out of logs and test fixtures.
- Unit tests must not depend on the live network. Use `httptest` and fixtures.
- Live network tests belong behind the `integration` build tag.

## Adding a Site

See [CONTRIBUTING.md](../CONTRIBUTING.md#adding-a-site-handler): copy a template
from `site/template/`, register it in `site/all`, and test it with `sitetest`.
