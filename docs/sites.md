# Supported Sites

This page lists the URL patterns Spolia currently recognizes and the important behavior for each site.

## Summary

| Site | Handler | URL patterns |
|---|---|---|
| Bunkr | `bunkr` | `/a/<id>`, `/f/<id>`, `/i/<id>`, `/v/<id>` on supported Bunkr hosts |
| CoomerFans | `coomerfans` | `/u/<service>/<id>/<name>`, `/p/<post>/<id>/<service>` |
| Cyberdrop | `cyberdrop` | `/a/<id>`, `/f/<id>`, `/e/<id>` |
| Cyberfile | `cyberfile` | `/folder/<id>`, `/<id>` |
| Erome | `erome` | `/a/<id>`, `/<username>`, `/<username>?t=posts` or `?t=reposts`, on any language subdomain |
| Filester | `filester` | `/f/<slug>` folders and `/d/<slug>` files on `filester.me`, `filester.sh`, `filester.si` and `filester.gg` |
| Gofile | `gofile` | `/d/<id>` |
| GoonBox | `goonbox` | `/a/<id>`, `/img/<id>`, `/u/<username>` |
| Instagram | `instagram` | `/<username>`, `/reel/<shortcode>` |
| Kemono/Coomer/Pawchive | `kemono` | `/<service>/user/<id>`, `/<service>/user/<id>/post/<id>` |
| Pixeldrain | `pixeldrain` | `/l/<id>`, `/u/<id>` |
| Porn Nerd Network (studio, 93 sites) | `pornnerd` | any link on a network site, e.g. `wickedsexymelanie.com/members/new/` |
| Redgifs | `redgifs` | `/users/<username>`, `/niches/<slug>` |
| SimpCity | `simpcity` | one post: `/threads/<thread>/page-<n>#post-<id>`, `/threads/<thread>/post-<id>`, `/posts/<id>/`, `/goto/post?id=<id>` |
| Turbo (and Saint) | `turbo` | `/a/<id>`, `/d/<id>`, `/v/<id>`, `/embed/<id>`; Saint's old links on `saint2.su`, `saint2.cr`, `saint.to` and `turbovid.cr` |

## Bunkr

Examples:

```text
https://bunkr.cr/a/<id>
https://bunkr.cr/f/<id>
```

Notes:

- Resolves public albums and single files.
- Uses Bunkr signing/bridge APIs for short-lived media URLs. If the signing server moves, Spolia reads the new address from Bunkr's download page.
- Reads pages from `bunkr.cr`, and from `bunkr.si`, `.ac`, `.fi`, `.sk` or `.ws` if that does not answer, whatever Bunkr domain the link names. Downloads need `dl.bunkr.cr`, which has no other domain.
- Default concurrency and request delays are conservative because generated links and CDN behavior can change quickly.

## CoomerFans

Examples:

```text
https://coomerfans.com/u/onlyfans/<id>/<name>
https://coomerfans.com/u/fansly/<id>/<name>
https://coomerfans.com/p/<post>/<creator>/<service>
```

Notes:

- Creator URLs are paginated. Spolia follows `Next` links and fetches each post page.
- Post URLs resolve the media from that single post.
- Media links are taken from CoomerFans storage hosts.
- `post-links.txt` is written for traceability.

## Cyberdrop

Example:

```text
https://cyberdrop.cr/a/<id>
https://cyberdrop.cr/f/<id>
```

Notes:

- Resolves public albums and single files. Links on the old `.me` and `.to` domains work too.
- Uses Cyberdrop's file info API for filename and size.
- Generates the final signed CDN URL right before download.

## Cyberfile

Examples:

```text
https://cyberfile.me/folder/<id>/<name>
https://cyberfile.me/<id>
```

Notes:

- Resolves public folders, with their subfolders, and single files.
- The download link is asked for right before each download, one file at a time.
- Password-protected links and `/shared/` links are not supported yet.
- Cyberfile lists some files its storage no longer has; those fail with a 404.

## Erome

Examples:

```text
https://www.erome.com/a/<id>
https://www.erome.com/<username>
https://www.erome.com/<username>?t=posts
```

Notes:

- Resolves albums and user profiles; each album of a profile counts as one post.
- A profile link includes the user's reposts. Add `?t=posts` for only their own albums.
- A profile takes about a second per album to list, so one with hundreds takes several minutes the first time. With `--new`, albums fetched before are not opened again, so files added to an old album later are missed.
- Videos come in the best quality the album page offers.

Filename pattern for profiles:

```text
Album Title - AlbumID - NN - OriginalFilename.ext
```

## Filester

Example:

```text
https://filester.me/f/<slug>
https://filester.sh/f/<slug>
https://filester.si/f/<slug>
https://filester.gg/f/<slug>
https://filester.me/d/<slug>
```

Notes:

- Resolves public folders, with their subfolders, and single files. Files keep their folder path below the album.
- Waits half a second between folder pages, so a large tree takes a while to list. The limit is 10000 folders per link.
- If any subfolder cannot be read, the whole link fails instead of leaving files out.
- Generates final download links through Filester's public v2 download API, on the CDN server it names. It asks the domain of the link first, and the others if that one does not answer. The folder itself is only read from the domain in the link, so use a link on another one when that is down.

## Gofile

Example:

```text
https://gofile.io/d/<id>
```

Notes:

- Tries to work without a provided key.
- Uses a configured token if one is provided.
- Supports `--password` for password-protected content.
- Guest access can be blocked by IP, rate limits, account requirements, or premium-only content.

Credential order:

1. `SPOLIA_GOFILE_TOKEN`
2. `GOFILE_TOKEN`
3. `sites.gofile.account_token`
4. cached token
5. automatic account creation

## GoonBox

Examples:

```text
https://goonbox.cr/a/<title>.<id>
https://goonbox.cr/img/<title>.<id>
https://goonbox.cr/u/<username>
```

Notes:

- Uses GoonBox's JSON API.
- A user link fetches all of the user's images into one folder, without the albums they are in.
- GoonBox was called JPG before. Album and image links on its old domains (`jpg.church`, `jpg1.su` to `jpg7.cr` and others) are looked up on goonbox.cr.

## Instagram

Example:

```text
https://www.instagram.com/<username>/
https://www.instagram.com/reel/<shortcode>/
```

Notes:

- **Needs your login.** Since late 2026 Instagram shows profiles only to
  logged-in users. Export your browser's cookies for instagram.com to a
  `cookies.txt` (any "cookies.txt" browser extension does it) and pass it with
  `--cookies`, or list it under `cookies:` in the config. Spolia sends
  Instagram only its own cookies. Without them, an authentication-required
  error says so.
- Resolves profile posts from Instagram's web JSON endpoints.
- Direct reel URLs resolve that reel only.
- Private profiles you do not follow return an authentication-required error.
- Writes `post-links.txt`.
- Downloaded files are placed under the username album directory.

Filename pattern:

```text
YYMMDD_<shortcode>.ext
YYMMDD_<shortcode>_<N>.ext      (carousel posts, N = place in the carousel)
YYMMDD_reel_<shortcode>.ext
```

## Kemono / Coomer / Pawchive

Examples:

```text
https://kemono.cr/patreon/user/<id>
https://coomer.st/onlyfans/user/<id>
https://pawchive.pw/patreon/user/<id>
https://kemono.cr/patreon/user/<id>/post/<id>
```

Notes:

- Resolves creator archives from API endpoints. A post link fetches only that post.
- Writes `post-links.txt`.
- The three sites share one handler, so all their files go under `kemono/`.
- Links on the old `.su` and `.party` domains are fetched from the current ones.
- Default downloads use original attachment files.
- `--thumbnails` downloads thumbnail URLs instead, named `... (thumbnail).ext`.

Filename pattern:

```text
YYYY-MM-DD - Post Title - PostID - NN - OriginalFilename.ext
```

## Pixeldrain

Examples:

```text
https://pixeldrain.com/l/<id>
https://pixeldrain.com/u/<id>
```

Notes:

- Resolves public lists and public single files.
- No credentials are currently supported.

## Porn Nerd Network

A studio handler: it downloads what your own membership lets you download.
One membership covers 93 sites (Wicked Sexy Melanie, Swing My Wife, Touch The
Body HD and the rest of the members area's "Our Sites" page), and one login
works on all of them.

Examples:

```text
https://www.wickedsexymelanie.com/members/new/
https://www.wickedsexymelanie.com/members/new/videos.php?action=view&id=2715
https://www.wickedsexymelanie.com/
https://www.pornnerdnetwork.com/members/IvoryCane/
https://www.aggressivepass.com/members/AshOnFire/
```

Any link on a network site works: Spolia fetches the site's videos (newest
first) and its photo sets. A `videos.php?action=view&id=N` link fetches that
one scene. `--type video` or `--type image` fetches only one of the two, and
does not even list the other.

Login: put it in the config file, in whichever form you prefer:

```yaml
logins:
  pornnerd:
    username: me
    password: my-password
    # or keep the password elsewhere:
    # password_env: PORNNERD_PASSWORD      # an environment variable
    # credentials_file: ~/.config/wsm/credentials   # username on line 1, password on line 2
```

If the config has no login (or no password), Spolia asks for it on the
terminal when it reaches a network link, without echoing the password. It
cannot ask with `--format json` or when links come from stdin; then the link
fails with an authentication error. A config holding a password should be
readable only by you: `chmod 600 ~/.config/spolia/config.yaml`.

Notes:

- The login is sent only over https and only to the network's own hosts, never
  to a link elsewhere, and never written to logs, records or the state.
- `--quality` picks the rendition: `best` (default), `smallest`, or the largest
  no taller than a number, such as `720`. The sites label some renditions with
  sizes they do not have (an "HD" label that links to the same file as another),
  so Spolia compares the files, not the labels. A rendition other than the best
  gets its own name, ` (360p)` and so on.
- Scenes land in `pornnerd/<site name>/` (`layout.studio`), named
  `YYYY-MM-DD - Title - ID.mp4`. The ID keeps scenes with the same date and
  title apart.
- `--new` stops at the first page of scenes an earlier run listed, as for
  creator pages.
- Requests are a second apart, to be gentle with a paid account.
- Photo sets have no titles or dates on the sites; each goes into its own
  folder, `Photos/<set number>/`, with the photos' own filenames. With `--new`,
  a set fetched before is not opened again.
- Sites with neither videos nor photos say so with a not-found error.
- A members area lists only its recent scenes (Wicked Sexy Melanie: 106, back
  to January 2026, as of December 2026). Older scenes are not reachable from
  the members area, so Spolia cannot fetch them either.

## Redgifs

Examples:

```text
https://www.redgifs.com/users/<username>
https://www.redgifs.com/niches/<slug>
```

Notes:

- Resolves public user and niche feeds through Redgifs' public API.
- Uses a Redgifs temporary bearer token automatically.
- Downloads the best video URL exposed by the API, preferring `hd`, then `sd`,
  then `silent`.
- `--thumbnails` downloads the poster image instead, named
  `YYYYMMDD_username_id (thumbnail).jpg`.
- Writes `post-links.txt`.

Filename pattern:

```text
YYYYMMDD_username_id.ext
```

## SimpCity

Examples:

```text
https://simpcity.cr/threads/<thread>.<id>/page-9#post-<id>
https://simpcity.cr/posts/<id>/
```

Notes:

- **One post at a time.** Copy a post's link (its `#post-…` number, or the
  share link). A thread link without a post is refused, saying so.
- **Needs your login.** SimpCity shows posts only to logged-in users. Export
  your browser's cookies for simpcity.cr to a `cookies.txt` and pass it with
  `--cookies`, as for Instagram. Spolia sends SimpCity only its own cookies.
  Export them from the browser whose cookies you use, after the site has let
  it in, so the forum's DDoS protection cookies come along.
- The post is not a file host: Spolia reads the links in it (plain links,
  embedded players, video tags) and hands each one to the handler of its
  host, so a Bunkr album in the post downloads exactly as the Bunkr link
  would on its own, into its own folder. Links no handler takes are listed as
  *not followed* and do not fail the run. Links inside quotes of other posts,
  links to forum pages and the signature are left out; spoilers are read.
- The post's own attachments and forum-hosted videos are downloaded under
  `simpcity/<thread title>/`.
- `--type`, `--since` and the like apply to every followed link.

## Turbo

Examples:

```text
https://turbo.cr/a/<id>
https://turbo.cr/d/<id>
```

Notes:

- Resolves public albums and single files.
- Uses Turbo signing APIs for final CDN URLs.
- Saint became Turbo and kept its file IDs, so old Saint links still work:
  `/embed/<id>`, `/a/<id>` and `/d/<id>` (plain or base64 of `<id>.mp4`) on
  `saint2.su`, `saint2.cr`, `saint.to` and `turbovid.cr`, and direct links
  such as `https://<cdn>.saint2.su/videos/<id>.mp4`. Their files are fetched
  from Turbo and saved under `turbo/`; the old Saint domains themselves no
  longer answer.

## Common Failure Modes

| Symptom | Likely cause |
|---|---|
| No handler matches | URL shape is not supported. |
| Not found | URL is private, removed, malformed, or parser found no downloadable files. |
| Authentication required | Password, account token, or premium access is needed. |
| Rate limited | Site or CDN throttled the current IP/session. |
| Site structure changed | HTML/API changed and the handler needs maintenance. |
