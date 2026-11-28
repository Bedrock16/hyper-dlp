# hyper-dlp

A tiny, dependency-free YouTube Music grabber **and HTTP API**. One Go binary,
no Python, no `yt-dlp`, no JVM — it talks to YouTube's private **InnerTube** API
directly.

Two ways to use it:

- **CLI** — search, resolve, download tagged audio.
- **Server** — a JSON + **live audio streaming** HTTP API any app can call.

```
hyper-dlp search   <query> [--limit N] [--json]
hyper-dlp url      <videoId|URL> [--json]
hyper-dlp download <videoId|URL> [-o DIR] [--name NAME] [--no-tag] [--json]
hyper-dlp serve    [--addr :8080]
hyper-dlp browse   <browseId> [--json]
hyper-dlp radio    <videoId|URL> [--json]
```

## Why the design looks the way it does

The three reference apps we studied (Echo-Music, Metrolist, BloomeeTunes) all
reimplement the same two layers:

1. **Metadata — easy.** `POST https://music.youtube.com/youtubei/v1/search`
   (and `/browse`, `/next`) returns title, artists, album, duration and artwork
   for every result in a single response. This is the "all data at once" part.
2. **Audio URL — the hard part.** `POST .../youtubei/v1/player` returns
   `streamingData.adaptiveFormats`. YouTube may protect the URL with a
   `signatureCipher` (needs the player's JS decipher), an `n=` throttling
   parameter and/or a PO token.

`hyper-dlp` sidesteps the hard part by asking **mobile client profiles**
(`VISIONOS`, `ANDROID_VR`, `IOS`, `TVHTML5`, `ANDROID`) which usually hand back
a plain, ready-to-play `googlevideo.com` URL with nothing to decipher. A
best-effort pure-Go `signatureCipher` decipher is included as a fallback, but if
YouTube changes its player obfuscation it fails loudly instead of silently
corrupting.

### Two gotchas baked into the code

These cost the most time to discover, so they are handled explicitly:

1. **googlevideo rejects open-ended ranges.** `Range: bytes=0-` returns
   **403**, while a bounded `Range: bytes=0-1048575` returns 206. The downloader
   therefore fetches in bounded chunks.
2. **Some profiles only serve a 1 MiB preview.** `ANDROID_VR`/`IOS` URLs 403 on
   any range past the first chunk. Before accepting a stream, `probeURL` asks
   for the last single byte; preview-limited URLs fail and the next profile is
   tried. `VISIONOS` reliably serves whole files (including the full range in
   one request), so it is tried first and used for the fast path.

## Speed & reliability

- **Disk-cached `visitorData`** — skips an HTTPS round trip on every run
  (~0.6 s saved per command).
- **Parallel range download** for fresh files over 6 MB (4 connections), with
  automatic fallback to a resumable sequential fetch.
- **URL refresh on expiry** — a `403`/`410` mid-download re-resolves a fresh
  stream URL and resumes; `429`/`5xx` InnerTube calls retry with backoff.
- **Quality selection** — `--quality auto|high|opus|aac|low` (and
  `?quality=` on the API).
- **Tags** — M4A gets title/artist plus cover art; WebM/Opus gets
  Vorbis-comment tags (cover art in WebM is not embedded — players are
  unreliable about it).

## Build

Requires [Go](https://go.dev/dl/) 1.22+.

```bash
go build -o hyper-dlp .
# tiny static binaries:
$env:CGO_ENABLED=0; go build -trimpath -ldflags="-s -w" -o dist/hyper-dlp.exe .
```

The stripped binary is ~7 MB with zero runtime dependencies.

## CLI usage

```bash
hyper-dlp search "Tame Impala" --limit 5
hyper-dlp url dWznTIKG26k --json
hyper-dlp download "https://music.youtube.com/watch?v=dQw4w9WgXcQ" -o music
hyper-dlp download dWznTIKG26k -o music --quality opus   # opus/webm, tagged
hyper-dlp download dWznTIKG26k -o music --quality aac    # m4a + cover art
hyper-dlp browse MPREb_q16Gzaa1WK8          # an album
hyper-dlp radio dWznTIKG26k                 # a radio / automix
```

`download` writes `<artist> - <title>.m4a` (tagged, with cover art) and a
sidecar `.info.json`.

## HTTP API

```bash
hyper-dlp serve --addr :8080
```

Open `http://localhost:8080` for a built-in search + player demo page.

All responses are JSON (except the audio proxy). CORS is `*`, so any web,
mobile or desktop app can call it directly.

| Method | Endpoint | Description |
|---|---|---|
| GET | `/health` | liveness check |
| GET | `/search?q=&type=&limit=` | search; `type` = `songs`\|`albums`\|`artists`\|`playlists`\|`videos` |
| GET | `/suggest?q=` | search autocomplete |
| GET | `/song/{videoId}` | track metadata + resolved stream |
| GET | `/stream/{videoId}` | resolved stream JSON (direct URL + headers) |
| GET | `/stream/{videoId}/audio` | **live audio proxy** (Range / seeking) |
| GET | `/album/{browseId}` | album with tracks |
| GET | `/artist/{channelId}` | artist with songs, albums, singles |
| GET | `/playlist/{playlistId}` | playlist with tracks (`PL...` or `VL...`) |
| GET | `/radio/{videoId}` | radio / automix (up to 50 tracks) |
| GET | `/home` | home feed sections |
| GET | `/browse?id=` | any raw `browseId` |

### Examples

```bash
curl "http://localhost:8080/search?q=daft%20punk&type=songs&limit=5"

# resolved stream JSON (itag, mime, bitrate, size, direct URL)
curl "http://localhost:8080/stream/dWznTIKG26k"

# live audio — behaves like a normal media file, seeking works
curl -o track.m4a "http://localhost:8080/stream/dWznTIKG26k/audio"
```

In a web app you can just point an audio element at it:

```html
<audio controls src="http://localhost:8080/stream/dWznTIKG26k/audio"></audio>
```

The proxy resolves a fresh (short-lived, IP-bound) googlevideo URL on demand,
caches it briefly, and forwards `Range` requests — so the client never has to
know about signing, expiry or `403`s. Prefer `/stream/{id}` when the client can
fetch googlevideo itself.

## Layout

| Path | Purpose |
|---|---|
| `main.go` | CLI: `search`, `url`, `download`, `serve`, `browse`, `radio` |
| `internal/innertube` | InnerTube client: profiles, search, browse, next, player |
| `internal/cipher` | Best-effort `signatureCipher` decipher (pure Go) |
| `internal/download` | Resumable bounded-range download + progress |
| `internal/tag` | Native M4A/MP4 tagger with cover art |
| `internal/api` | HTTP server, CORS, stream cache, live audio proxy, demo page |

## Roadmap

- [ ] `n=` parameter transform + PO-token support for WEB clients
- [ ] Optional `--via-ytdlp` fallback when a URL is protected
- [ ] Lyrics + podcast episodes
- [ ] Pagination / continuation for long playlists
- [ ] Bulk download (album / playlist) with an `.m3u`

## Credits

Inspired by (protocol/approach only — no code copied):

- [Metrolist](https://github.com/MetrolistGroup/Metrolist) and its `InnerTubeX` engine
- [Echo-Music](https://github.com/EchoMusicApp/Echo-Music)
- [BloomeeTunes](https://github.com/HemantKArya/BloomeeTunes)
- [sigma67/ytmusicapi](https://github.com/sigma67/ytmusicapi) for the browse/`browseId` model
- [yt-dlp](https://github.com/yt-dlp/yt-dlp) and [NewPipeExtractor](https://github.com/TeamNewPipe/NewPipeExtractor)

See `CREDITS.md` for details.

## License

MIT — see `LICENSE`.

> **Disclaimer:** unofficial, not affiliated with or endorsed by YouTube or
> Google. For personal use with content you are allowed to access. Downloading
> copyrighted material may violate YouTube's Terms of Service.
