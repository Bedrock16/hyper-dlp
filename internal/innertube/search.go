package innertube

import (
	"context"
	"regexp"
	"strconv"
	"strings"
)

// Track is one search result.
type Track struct {
	VideoID     string `json:"video_id"`
	Title       string `json:"title"`
	Artists     string `json:"artists"`
	Album       string `json:"album,omitempty"`
	Duration    string `json:"duration,omitempty"`
	DurationSec int    `json:"duration_seconds,omitempty"`
	Thumbnail   string `json:"thumbnail,omitempty"`
}

const songsFilter = "EgWKAQIIAWoMEA4QChADEAQQCRAF"

// searchFilters maps a result type to YouTube Music's opaque filter token.
var searchFilters = map[string]string{
	"songs":     songsFilter,
	"albums":    "EgWKAQIYAWoMEA4QChADEAQQCRAF",
	"artists":   "EgWKAQIgAWoMEA4QChADEAQQCRAF",
	"playlists": "Eg-KAQwIABAAGAAgACgBMABqChAEEAMQCRAFEAo%3D",
	"videos":    "EgWKAQIQAWoMEA4QChADEAQQCRAF",
}

var durationRe = regexp.MustCompile(`^\d+:\d{2}(?::\d{2})?$`)

// SearchType searches with a filter ("songs", "albums", "artists", "playlists",
// "videos") and returns normalized items.
func (c *Client) SearchType(ctx context.Context, query, kind string, limit int) ([]Item, error) {
	filter, ok := searchFilters[kind]
	if !ok {
		filter = songsFilter
	}
	body := map[string]any{
		"context": c.context(webRemix),
		"query":   query,
		"params":  filter,
	}
	data, err := c.post(ctx, webRemix, "search", body)
	if err != nil {
		return nil, err
	}
	items := collectItems(data)
	if limit > 0 && len(items) > limit {
		items = items[:limit]
	}
	return items, nil
}

// Search returns YouTube Music songs for a query. The "all data at once" bit:
// a single request returns title, artists, album, duration and artwork for
// every result.
func (c *Client) Search(ctx context.Context, query string, limit int) ([]Track, error) {
	body := map[string]any{
		"context": c.context(webRemix),
		"query":   query,
		"params":  songsFilter,
	}
	data, err := c.post(ctx, webRemix, "search", body)
	if err != nil {
		return nil, err
	}
	var rows []any
	findAll(data, "musicResponsiveListItemRenderer", &rows)

	out := make([]Track, 0, len(rows))
	for _, row := range rows {
		t := trackFromRenderer(row)
		if t.VideoID == "" {
			continue
		}
		out = append(out, t)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, nil
}

func trackFromRenderer(r any) Track {
	var t Track
	t.VideoID = digStr(r, "playlistItemData", "videoId")

	cols := digArr(r, "flexColumns")
	if len(cols) > 0 {
		t.Title = runsText(digArr(cols[0], "musicResponsiveListItemFlexColumnRenderer", "text", "runs"))
	}

	var subRuns []any
	if len(cols) > 1 {
		subRuns = digArr(cols[1], "musicResponsiveListItemFlexColumnRenderer", "text", "runs")
	}

	thumbs := digArr(r, "thumbnail", "musicThumbnailRenderer", "thumbnail", "thumbnails")
	if len(thumbs) == 0 {
		thumbs = digArr(r, "thumbnail", "croppedSquareThumbnailRenderer", "thumbnail", "thumbnails")
	}
	if len(thumbs) > 0 {
		t.Thumbnail = digStr(thumbs[len(thumbs)-1], "url")
	}

	var parts []string
	for _, run := range subRuns {
		s := decodeText(digStr(run, "text"))
		if s == "" {
			continue
		}
		if durationRe.MatchString(s) {
			t.Duration = s
			t.DurationSec = parseDuration(s)
			continue
		}
		if s == "\u2022" || s == "&" {
			continue
		}
		parts = append(parts, s)
	}
	if len(parts) > 0 {
		t.Artists = parts[0]
	}
	if len(parts) > 1 {
		t.Album = parts[1]
	}
	return t
}

// decodeText collapses runsText output that used multiple runs (e.g. one run
// per artist) into a joined string; here it is already flat, so just trim.
func decodeText(s string) string { return strings.TrimSpace(s) }

func parseDuration(s string) int {
	parts := strings.Split(s, ":")
	total := 0
	for _, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return 0
		}
		total = total*60 + n
	}
	return total
}
