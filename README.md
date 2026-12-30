# Spolia

[![CI](https://github.com/Anastylosis/Spolia/actions/workflows/ci.yml/badge.svg)](https://github.com/Anastylosis/Spolia/actions/workflows/ci.yml)
[![Go Report Card](https://goreportcard.com/badge/github.com/Anastylosis/Spolia)](https://goreportcard.com/report/github.com/Anastylosis/Spolia)
[![codecov](https://codecov.io/gh/Anastylosis/Spolia/branch/master/graph/badge.svg?token=JZM3FGDXL0)](https://codecov.io/gh/Anastylosis/Spolia)

*Spolia: stones taken from older buildings and reused in new ones.*

Spolia was called MSD (Multi Site Downloader) until v0.3.0. See [Renamed from MSD](docs/configuration.md#renamed-from-msd) if you used it under that name.

Spolia resolves supported album, folder, creator, and post URLs into downloadable files, then downloads them concurrently with resume support. It is meant for public links first, while still allowing optional site credentials when a site blocks guest access or requires an account token.

## Supported Sites

| Site | URL shape | Notes |
|---|---|---|
| Bunkr | `https://bunkr.cr/a/<id>`, `https://bunkr.cr/f/<id>` | Public albums and single files with signed CDN links. |
| CoomerFans | `https://coomerfans.com/u/<service>/<id>/<name>`, `https://coomerfans.com/p/<post>/<id>/<service>` | Creator pages and single posts. Writes `post-links.txt`. |
| Cyberdrop | `https://cyberdrop.cr/a/<id>`, `https://cyberdrop.cr/f/<id>` | Public albums and single files with signed CDN links. |
| Cyberfile | `https://cyberfile.me/folder/<id>/<name>`, `https://cyberfile.me/<id>` | Public folders, with their subfolders, and single files. |
| Erome | `https://www.erome.com/a/<id>`, `https://www.erome.com/<username>` | Albums and user profiles. Writes `post-links.txt` for profiles. |
| Filester | `https://filester.me/f/<slug>`, `https://filester.me/d/<slug>` (also `filester.sh`, `filester.si`, `filester.gg`) | Public folders, with their subfolders, and single files. |
| Gofile | `https://gofile.io/d/<id>` | Guest mode by default. Uses a configured token if provided. |
| GoonBox | `https://goonbox.cr/a/<id>`, `https://goonbox.cr/img/<id>`, `https://goonbox.cr/u/<username>` | Image albums, single images and user pages. Takes old JPG (`jpg7.cr` and earlier) album and image links. |
| Instagram | `https://www.instagram.com/<username>/`, `https://www.instagram.com/reel/<shortcode>/` | Profile media and direct reels; needs your login cookies (`--cookies`). Writes `post-links.txt`; profile filenames use `YYMMDD_<shortcode>.ext` (`_N` for each item of a carousel), reel filenames `YYMMDD_reel_<shortcode>.ext`. |
| Kemono/Coomer/Pawchive | `https://kemono.cr/<service>/user/<id>`, `https://coomer.st/<service>/user/<id>`, `https://pawchive.pw/<service>/user/<id>`; add `/post/<id>` for one post | Creator archives and single posts. Writes `post-links.txt`. |
| Pixeldrain | `https://pixeldrain.com/l/<id>`, `https://pixeldrain.com/u/<id>` | Public lists and single files. |
| Porn Nerd Network (93 studio sites) | `https://www.wickedsexymelanie.com/members/new/` and the other network sites | Studio: your membership's scenes and photo sets, with your login (`logins.pornnerd`). |
| Redgifs | `https://www.redgifs.com/users/<username>`, `https://www.redgifs.com/niches/<slug>` | Public user and niche feeds via Redgifs API. Writes `post-links.txt`; filenames use `YYYYMMDD_username_id.ext`. |
| SimpCity | `https://simpcity.cr/threads/<thread>/page-<n>#post-<id>`, `https://simpcity.cr/posts/<id>/` | One forum post: every link in it goes to the handler of its host, and the post's own attachments are downloaded. Needs your login cookies (`--cookies`). |
| Turbo (and Saint) | `https://turbo.cr/a/<id>`, `https://turbo.cr/d/<id>`, `https://saint2.su/embed/<id>` | Public albums and single files with signed CDN links. Takes old Saint links (`saint2.su`, `saint2.cr`, `saint.to`, `turbovid.cr`). |

See [docs/sites.md](docs/sites.md) for per-site behavior, limits, and authentication notes.

## Install

Pick one install route. Homebrew and the Linux packages are the easiest to keep up to date, pre-built release binaries need nothing installed, Docker is useful for isolated runs, and source builds are best for development.

### Homebrew (macOS and Linux)

```bash
brew install anastylosis/tap/spolia
```

### Option 1: pre-built binary

Download the archive for your platform from the [latest release](https://github.com/Anastylosis/Spolia/releases/latest), extract it, and put `spolia` on your `PATH`.

Asset names follow this pattern:

```text
spolia-<version>-<os>-<arch>.tar.gz
spolia-<version>-windows-amd64.zip
```

Release builds currently target:

| OS | Architectures |
|---|---|
| Linux | `amd64`, `arm64` |
| macOS | `amd64`, `arm64` |
| Windows | `amd64` |

Linux example:

```bash
VERSION=$(curl -sIL -o /dev/null -w '%{url_effective}' https://github.com/Anastylosis/Spolia/releases/latest | sed 's|.*/||')
ARCH=amd64

curl -LO "https://github.com/Anastylosis/Spolia/releases/download/${VERSION}/spolia-${VERSION}-linux-${ARCH}.tar.gz"
tar xzf "spolia-${VERSION}-linux-${ARCH}.tar.gz"
sudo install -m 0755 spolia /usr/local/bin/spolia
spolia --version
```

macOS example:

```bash
VERSION=$(curl -sIL -o /dev/null -w '%{url_effective}' https://github.com/Anastylosis/Spolia/releases/latest | sed 's|.*/||')
ARCH=arm64    # use amd64 for Intel Macs

curl -LO "https://github.com/Anastylosis/Spolia/releases/download/${VERSION}/spolia-${VERSION}-darwin-${ARCH}.tar.gz"
tar xzf "spolia-${VERSION}-darwin-${ARCH}.tar.gz"
sudo install -m 0755 spolia /usr/local/bin/spolia
spolia --version
```

Windows PowerShell example:

```powershell
$Version = (Invoke-RestMethod -Uri "https://api.github.com/repos/Anastylosis/Spolia/releases/latest").tag_name

Invoke-WebRequest -Uri "https://github.com/Anastylosis/Spolia/releases/download/$Version/spolia-$Version-windows-amd64.zip" -OutFile spolia.zip
Expand-Archive -Path spolia.zip -DestinationPath .

New-Item -ItemType Directory -Force -Path "$env:USERPROFILE\bin" | Out-Null
Move-Item -Force spolia.exe "$env:USERPROFILE\bin\spolia.exe"
[Environment]::SetEnvironmentVariable("Path", "$env:Path;$env:USERPROFILE\bin", "User")
```

Restart the shell after changing `PATH`, then run:

```powershell
spolia --version
```

### Option 2: Linux packages

Each tagged release publishes `.deb` and `.rpm` packages.

```bash
TAG=$(curl -sIL -o /dev/null -w '%{url_effective}' https://github.com/Anastylosis/Spolia/releases/latest | sed 's|.*/||')
VERSION=${TAG#v}
ARCH=amd64

# Debian / Ubuntu
curl -LO "https://github.com/Anastylosis/Spolia/releases/download/${TAG}/spolia_${VERSION}_${ARCH}.deb"
sudo dpkg -i "spolia_${VERSION}_${ARCH}.deb"

# Fedora / RHEL
curl -LO "https://github.com/Anastylosis/Spolia/releases/download/${TAG}/spolia-${VERSION}-1.x86_64.rpm"
sudo rpm -i "spolia-${VERSION}-1.x86_64.rpm"
```

Arch Linux:

```bash
yay -S spolia
```

### Option 3: Docker

```bash
docker pull ghcr.io/anastylosis/spolia:latest
docker run --rm ghcr.io/anastylosis/spolia:latest --help
```

For real downloads, mount an output directory:

```bash
docker run --rm \
  --user "$(id -u):$(id -g)" \
  -v "$PWD/downloads:/data" \
  -w /data \
  ghcr.io/anastylosis/spolia:latest \
  'https://pixeldrain.com/l/<id>'
```

See [docs/docker.md](docs/docker.md) for config mounts, credentials, image tags, and troubleshooting.

### Option 4: build from source

Requires Go 1.26.12 or newer, matching the `go` directive in [go.mod](go.mod).

```bash
git clone https://github.com/Anastylosis/Spolia
cd Spolia
make build
./spolia --version
```

Or install directly:

```bash
go install github.com/Anastylosis/Spolia/cmd/spolia@latest
```

## Quick Start

Preview what would be downloaded:

```bash
spolia --dry-run 'https://pixeldrain.com/l/<id>'
```

Download into your Downloads folder, under `pixeldrain/<album>/`:

```bash
spolia 'https://pixeldrain.com/l/<id>'
```

Choose an output directory:

```bash
spolia -o downloads 'https://pawchive.pw/patreon/user/11111111'
```

Download multiple URLs in one run. Different sites download in parallel:

```bash
spolia -o downloads \
  'https://pixeldrain.com/l/<id>' \
  'https://filester.si/f/<slug>'
```

Or keep the links in a file, one per line, with an optional `password=` after
the URL:

```bash
spolia -i links.txt
```

Fetch only what is new since the last run, even after you moved the files:

```bash
spolia --new -i creators.txt
```

Or follow links and sync them on a schedule:

```bash
spolia follow 'https://kemono.cr/patreon/user/<id>'
spolia sync
```

Check your setup, and write a starter config:

```bash
spolia config init
spolia doctor
```

Fetch only the videos your Stash, Cove or video folder does not have yet:

```bash
spolia --missing=cove 'https://bunkr.cr/a/<id>'
spolia --missing=~/Videos --dry-run 'https://filester.si/f/<slug>'
```

Let an AI app such as Claude Desktop preview and download for you, without
replacing or deleting a file ([quick start](docs/mcp.md#quick-start)):

```bash
claude mcp add spolia -- spolia mcp
```

Use a password for protected albums:

```bash
spolia --password 'album-password' 'https://gofile.io/d/<id>'
```

Use a Gofile token when available:

```bash
SPOLIA_GOFILE_TOKEN='your-token' spolia 'https://gofile.io/d/<id>'
```

Or place it in `config.yaml`:

```yaml
sites:
  gofile:
    account_token: your-token
```

Keys are optional. Spolia tries guest/no-key access first unless a token is provided. If a site rejects anonymous access, Spolia reports an authentication or rate-limit error instead of requiring credentials up front.

## Output Layout

Downloads go under the configured output directory. By default, Spolia uses the user's Downloads directory; `--output`, `SPOLIA_DOWNLOAD_DIR`, or `download_dir` can override it. If the site provides an album/archive name, Spolia creates a sanitized subdirectory:

```text
downloads/
  kemono-patreon-creator/
    2026-03-18 - Post Title - 33333333 - 01 - file.jpg
    post-links.txt
```

Files are written to `.part` paths first, then renamed after completion. Existing complete files are skipped. Existing partial files are resumed unless `--no-resume` is set.

For creator/archive sites that expose source posts, Spolia writes `post-links.txt` beside the downloaded files.

## Config File

Optional YAML config lives at:

| Platform | Path |
|---|---|
| Linux | `~/.config/spolia/config.yaml` |
| macOS | `~/Library/Application Support/spolia/config.yaml` |
| Windows | `%APPDATA%\spolia\config.yaml` |

Write a starter config with `spolia config init`, or start from [config.example.yaml](config.example.yaml):

```bash
mkdir -p ~/.config/spolia
cp config.example.yaml ~/.config/spolia/config.yaml
chmod 600 ~/.config/spolia/config.yaml
```

`download_dir` supports `~`, `$HOME`, environment variables, and `${XDG_DOWNLOAD_DIR}` for the platform Downloads folder.

Precedence, highest first:

1. CLI flags
2. Environment variables
3. Config file
4. Built-in defaults

See [docs/configuration.md](docs/configuration.md) for every config key and credential source.

## Documentation

| Document | Contents |
|---|---|
| [docs/usage.md](docs/usage.md) | CLI flags, examples, output behavior, and troubleshooting |
| [docs/json-output.md](docs/json-output.md) | `--format json` lines for scripts |
| [docs/mcp.md](docs/mcp.md) | `spolia mcp` for AI apps: tools, setup, what the AI sees |
| [llm/](llm/README.md) | A skill so Claude, Codex, Grok or a local model can run Spolia for you |
| [docs/configuration.md](docs/configuration.md) | Config file reference, environment variables, credential precedence |
| [docs/sites.md](docs/sites.md) | Supported sites, URL patterns, site-specific notes |
| [docs/state.md](docs/state.md) | What Spolia remembers between runs, and how `--new` uses it |
| [docs/records.md](docs/records.md) | The `.spolia.json` source record written beside each file |
| [docs/background.md](docs/background.md) | Periodic background runs on Linux, macOS, and Windows |
| [docs/docker.md](docs/docker.md) | Docker image tags, volumes, config, credentials |
| [docs/architecture.md](docs/architecture.md) | Internal design for contributors |
| [CONTRIBUTING.md](CONTRIBUTING.md) | Development workflow and adding site handlers |

## Development

```bash
make test
make lint
```

Live integration tests use real target sites and are intentionally manual:

```bash
make smoke
make smoke-one SITE=pixeldrain
```

Gofile live smoke tests may require `SPOLIA_GOFILE_TOKEN`, `GOFILE_TOKEN`, or `sites.gofile.account_token` depending on the network and content.

## Troubleshooting

**No site handler matches URL**: check [docs/sites.md](docs/sites.md) for supported URL shapes.

**Authentication required**: the URL may need a password, account token, premium account, or the site may be blocking guest access.

**Rate limited**: wait and retry with lower concurrency or a longer request delay.

**Site structure changed**: the target site changed its HTML/API. Run with `-d` and open an issue with the URL shape and error.

## License

Copyright (C) 2026 Wasylq

[GPL-3.0-only](LICENSE).
