# Configuration

Spolia can run without a config file. Config is useful when you want persistent defaults, an output directory, slower request pacing, or optional site credentials.

## Location

| Platform | Path |
|---|---|
| Linux | `~/.config/spolia/config.yaml` |
| macOS | `~/Library/Application Support/spolia/config.yaml` |
| Windows | `%APPDATA%\spolia\config.yaml` |

Create one from the template:

```bash
mkdir -p ~/.config/spolia
spolia config init       # writes the starter config where Spolia looks for it
# or: cp config.example.yaml ~/.config/spolia/config.yaml
chmod 600 ~/.config/spolia/config.yaml
```

## Precedence

Highest priority wins:

1. CLI flags
2. Environment variables
3. Config file
4. Built-in defaults

Site credentials follow the same rule. A configured key is optional; Spolia still tries the no-key/guest path when no key is present.

## Full Example

```yaml
download_dir: ${XDG_DOWNLOAD_DIR}
concurrency: 3
request_delay: 1s
no_resume: false

sites:
  gofile:
    account_token: ""
```

## Keys

| Key | Type | Default | Description |
|---|---|---|---|
| `download_dir` | string | user Downloads directory | Default output directory. CLI: `--output`. Env: `SPOLIA_DOWNLOAD_DIR`. |
| `concurrency` | int | site default | Max concurrent downloads. CLI: `--concurrency`. Env: `SPOLIA_CONCURRENCY`. |
| `max_connections` | int | 8 | Max downloads at once across all sites. CLI: `--max-connections`. |
| `request_delay` | duration | site default | Delay between download requests. CLI: `--request-delay`. |
| `no_resume` | bool | false | Disable `.part` resume behavior. CLI: `--no-resume`. |
| `layout.host` | string | `{site}/{album}/{folder}/{file}` | Where file host downloads go. CLI: `--layout` sets both patterns. See [usage.md](usage.md#output-behavior). |
| `layout.studio` | string | `{site}/{album}/{folder}/{file}` | Where studio downloads go. |
| `logins.<handler>` | map | none | A site membership: `username` and `password`, or `username` with `password_env`, or `credentials_file` (username on line 1, password on line 2). Without one, Spolia asks on the terminal. See [sites.md](sites.md#porn-nerd-network). |
| `layout.creator` | string | `{site}/{creator}/{file}` | Where creator page downloads go. |
| `library.source` | string or list | cove if `library.cove.url` is set, else stash, else every server in `library.servers` | What a bare `--missing` compares against: `stash`, `cove`, a name from `library.servers`, a folder path, `all` for every server, or a list of these. |
| `library.stash.url`, `library.stash.api_key_env` | string | empty | Stash server, and the name of the environment variable holding its API key. |
| `library.cove.url`, `library.cove.username` | string | empty | Cove server and user. |
| `library.cove.password_env`, `library.cove.api_token_env` | string | empty | Names of the environment variables holding the Cove password, or an API token (used when no username is set). |
| `library.servers.<name>` | map | none | One more Stash or Cove, for `--missing=<name>`: `type` (`stash` or `cove`) and `url`, then `api_key_env` for a Stash, or `username` with `password_env`, or `api_token_env`, for a Cove. See [Several libraries](usage.md#several-libraries). |
| `cookies` | list of paths | none | `cookies.txt` files exported from your browser, for sites that need your login. CLI: `--cookies`. |
| `state` | path | see [state.md](state.md) | The state database `--new` reads. CLI: `--state`. |
| `records` | bool | true | Write a `.spolia.json` source record beside each file. CLI: `--no-records`. |
| `mcp.allow` | list | none | What an AI app may do beyond looking and downloading: `follow` lets it change the follow list. See [mcp.md](mcp.md#changing-the-follow-list). |
| `sites.gofile.account_token` | string | empty | Optional Gofile account token. Env: `SPOLIA_GOFILE_TOKEN`, `GOFILE_TOKEN`. |

`download_dir` supports `~`, `$HOME`, normal environment variables, and the
special `${XDG_DOWNLOAD_DIR}` variable. On Linux, `${XDG_DOWNLOAD_DIR}` reads
`user-dirs.dirs` so localized Downloads folders are respected. If no XDG
download directory is configured, Spolia falls back to `~/Downloads`.

Go duration strings are accepted for `request_delay`, for example:

```yaml
request_delay: 500ms
request_delay: 2s
request_delay: 1m
```

## Environment Variables

| Variable | Purpose |
|---|---|
| `SPOLIA_DOWNLOAD_DIR` | Default download directory. |
| `SPOLIA_CONCURRENCY` | Default concurrent download count. |
| `SPOLIA_GOFILE_TOKEN` | Preferred Gofile account token variable. |
| `GOFILE_TOKEN` | Alternate Gofile account token variable. |

## Gofile Token Behavior

Gofile is designed to work without a provided token where possible.

Resolution order:

1. `SPOLIA_GOFILE_TOKEN`
2. `GOFILE_TOKEN`
3. `sites.gofile.account_token`
4. cached guest/account token at `~/.config/spolia/gofile_token.json`
5. automatic account creation

If all no-key paths fail because Gofile blocks guest access from the current network or content requires a premium account, Spolia returns an authentication or rate-limit error.

## Credential Safety

- Prefer env vars for short-lived or shared systems.
- If storing credentials in YAML, set file permissions to owner-only where possible.
- Do not commit your real `config.yaml`.
- Debug logs should not print configured token values.

## Renamed from MSD

Spolia was called MSD until v0.3.0. Settings from MSD keep working for now:

- If `spolia/config.yaml` does not exist, Spolia reads the old `msd/config.yaml` from the same directory and prints a notice. Move the file to silence it.
- `MSD_DOWNLOAD_DIR`, `MSD_CONCURRENCY` and `MSD_GOFILE_TOKEN` are read when the `SPOLIA_` variable is not set, with a notice.
- The cached Gofile guest token is not carried over; Spolia fetches a new one.
- Downloads now go under a `{site}/` directory. Files MSD put in `{album}/` are
  not found there, so they would be downloaded again. To keep using MSD's
  folders, set the old shape:

  ```yaml
  layout:
    host: "{album}/{file}"
    creator: "{album}/{file}"
  ```
