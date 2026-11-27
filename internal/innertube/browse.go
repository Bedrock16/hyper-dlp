package innertube

import (
	"context"
	"strings"
)

// Item is a normalized entry that can be a song, album, artist or playlist.
type Item struct {
	Type        string `json:"type"`
	Title       string `json:"title"`
	Artists     string `json:"artists,omitempty"`
	Album       string `json:"album,omitempty"`
	Year        string `json:"year,omitempty"`
	Duration    string `json:"duration,omitempty"`
	DurationSec int    `json:"duration_seconds,omitempty"`
	VideoID     string `json:"video_id,omitempty"`
	BrowseID    string `json:"browse_id,omitempty"`
	PlaylistID  string `json:"playlist_id,omitempty"`
	Thumbnail   string `json:"thumbnail,omitempty"`
}

// Page is a browsable collection (album, artist, playlist, radio, ...).
type Page struct {
	BrowseID  string `json:"browse_id,omitempty"`
	Title     string `json:"title,omitempty"`
	Subtitle  string `json:"subtitle,omitempty"`
	Thumbnail string `json:"thumbnail,omitempty"`
	Items     []Item `json:"items"`
}

// Browse fetches a browseId page. Album ids look like "MPREb_...", artists are
// channel ids ("UC..."), playlists are "VL<playlistId>".
func (c *Client) Browse(ctx context.Context, browseID string) (*Page, error) {
	body := map[string]any{"context": c.context(webRemix), "browseId": browseID}
	data, err := c.post(ctx, webRemix, "browse", body)
	if err != nil {
		return nil, err
	}
	page := &Page{BrowseID: browseID, Items: collectItems(data)}
	page.Title, page.Subtitle, page.Thumbnail = pageHeader(data)
	return page, nil
}

// Next fetches the radio / "watch playlist" for a song. An empty playlistID
// defaults to the RDAMVM automix for videoID.
func (c *Client) Next(ctx context.Context, videoID, playlistID string) (*Page, error) {
	if playlistID == "" {
		playlistID = "RDAMVM" + videoID
	}
	body := map[string]any{
		"context":                       c.context(webRemix),
		"videoId":                       videoID,
		"playlistId":                    playlistID,
		"isAudioOnly":                   true,
		"enablePersistentPlaylistPanel": true,
		"tunerSettingValue":             "AUTOMIX_SETTING_NORMAL",
	}
	data, err := c.post(ctx, webRemix, "next", body)
	if err != nil {
		return nil, err
	}
	return &Page{BrowseID: playlistID, Items: collectItems(data)}, nil
}

// Suggestions returns YouTube Music search autocomplete strings.
func (c *Client) Suggestions(ctx context.Context, query string) ([]string, error) {
	body := map[string]any{"context": c.context(webRemix), "input": query}
	data, err := c.post(ctx, webRemix, "music/get_search_suggestions", body)
	if err != nil {
		return nil, err
	}
	var renderers []any
	findAll(data, "searchSuggestionRenderer", &renderers)
	out := make([]string, 0, len(renderers))
	for _, r := range renderers {
		if s := runsText(digArr(r, "suggestion", "runs")); s != "" {
			out = append(out, s)
		}
	}
	return out, nil
}

// ---- parsing ----------------------------------------------------------------

func collectItems(data map[string]any) []Item {
	seen := map[string]bool{}
	out := make([]Item, 0, 32)
	add := func(it Item) {
		key := it.Type + "|" + it.VideoID + "|" + it.BrowseID
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, it)
	}

	for _, key := range []string{"musicResponsiveListItemRenderer", "playlistPanelVideoRenderer"} {
		var rows []any
		findAll(data, key, &rows)
		for _, r := range rows {
			if it, ok := itemFromListRenderer(r); ok {
				add(it)
			}
		}
	}
	var cards []any
	findAll(data, "musicTwoRowItemRenderer", &cards)
	for _, r := range cards {
		if it, ok := itemFromTwoRow(r); ok {
			add(it)
		}
	}
	return out
}

func itemFromListRenderer(r any) (Item, bool) {
	var it Item
	it.VideoID = digStr(r, "playlistItemData", "videoId")
	if it.VideoID == "" {
		it.VideoID = digStr(r, "videoId")
	}
	if it.VideoID == "" {
		it.VideoID = digStr(r, "navigationEndpoint", "watchEndpoint", "videoId")
	}
	it.BrowseID = digStr(r, "navigationEndpoint", "browseEndpoint", "browseId")

	cols := digArr(r, "flexColumns")
	if len(cols) > 0 {
		it.Title = runsText(digArr(cols[0], "musicResponsiveListItemFlexColumnRenderer", "text", "runs"))
	}
	if len(cols) > 1 {
		parseSubtitleRuns(digArr(cols[1], "musicResponsiveListItemFlexColumnRenderer", "text", "runs"), &it)
	}
	if it.Title == "" {
		it.Title = runsText(digArr(r, "title", "runs"))
	}
	if it.Artists == "" {
		parseSubtitleRuns(digArr(r, "longBylineText", "runs"), &it)
	}
	if it.Duration == "" {
		it.Duration = runsText(digArr(r, "lengthText", "runs"))
		if durationRe.MatchString(it.Duration) {
			it.DurationSec = parseDuration(it.Duration)
		}
	}
	it.Thumbnail = thumbFrom(r)
	it.Type = inferType(it.BrowseID)
	if it.Type == "" {
		if it.VideoID != "" {
			it.Type = "song"
		} else {
			it.Type = "item"
		}
	}
	return it, it.Title != "" || it.VideoID != ""
}

func itemFromTwoRow(r any) (Item, bool) {
	var it Item
	it.Title = runsText(digArr(r, "title", "runs"))
	if it.Title == "" {
		it.Title = digStr(r, "title", "simpleText")
	}
	parseSubtitleRuns(digArr(r, "subtitle", "runs"), &it)
	it.Thumbnail = thumbFrom(r)
	it.BrowseID = digStr(r, "navigationEndpoint", "browseEndpoint", "browseId")
	it.VideoID = digStr(r, "navigationEndpoint", "watchEndpoint", "videoId")
	if it.VideoID != "" {
		it.PlaylistID = digStr(r, "navigationEndpoint", "watchPlaylistEndpoint", "playlistId")
	}
	it.Type = inferType(it.BrowseID)
	if it.Type == "" && it.VideoID != "" {
		it.Type = "song"
	}
	if it.Type == "" {
		it.Type = "item"
	}
	return it, it.Title != ""
}

func parseSubtitleRuns(runs []any, it *Item) {
	var parts []string
	for _, run := range runs {
		s := strings.TrimSpace(digStr(run, "text"))
		if s == "" {
			continue
		}
		if durationRe.MatchString(s) {
			it.Duration = s
			it.DurationSec = parseDuration(s)
			continue
		}
		if s == "\u2022" || s == "&" {
			continue
		}
		parts = append(parts, s)
	}
	if len(parts) > 0 && it.Artists == "" {
		it.Artists = parts[0]
	}
	if len(parts) > 1 && it.Album == "" {
		it.Album = parts[1]
	}
	if len(parts) > 2 && it.Year == "" {
		it.Year = parts[2]
	}
}

func pageHeader(data map[string]any) (title, subtitle, thumb string) {
	for _, key := range []string{
		"musicImmersiveHeaderRenderer",
		"musicDetailHeaderRenderer",
		"musicResponsiveHeaderRenderer",
		"musicEditablePlaylistDetailHeaderRenderer",
		"musicVisualHeaderRenderer",
	} {
		var hs []any
		findAll(data, key, &hs)
		if len(hs) == 0 {
			continue
		}
		h := hs[0]
		title = runsText(digArr(h, "title", "runs"))
		subtitle = runsText(digArr(h, "subtitle", "runs"))
		if subtitle == "" {
			subtitle = digStr(h, "subtitle", "simpleText")
		}
		if subtitle == "" {
			subtitle = runsText(digArr(h, "description", "runs"))
		}
		thumb = thumbFrom(h)
		if title != "" {
			return title, subtitle, thumb
		}
	}
	return title, subtitle, thumb
}

func thumbFrom(r any) string {
	for _, p := range [][]string{
		{"thumbnail", "musicThumbnailRenderer", "thumbnail", "thumbnails"},
		{"thumbnail", "croppedSquareThumbnailRenderer", "thumbnail", "thumbnails"},
		{"thumbnailRenderer", "musicThumbnailRenderer", "thumbnail", "thumbnails"},
		{"thumbnailRenderer", "croppedSquareThumbnailRenderer", "thumbnail", "thumbnails"},
		{"thumbnail", "thumbnails"},
		{"thumbnails"},
	} {
		if t := digArr(r, p...); len(t) > 0 {
			return digStr(t[len(t)-1], "url")
		}
	}
	return ""
}

func inferType(browseID string) string {
	switch {
	case strings.HasPrefix(browseID, "MPRE"):
		return "album"
	case strings.HasPrefix(browseID, "MPLA"), strings.HasPrefix(browseID, "UC"):
		return "artist"
	case strings.HasPrefix(browseID, "VL"), strings.HasPrefix(browseID, "PL"), strings.HasPrefix(browseID, "RD"):
		return "playlist"
	default:
		return ""
	}
}
