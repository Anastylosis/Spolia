# Security Policy

## Credentials

Spolia handles credentials in one place:

- **Site account tokens** — some sites (e.g. Gofile) accept an optional account token to unlock content that guest access cannot reach
- **Site logins** — `logins:` in the config holds memberships (the Porn Nerd Network). The password can sit in the config itself, in an environment variable, or in a separate file; with none, Spolia asks on the terminal. Spolia sends a login only over https to that site's own hosts and never logs or records it. A config with a password in it should be `chmod 600`.
- **Album passwords** — `spolia follow --password` keeps the password with the link in the [state](docs/state.md), since every sync needs it. Spolia makes a new state file readable by you alone; `chmod 600` one that an older version made.
- **Browser cookies** — `--cookies` / `cookies:` files carry your logged-in sessions (Instagram needs one). Spolia sends each site only the cookies for its own domain, and never logs or records them. Treat the file like a password: `chmod 600`, and export a fresh one rather than keeping old sessions around.

### Best practices

- Use the `SPOLIA_GOFILE_TOKEN` (or `GOFILE_TOKEN`) environment variable instead of putting your token in `config.yaml`. Config files on disk are readable by any process running as your user.
- Never commit `config.yaml` to version control. The `.gitignore` does not cover it since it lives outside the repo (XDG config directory), but be careful if you copy it into the project.

## AI apps

`spolia mcp` lets an AI app start downloads. Names and texts from the sites reach that AI and may try to steer it, so the server takes only links of supported sites, never replaces or deletes a file, never fetches from local addresses, redirects included (behind a proxy it can judge only the name), and offers no tool for passwords, cookies, folders or the config. Changing the follow list is off until `mcp.allow` in the config names `follow`, and then takes a preview first. Known secrets, and parts of links that could be one, are removed from its answers. See [docs/mcp.md](docs/mcp.md).

## Network

Spolia downloads from live, untrusted third-party file-hosting sites: it resolves album/folder/creator/post pages into file lists, then fetches the resulting (often signed, short-lived) CDN links directly to disk. Every URL and filename involved originates from a site Spolia does not control.

Spolia makes outbound HTTP requests only to:

- The site you point it at (album/folder/creator/post pages and their CDN hosts)
- Optionally, the site's own API if a site requires it to enumerate content (e.g. Redgifs)

No data is sent to any analytics services, or any other third party.

## Reporting a vulnerability

If you find a security issue, please open a GitHub issue or email the maintainer directly. There is no bug bounty program.
