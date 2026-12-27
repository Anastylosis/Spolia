# Contributing

This project is library-first: site-specific behavior lives under `site/<name>/`, while `cmd/spolia/` is a thin CLI wrapper around the shared engine.

## Development

Run the default checks before sending changes:

```bash
make test
make lint
```

For a smaller loop:

```bash
go test ./site/<name> ./engine
```

Live integration tests use the `integration` build tag:

```bash
make smoke
make smoke-one SITE=<name>
```

Links on file hosts die, so a live test reads its sample from
`SPOLIA_SAMPLE_<SITE>` (for example `SPOLIA_SAMPLE_PIXELDRAIN`) and skips,
saying so, when there is none. Keep your samples in `smoke.env` in the repo
root, one `SPOLIA_SAMPLE_<SITE>=<link>` per line; it is git-ignored and
`make smoke` loads it. Bunkr has a built-in sample. Kemono, Coomer and Pawchive find a
live creator through their own API. Instagram needs
`SPOLIA_SAMPLE_INSTAGRAM_COOKIES`, a `cookies.txt` with an Instagram login, SimpCity needs `SPOLIA_SAMPLE_SIMPCITY`, a post link, and `SPOLIA_SAMPLE_SIMPCITY_COOKIES`, its login, and the Porn Nerd Network needs `SPOLIA_SAMPLE_PORNNERD_LOGIN`, its credentials file.

Do not make unit tests depend on the network. Use `httptest` and fixtures for normal tests.

## Adding a Site Handler

A handler is one package under `site/<name>/`. It turns a link into an album
of files and each file into a download request; the engine, the layout, the
records, `--missing` and the CLI do everything else. Most of a handler is
parsing the site.

There are two kinds, each with a template to copy:

| Kind | For | Template |
|---|---|---|
| File host | Albums, folders and single files (Bunkr, Gofile, Pixeldrain) | `site/template/host` |
| Creator page | A creator's posts and the files in them (Kemono, Instagram) | `site/template/creator` |

Pages that only point at files elsewhere, such as forum posts, are expanded
instead: the handler also implements `site.Expander`, returning the page's
links and, in `Expansion.Album`, any files the page's own site serves. The run
gives each link to its own handler. `site/simpcity` is the example.

Studios with members' areas are the third kind (`site.KindStudio`), with the
user's own login. `site/pornnerd` is the example: it takes its login through a
`SetLogin(user, password string)` method, which the CLI calls with
`logins.<handler>` from the config, sends it only over https to its own hosts,
and never puts it in a file's ID, name, URL or Ref. A studio handler should also have
`CheckLogin(ctx context.Context) error`, one cheap request that proves the
login works; `spolia doctor` calls it.

### Steps

1. Copy the template: `cp -r site/template/host site/<name>`. Rename the
   package, the type, `Name()` (lowercase, it becomes the `{site}` folder) and
   the error prefixes.
2. Uncomment the registration, `func init() { site.Register(&<Type>{}) }`,
   and add the package to `site/all/all.go`. `site/all`'s test fails until
   you do.
3. Write `Match`, `Resolve` and `DownloadRequest` against the real site. Use
   `site/kit` for requests: it sends the site's headers, turns 404, 401, 403
   and 429 into the typed errors below, and decodes JSON and HTML.
4. Save a few real pages or API answers in `site/<name>/testdata/`, with
   anything personal removed, and serve them with `sitetest.Serve`. Point the
   handler at that server through its `BaseURL` and `HTTPClient` fields.
5. In the test of `Resolve`, call `sitetest.Contract(t, handler, album)`. It
   checks the rules below that a computer can check, and that every file gets
   a download request. When the download requests need endpoints your
   fixtures do not serve, call `sitetest.Album` instead.
6. Test `Match` with `sitetest.Matches`, and the error paths (missing album,
   password required).
7. Add an integration test behind `//go:build integration` when a stable
   public sample exists.
8. Add the site to [docs/sites.md](docs/sites.md) and to the table in the
   README.

### What Resolve returns

| Field | Rule |
|---|---|
| `Album.Name` | The album, folder or creator name. It becomes a folder. |
| `Album.Kind` | `site.KindHost` or `site.KindCreator`; it picks the layout. |
| `File.ID` | Stable on the site and unique in the album. Never a signed link. |
| `File.Name` | The site's filename. Creator handlers start it with the post date (`2006-01-02 - title - post ID - 01 - name`), as the template does. |
| `File.Size` | Exact bytes, or `-1` when unknown. Never 0. |
| `File.URL` | The file's public page, or its post's. Never a download link. |
| `File.Folder` | `/`-separated path inside the album, for hosts with nested folders. |
| `File.Post` | Creator handlers: the post's ID, title, page, text and date. |
| `File.Ref` | Anything `DownloadRequest` needs, such as a link from the listing. Never shown or written to disk. |
| `Album.PostIDs` | Creator handlers: every post listed, including posts without files. |
| `Album.StoppedEarly` | Creator handlers: set when `Options.Seen` ended the listing. |

### What Resolve receives

`site.Options` carries the user's choices for one link:

| Field | Handlers that use it |
|---|---|
| `Password` | Hosts with protected albums or folders. |
| `Thumbnails` | Creator handlers whose site has previews. Give previews their own `ID` (append `:thumbnail`) and name (` (thumbnail)` before the extension), so a preview never counts as the original. |
| `Seen` | Creator handlers that list newest first. After fetching each page, call `site.AllSeen(opts.Seen, ids)` with the page's post IDs; if true, set `Album.StoppedEarly` and stop. An empty album is then not an error. Never stop on a single seen post: pinned posts come first. The creator template shows it. |

The handler should return typed errors from `site/site.go` whenever possible:

| Error | Use when |
|---|---|
| `site.ErrNotFound` | URL, album, folder, or file does not exist. |
| `site.ErrAuthRequired` | Password, token, premium account, or other credential is required. |
| `site.ErrRateLimited` | The remote site returns rate-limit or anti-abuse throttling. |
| `site.ErrSiteChanged` | Parsing failed because the site structure changed. |

## Handler Guidelines

- Prefer structured APIs over scraping when available.
- Keep expiring CDN URLs out of `Album.Files`; resolve them in `DownloadRequest`.
- Fill `File.URL` with the file's stable public page when the site has one; never a CDN link.
- Carry per-resolve data such as download links in `File.Ref`, never on the handler: one instance serves several links at once.
- Return realistic `Limits()`: concurrency, resolve delay and download delay.
- Creator handlers set `Album.Kind` to `site.KindCreator` and fill `File.Post`.
- Preserve original filenames when possible; let the engine sanitize filesystem names.
- Keep auth tokens out of logs and tests.
- Put network-dependent tests behind the `integration` build tag.

## CLI Guidelines

- The CLI should translate typed site errors into actionable messages.
- Keep site-specific flags rare. Prefer config/env vars for credentials.
- `--dry-run` must resolve metadata only and never create downloads.
- Debug logging goes to stderr and should not interfere with stdout usage.

## Cutting a release

Releases are tagged with `vMAJOR.MINOR.PATCH`. Pushing the tag triggers `.github/workflows/release.yml`, which calls the org's reusable `go-release.yml` to run the tests, build the binaries and `.deb`/`.rpm` packages, and then **pauses for manual approval** in the `manual-smoke-gate` environment before publishing.

### Steps

```bash
git tag -a v0.5.0 -m "v0.5.0"
git push origin v0.5.0
```

Then go to the **Actions → Release** run on GitHub, open the pending `release` job, click *Review deployments*, tick `manual-smoke-gate`, and approve. Once `release` finishes, two jobs run automatically: `aur` publishes to the AUR (one retry on transient SSH failure), and `docker` builds and pushes the image to `ghcr.io`. Both are gated behind the same approval — `docker` depends on `release` via `needs`, and `aur` runs from the same job.

### What the release produces

| Artifact | Platforms |
|---|---|
| `.tar.gz` binaries | linux/amd64, linux/arm64, darwin/amd64, darwin/arm64 |
| `.zip` binary | windows/amd64 |
| `.deb` package | linux/amd64, linux/arm64 |
| `.rpm` package | linux/amd64, linux/arm64 |
| AUR `spolia` package | auto-published after release |
| Homebrew formula `anastylosis/tap/spolia` | rendered from `packaging/homebrew/spolia.rb` into the tap after release |
| Docker image (`ghcr.io/anastylosis/spolia`) | linux/amd64, linux/arm64 |

The `.deb`/`.rpm` packages are built by [nfpm](https://nfpm.goreleaser.com/) from `nfpm.yaml`. The AUR package is built from `packaging/aur/PKGBUILD`, with `pkgver` stamped from the tag before publishing.

The release also opens a linked GitHub Discussion in the **Announcements** category, seeded with the release body (`discussion-category` on the reusable workflow call; the category must exist or the release fails after the gate).

### Approver checklist

Before ticking `manual-smoke-gate` and approving:

- [ ] `make smoke` ran locally with every sample you have in `smoke.env`, and nothing FAILED. A SKIP is acceptable only for its printed reason (no sample, no Gofile token, no Instagram cookies, a file server unreachable from your network), and you know which handlers it leaves unchecked. CI cannot run these: they fetch live sites and are excluded from CI (`ci.yml` only vets the `integration` build tag, it does not run it).
- [ ] Any handler whose site changed markup this cycle was re-checked by hand.
- [ ] Release notes accurately describe the user-visible changes.

The gate is a **trust-me** check — nothing verifies that you actually ran the suite. Its only job is to force a pause-and-think before a release goes public.
