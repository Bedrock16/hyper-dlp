# hyper-dlp

A tiny, dependency-free YouTube Music grabber. One Go binary — no Python, no
`yt-dlp`, no JVM — it talks to YouTube's private **InnerTube** API directly.

```
hyper-dlp search   <query> [--limit N] [--json]
hyper-dlp url      <videoId|URL> [--json]
hyper-dlp download <videoId|URL> [-o DIR] [--name NAME] [--no-tag] [--json]
```

## Why the design looks the way it does

YouTube Music has two layers:

1. **Metadata — easy.** `POST https://music.youtube.com/youtubei/v1/search`
   returns title, artists, album, duration and artwork for every result in a
   single response. This is the "all data at once" part.
2. **Audio URL — the hard part.** `POST .../youtubei/v1/player` returns
   `streamingData.adaptiveFormats`. YouTube may protect the URL with a
   `signatureCipher` (needs the player's JS decipher), an `n=` throttling
   parameter and/or a PO token.

`hyper-dlp` sidesteps the hard part by asking **mobile client profiles**
(`VISIONOS`, `ANDROID_VR`, `IOS`, `TVHTML5`, `ANDROID`) which usually hand back
a plain, ready-to-play `googlevideo.com` URL with nothing to decipher. A
best-effort pure-Go `signatureCipher` decipher is included as a fallback.

### Two gotchas baked into the code

1. **googlevideo rejects open-ended ranges.** `Range: bytes=0-` returns
   **403**; a bounded range returns 206. So downloads use bounded chunks.
2. **Some profiles only serve a 1 MiB preview.** Before accepting a stream,
   `probeURL` asks for the last single byte; preview-limited URLs fail and the
   next profile is tried. `VISIONOS` serves whole files, so it is tried first.

## Build

Requires [Go](https://go.dev/dl/) 1.22+.

```bash
go build -o hyper-dlp .
$env:CGO_ENABLED=0; go build -trimpath -ldflags="-s -w" -o dist/hyper-dlp.exe .
```

The stripped binary is ~7 MB with zero runtime dependencies.

## Usage

```bash
hyper-dlp search "Tame Impala" --limit 5
hyper-dlp url dWznTIKG26k --json
hyper-dlp download "https://music.youtube.com/watch?v=dQw4w9WgXcQ" -o music
```

`download` writes `<artist> - <title>.m4a` (tagged, with cover art) and a
sidecar `.info.json`. Downloads are fetched in bounded chunks with resume.

## Layout

| Path | Purpose |
|---|---|
| `main.go` | CLI: `search`, `url`, `download` |
| `internal/innertube` | InnerTube client: profiles, search, player |
| `internal/cipher` | Best-effort `signatureCipher` decipher (pure Go) |
| `internal/download` | Resumable bounded-range download + progress |
| `internal/tag` | Native M4A/MP4 tagger with cover art |

## Roadmap

- [ ] Browsing: albums, artists, playlists, radio, suggestions
- [ ] HTTP API with live audio streaming
- [ ] `n=` parameter transform + PO-token support

## License

MIT — see `LICENSE`.

> **Disclaimer:** unofficial, not affiliated with YouTube or Google. For
> personal use with content you are allowed to access.
