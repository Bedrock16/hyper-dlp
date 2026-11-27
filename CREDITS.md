# Credits

`hyper-dlp` is an independent, clean-room implementation. **No source code was
copied** from the projects below — they were studied for how the YouTube Music
InnerTube protocol works (endpoints, client profiles, header shapes), and the Go
code here was written from scratch. Protocol facts and public API behaviour are
not copyrightable, which is why this project can be MIT-licensed.

## Projects that inspired the approach

| Project | License | What we learned from it |
|---|---|---|
| [Metrolist](https://github.com/MetrolistGroup/Metrolist) / [InnerTubeX](https://github.com/MetrolistGroup/innertubex) | GPL-3.0 | client-profile catalog, `youtubei/v1` endpoints, bounded-range media fetching |
| [Echo-Music](https://github.com/EchoMusicApp/Echo-Music) | GPL-3.0 | the ANDROID_VR/IOS "1 MiB preview" behaviour, VISIONOS serving full files, stream validation |
| [BloomeeTunes](https://github.com/HemantKArya/BloomeeTunes) | GPL-2.0 | the minimal WEB_REMIX request recipe, visitorData seeding, search filter tokens |
| [sigma67/ytmusicapi](https://github.com/sigma67/ytmusicapi) | MIT | the `browseId` model (`MPRE…` albums, `UC…` artists, `VL…` playlists, `RDAMVM…` radio) |
| [yt-dlp](https://github.com/yt-dlp/yt-dlp) | Unlicense | the reference for cipher / `n`-param / PO-token handling |
| [NewPipeExtractor](https://github.com/TeamNewPipe/NewPipeExtractor) | GPL-3.0 | the general extractor model |

## A note on reuse

Those projects are **copyleft** (GPL-3.0 / GPL-2.0). If you copy code from any
of them into this project, this project must adopt the same license and ship its
source. Keeping the implementation independent (as it is now) keeps `hyper-dlp`
free to be MIT.

## Disclaimer

Unofficial and not affiliated with or endorsed by YouTube or Google. Intended
for personal use with content you are permitted to access. Respect YouTube's
Terms of Service and applicable copyright law.
