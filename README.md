# Spolia

[![CI](https://github.com/Anastylosis/Spolia/actions/workflows/ci.yml/badge.svg)](https://github.com/Anastylosis/Spolia/actions/workflows/ci.yml)
[![codecov](https://codecov.io/gh/Anastylosis/Spolia/branch/master/graph/badge.svg)](https://codecov.io/gh/Anastylosis/Spolia)
[![Release](https://img.shields.io/github/v/release/Anastylosis/Spolia)](https://github.com/Anastylosis/Spolia/releases/latest)
[![License](https://img.shields.io/github/license/Anastylosis/Spolia)](LICENSE)

*Spolia: stones taken from older buildings and reused in new ones.*

Spolia was called MSD (Multi Site Downloader) until v0.3.0. See [Renamed from MSD](docs/configuration.md#renamed-from-msd) if you used it under that name.

Spolia resolves supported album, folder, creator, and post URLs into downloadable files, then downloads them concurrently with resume support. It is meant for public links first, while still allowing optional site credentials when a site blocks guest access or requires an account token.

## Features

- **Many sites**: Bunkr, CoomerFans, Cyberdrop, Cyberfile, Erome, Filester, Gofile,
  GoonBox, Instagram, Kemono/Coomer/Pawchive, Pixeldrain, Porn Nerd Network (93 studio
  sites, with your membership), Redgifs, SimpCity, and Turbo with old Saint links.
  [docs/sites.md](docs/sites.md) has the link shapes and what each site needs.
- **Many links at once**: from the command line or a file; different sites download in
  parallel, and interrupted downloads resume.
- **Only what is new**: `--new` skips what an earlier run fetched, even after you moved
  it; `follow` and `sync` keep a list of creators up to date.
- **Only what you are missing**: `--missing` compares with your
  [Stash](https://stashapp.cc), [Cove](https://yourcove.net) or a folder first.
- **Source records**: a small file beside each download says where it came from.

## Install

```bash
brew install anastylosis/tap/spolia                              # macOS / Linux
yay -S spolia                                                    # Arch (AUR)
docker run --rm ghcr.io/anastylosis/spolia:latest --help         # Docker
go install github.com/Anastylosis/Spolia/cmd/spolia@latest       # from source, Go 1.26+
```

Binaries for Linux, macOS and Windows, plus `.deb` and `.rpm` packages, are on the
[releases page](https://github.com/Anastylosis/Spolia/releases/latest).
[docs/install.md](docs/install.md) has step-by-step commands for each.

## Quick start

```bash
spolia --dry-run 'https://pixeldrain.com/l/<id>'     # see what would be downloaded
spolia 'https://pixeldrain.com/l/<id>'               # into Downloads/pixeldrain/<album>/
spolia -o downloads 'https://pawchive.pw/patreon/user/11111111'
spolia -i links.txt                                  # one link per line
spolia --password 'album-password' 'https://gofile.io/d/<id>'
```

Fetch only what is new, or follow creators and sync them on a
[schedule](docs/background.md):

```bash
spolia --new -i creators.txt
spolia follow 'https://kemono.cr/patreon/user/<id>'
spolia sync
```

Fetch only the videos your Stash, Cove or video folder does not have yet:

```bash
spolia --missing=cove 'https://bunkr.cr/a/<id>'
spolia --missing=all 'https://bunkr.cr/a/<id>'        # every Stash and Cove in your config
spolia --missing=~/Videos --dry-run 'https://filester.si/f/<slug>'
```

Existing complete files are skipped, and partial ones are resumed. Where files go, and how to
change it, is in [output behavior](docs/usage.md#output-behavior).

## Configuration

Spolia runs without a config file. `spolia config init` writes a commented one for a
download folder, your library or a login, and `spolia doctor` checks it. No key is needed
to start: guest access is tried first, and a site that wants more says so.
[docs/configuration.md](docs/configuration.md) has every key.

## With an AI app

`spolia mcp` lets an AI app such as Claude Desktop preview and download for you, without
replacing or deleting a file:

```bash
claude mcp add spolia -- spolia mcp      # Claude Code; see the docs for other apps
```

[docs/mcp.md](docs/mcp.md#quick-start) has the setup and what the AI gets to see.

## Documentation

| Document | Contents |
|---|---|
| [docs/install.md](docs/install.md) | Every install method, step by step |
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

## License

Copyright (C) 2026 Wasylq

Licensed under [GPL-3.0-only](LICENSE).
