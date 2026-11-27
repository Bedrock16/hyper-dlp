package innertube

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"hyper-dlp/internal/cipher"
)

// Stream is a resolved audio stream plus the metadata that came with it.
type Stream struct {
	VideoID       string `json:"video_id"`
	Title         string `json:"title"`
	Artist        string `json:"artist"`
	DurationSec   int    `json:"duration_seconds,omitempty"`
	Thumbnail     string `json:"thumbnail,omitempty"`
	URL           string `json:"url"`
	Itag          int    `json:"itag"`
	MimeType      string `json:"mime_type"`
	Bitrate       int    `json:"bitrate"`
	SampleRate    int    `json:"sample_rate,omitempty"`
	ContentLength int64  `json:"content_length,omitempty"`
	Client        string `json:"client"`
	Extension     string `json:"extension"`

	UserAgent string `json:"-"`
}

// Headers returns the HTTP headers the media URL expects.
func (s *Stream) Headers() map[string]string {
	h := map[string]string{"Accept-Language": "en"}
	if s.UserAgent != "" {
		h["User-Agent"] = s.UserAgent
	}
	return h
}

// GetStream resolves a playable audio URL, trying client profiles in order.
func (c *Client) GetStream(ctx context.Context, videoID string) (*Stream, error) {
	if videoID == "" {
		return nil, errors.New("empty video id")
	}
	var lastErr error
	for _, p := range playerProfiles() {
		st, err := c.playerOnce(ctx, p, videoID)
		if err != nil {
			lastErr = err
			continue
		}
		if st != nil {
			return st, nil
		}
	}
	if lastErr == nil {
		lastErr = errors.New("no audio stream available")
	}
	return nil, fmt.Errorf("resolve %s: %w", videoID, lastErr)
}

func (c *Client) playerOnce(ctx context.Context, p ClientProfile, videoID string) (*Stream, error) {
	body := map[string]any{
		"context":        c.context(p),
		"videoId":        videoID,
		"contentCheckOk": true,
		"racyCheckOk":    true,
	}
	data, err := c.post(ctx, p, "player", body)
	if err != nil {
		return nil, err
	}

	status := digStr(data, "playabilityStatus", "status")
	if status != "OK" {
		reason := digStr(data, "playabilityStatus", "reason")
		if reason == "" {
			reason = status
		}
		return nil, fmt.Errorf("%s: %s", p.Name, reason)
	}

	best := pickAudio(data)
	if best == nil {
		return nil, fmt.Errorf("%s: no audio format", p.Name)
	}

	rawURL := digStr(best, "url")
	if rawURL == "" {
		ciphered := digStr(best, "signatureCipher")
		if ciphered == "" {
			ciphered = digStr(best, "cipher")
		}
		if ciphered == "" {
			return nil, fmt.Errorf("%s: format has neither url nor cipher", p.Name)
		}
		// URL is protected. The mobile profiles usually avoid this path; when
		// they don't, best-effort decipher, then fall through to another client.
		resolved, derr := cipher.Resolve(ctx, c.HTTP, ciphered)
		if derr != nil {
			return nil, fmt.Errorf("%s: %w", p.Name, derr)
		}
		rawURL = resolved
	}

	mime := digStr(best, "mimeType")
	artist := strings.TrimSuffix(digStr(data, "videoDetails", "author"), " - Topic")
	st := &Stream{
		VideoID:       videoID,
		Title:         digStr(data, "videoDetails", "title"),
		Artist:        artist,
		DurationSec:   digInt(data, "videoDetails", "lengthSeconds"),
		Thumbnail:     lastThumb(digArr(data, "videoDetails", "thumbnail", "thumbnails")),
		URL:           rawURL,
		Itag:          digInt(best, "itag"),
		MimeType:      mime,
		Bitrate:       digInt(best, "bitrate"),
		SampleRate:    parseSampleRate(digStr(best, "audioSampleRate")),
		ContentLength: digInt64(best, "contentLength"),
		Client:        p.Name,
		Extension:     audioExt(mime),
		UserAgent:     p.UserAgent,
	}
	if !c.probeURL(ctx, st) {
		return nil, fmt.Errorf("%s: stream is preview-limited (full file not reachable)", p.Name)
	}
	return st, nil
}

// pickAudio chooses the best audio-only format. It favours MP4/AAC (itag
// 140/141) so the file is taggable without ffmpeg, but only when its bitrate
// is close to the best available.
func pickAudio(data map[string]any) map[string]any {
	var formats []any
	formats = append(formats, digArr(data, "streamingData", "adaptiveFormats")...)
	formats = append(formats, digArr(data, "streamingData", "formats")...)

	var best map[string]any
	bestScore := -1
	for _, f := range formats {
		fm, ok := f.(map[string]any)
		if !ok {
			continue
		}
		mime, _ := fm["mimeType"].(string)
		if !strings.Contains(mime, "audio/") {
			continue
		}
		bitrate := digInt(fm, "bitrate")
		score := bitrate
		if strings.Contains(mime, "audio/mp4") {
			score += 80000 // tagging bonus
		}
		if score > bestScore {
			bestScore = score
			best = fm
		}
	}
	return best
}

func audioExt(mime string) string {
	switch {
	case strings.Contains(mime, "audio/mp4"):
		return "m4a"
	case strings.Contains(mime, "audio/webm"):
		return "webm"
	case strings.Contains(mime, "audio/mpeg"):
		return "mp3"
	default:
		return "audio"
	}
}

func lastThumb(thumbs []any) string {
	if len(thumbs) == 0 {
		return ""
	}
	return digStr(thumbs[len(thumbs)-1], "url")
}

func parseSampleRate(s string) int {
	var n int
	for _, r := range s {
		if r < '0' || r > '9' {
			break
		}
		n = n*10 + int(r-'0')
	}
	return n
}
