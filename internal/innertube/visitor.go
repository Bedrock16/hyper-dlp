package innertube

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// visitorData rarely needs to change, but every request that includes it avoids
// LOGIN_REQUIRED on music-only tracks. Fetching it costs an extra HTTPS round
// trip, so we cache it on disk between runs.

const visitorTTL = 12 * time.Hour

type visitorCache struct {
	Data string    `json:"data"`
	At   time.Time `json:"at"`
}

// Visitor returns a cached visitorData when fresh, otherwise fetches and caches
// one.
func (c *Client) Visitor(ctx context.Context) (string, error) {
	if v := readVisitorCache(); v != "" {
		return v, nil
	}
	v, err := c.FetchVisitorData(ctx)
	if err != nil {
		return "", err
	}
	writeVisitorCache(v)
	return v, nil
}

func visitorCachePath() string {
	dir, err := os.UserCacheDir()
	if err != nil || dir == "" {
		return ""
	}
	return filepath.Join(dir, "hyper-dlp", "visitor.json")
}

func readVisitorCache() string {
	p := visitorCachePath()
	if p == "" {
		return ""
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	var vc visitorCache
	if json.Unmarshal(b, &vc) != nil || vc.Data == "" {
		return ""
	}
	if time.Since(vc.At) > visitorTTL {
		return ""
	}
	return vc.Data
}

func writeVisitorCache(v string) {
	p := visitorCachePath()
	if p == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return
	}
	b, err := json.Marshal(visitorCache{Data: v, At: time.Now()})
	if err != nil {
		return
	}
	_ = os.WriteFile(p, b, 0o644)
}
