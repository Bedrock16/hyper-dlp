# hyper-dlp — Integration Brief

> Paste everything below the line into another agent to have it integrate
> hyper-dlp as the music backend for any app.

---

## What hyper-dlp is

A tiny, dependency-free YouTube Music backend written in Go. It runs as a local
HTTP server and exposes JSON endpoints for **search, browsing (albums / artists /
playlists / radio), track metadata, and live audio streaming** (Range-aware, so
seeking works). It talks to YouTube's private InnerTube API directly — no Python,
no yt-dlp, no JVM.

## How to run it

```bash
# requires Go 1.22+
go build -o hyper-dlp .
./hyper-dlp serve --addr :8080        # Windows: .\hyper-dlp.exe serve --addr :8080
```

- Base URL: `http://localhost:8080`
- Auth: **none**
- CORS: `Access-Control-Allow-Origin: *` (safe to call from any web/mobile/desktop app)
- A built-in demo player is served at `http://localhost:8080/`

## Integration task

1. Start the server (or ask the user to).
2. Use `GET /search` to find tracks.
3. To play, set your audio source to `{base}/stream/{video_id}/audio` — it behaves
   like a normal media file (supports `Range`, `HEAD`, seeking).
4. Use `/radio/{video_id}` for autoplay/next-track queues.
5. Use `/album`, `/artist`, `/playlist` to render browse pages.

## Data shapes

**Item** (a song, album, artist or playlist row):

```json
{
  "type": "song | album | artist | playlist | video | item",
  "title": "String",
  "artists": "String",
  "album": "String",
  "year": "String",
  "duration": "3:45",
  "duration_seconds": 225,
  "video_id": "Kx7B-XvmFtE",
  "browse_id": "MPREb_... | UC... | VL...",
  "playlist_id": "String",
  "thumbnail": "https://..."
}
```

**Page** (album / artist / playlist / radio / home):

```json
{
  "browse_id": "String",
  "title": "String",
  "subtitle": "String",
  "thumbnail": "https://...",
  "items": [ Item, ... ]
}
```

**Stream** (resolved track):

```json
{
  "video_id": "String",
  "title": "String",
  "artist": "String",
  "duration_seconds": 217,
  "thumbnail": "https://...",
  "url": "https://...googlevideo.com/videoplayback?...",
  "itag": 140,
  "mime_type": "audio/mp4; codecs=\"mp4a.40.2\"",
  "bitrate": 131044,
  "sample_rate": 44100,
  "content_length": 2826481,
  "client": "VISIONOS",
  "extension": "m4a"
}
```

Errors are always `{"error":"message"}` with a 4xx/5xx status.

## Endpoints

| Method | Path | Returns |
|---|---|---|
| GET | `/health` | `{"ok":true,"service":"hyper-dlp"}` |
| GET | `/search?q=<query>&type=<songs\|albums\|artists\|playlists\|videos>&limit=20` | `{query, type, results: Item[]}` |
| GET | `/suggest?q=<query>` | `{query, suggestions: string[]}` |
| GET | `/song/{videoId}` | `Stream` |
| GET | `/stream/{videoId}` | `Stream` (direct URL + headers) |
| GET | `/stream/{videoId}/audio` | **audio bytes** (206, `Range` supported) |
| GET | `/album/{browseId}` | `Page` (browseId like `MPREb_...`) |
| GET | `/artist/{channelId}` | `Page` (channelId like `UC...`) |
| GET | `/playlist/{playlistId}` | `Page` (`PL...` or `VL...`) |
| GET | `/radio/{videoId}[?playlist=]` | `Page` (up to ~50 tracks) |
| GET | `/home` | `Page` |
| GET | `/browse?id=<browseId>` | `Page` (any raw browseId) |

## Examples

```bash
# search
curl "http://localhost:8080/search?q=daft%20punk&type=songs&limit=5"

# album tracks
curl "http://localhost:8080/album/MPREb_q16Gzaa1WK8"

# autoplay queue for a track
curl "http://localhost:8080/radio/dWznTIKG26k"

# resolved stream metadata (direct URL + itag + size)
curl "http://localhost:8080/stream/dWznTIKG26k"

# download / stream the audio
curl -o track.m4a "http://localhost:8080/stream/dWznTIKG26k/audio"
```

Web app playback (no CORS issues — the proxy handles signing/expiry):

```html
<audio controls
  src="http://localhost:8080/stream/dWznTIKG26k/audio"></audio>
```

## Important notes for the integrating agent

- **Prefer `/stream/{id}/audio`** (the proxy). It resolves a fresh, short-lived,
  **server-IP-bound** googlevideo URL on demand and forwards `Range` requests.
  Clients never see signing, expiry or `403`s.
- `/stream/{id}` returns the raw googlevideo URL + required headers. Only use it
  if the client can fetch googlevideo itself **and** sends the returned
  `User-Agent`; that URL is bound to the server's IP and expires in ~6 hours.
- **ID conventions:** album `browse_id` starts `MPRE`, artist is a `UC...`
  channel id, playlist is `VL...` (the API auto-prefixes `PL...` → `VL...`),
  radio is just the song's `video_id`.
- Audio is delivered as **m4a (AAC, itag 140/141)** or **webm (Opus, itag 251)**
  depending on availability; use the `extension`/`mime_type` fields.
- `?quality=auto|high|opus|aac|low` selects the codec on `/song`, `/stream/{id}`
  and `/stream/{id}/audio`.
- No authentication is implemented. If exposing the server beyond localhost, put
  it behind an API key / reverse proxy.

## License / legal

MIT. Unofficial; not affiliated with YouTube or Google. Intended for personal use
with content you are allowed to access.

---

## Files to hand over

**Option A — the other agent builds and runs it (recommended):** give it the
source zip `hyper-dlp-src.zip` (or the git repo). It only needs Go 1.22+.

**Option B — the app only consumes the API:** give it this brief, tell it the
base URL, and have the user run the prebuilt binary (`hyper-dlp.exe` on Windows).

The whole project is ~1,200 lines across these files:

| File | Purpose |
|---|---|
| `main.go` | CLI + `serve` command |
| `internal/api/server.go` | HTTP routes, CORS, stream proxy, cache |
| `internal/api/index.go` | built-in demo player page |
| `internal/innertube/*.go` | InnerTube client (search, browse, radio, player) |
| `internal/download/download.go` | bounded-range downloader |
| `internal/tag/*.go` | M4A tagging + cover art |
| `internal/cipher/cipher.go` | signatureCipher fallback |
| `go.mod`, `README.md` | module + docs |
