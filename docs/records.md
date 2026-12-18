# Source records

Beside every file it downloads, Spolia writes `<file>.spolia.json`. It records
where the file came from, so another tool can identify it later without
guessing from the filename. It is written for the other Anastylosis tools,
such as FSS's `identify` and Custodian, to read; neither reads it yet. Your own
scripts can, and `spolia --missing=DIR` does.

A record is written once the file is complete, never for a `.part` file. A file
that was already complete before the run gets its record if it has none. Turn
records off with `--no-records` or `records: false`.

## Example

```json
{
  "spolia": 1,
  "site": "kemono",
  "album": {
    "id": "patreon-123",
    "name": "patreon-123-jane",
    "url": "https://kemono.cr/patreon/user/123",
    "kind": "creator"
  },
  "file": {
    "id": "456:/ab/cd/abcd.mp4",
    "name": "2025-03-05 - Beach day - 456 - 01 - beach.mp4",
    "url": "https://kemono.cr/patreon/user/123/post/456"
  },
  "post": {
    "id": "456",
    "title": "Beach day",
    "url": "https://kemono.cr/patreon/user/123/post/456",
    "date": "2025-03-05T11:46:07Z"
  },
  "fetched": "2026-12-18T10:00:00Z"
}
```

## Fields

| Field | Meaning |
|---|---|
| `spolia` | Format version. It changes only when a field is removed or changes meaning; new fields can appear at any time, so ignore keys you do not know. |
| `site` | Handler that downloaded the file. |
| `album.id`, `album.name` | The album, folder or creator as the site names them. |
| `album.url` | The link that was given to Spolia. |
| `album.kind` | `host` for file host albums and files, `creator` for creator pages and posts. |
| `file.id` | The file's ID on the site. |
| `file.name` | The filename the site gave, before Spolia made it safe for the filesystem. |
| `file.size` | Exact size in bytes, when the site publishes it. |
| `file.url` | The file's public page, or its post's page. Never a download link: those are signed and can carry tokens, so they are not stored. |
| `file.folder` | The file's folder inside the album, for hosts with nested folders. |
| `post` | For creator pages: the post's `id`, `title`, `url`, `text` and `date` (RFC 3339), as far as the site provides them. |
| `fetched` | When the download finished, in UTC. |

Empty fields are left out.
