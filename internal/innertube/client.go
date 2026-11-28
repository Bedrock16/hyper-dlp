package innertube

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
)

// ClientProfile is one YouTube "client" (a device/app identity YouTube knows).
// Different clients return different streamingData; the mobile ones frequently
// hand back a ready-to-use googlevideo URL with no signature to decipher.
type ClientProfile struct {
	Name       string
	Version    string
	ClientID   string
	UserAgent  string
	APIHost    string
	AndroidSDK int
}

const (
	webUA       = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"
	androidVRUA = "com.google.android.apps.youtube.vr.oculus/1.65.10 (Linux; U; Android 12; GB) gzip"
	iosUA       = "com.google.ios.youtube/20.10.4 (iPhone16,2; U; CPU iOS 18_3_2 like Mac OS X; en_US)"
	visionOSUA  = "Mozilla/5.0 (Macintosh; Intel Mac OS X 14_6_1) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Safari/605.1.15"
	tvUA        = "Mozilla/5.0 (ChromiumStylePlatform) Cobalt/Version"
	androidUA   = "com.google.android.youtube/19.35.36 (Linux; U; Android 11) gzip"
)

var (
	webRemix  = ClientProfile{Name: "WEB_REMIX", Version: "1.20260222.01.00", ClientID: "67", APIHost: "music.youtube.com", UserAgent: webUA}
	androidVR = ClientProfile{Name: "ANDROID_VR", Version: "1.65.10", ClientID: "28", APIHost: "www.youtube.com", UserAgent: androidVRUA, AndroidSDK: 32}
	ios       = ClientProfile{Name: "IOS", Version: "20.10.4", ClientID: "5", APIHost: "www.youtube.com", UserAgent: iosUA}
	visionos  = ClientProfile{Name: "VISIONOS", Version: "1.02.00", ClientID: "101", APIHost: "www.youtube.com", UserAgent: visionOSUA}
	tvhtml5   = ClientProfile{Name: "TVHTML5", Version: "7.20240101.00.00", ClientID: "7", APIHost: "www.youtube.com", UserAgent: tvUA}
	android   = ClientProfile{Name: "ANDROID", Version: "19.35.36", ClientID: "3", APIHost: "www.youtube.com", UserAgent: androidUA, AndroidSDK: 30}
)

// playerProfiles is tried in order when resolving an audio stream. VISIONOS
// first because it tends to serve the whole file; ANDROID_VR/IOS often hand out
// a ~1 MiB preview URL that 403s beyond the first chunk, which probeURL catches.
func playerProfiles() []ClientProfile {
	return []ClientProfile{visionos, androidVR, ios, tvhtml5, android}
}

// Client is a thin InnerTube HTTP client.
type Client struct {
	HTTP        *http.Client
	VisitorData string
	Language    string
	Region      string
}

func New() *Client {
	return &Client{
		HTTP:     &http.Client{Timeout: 45 * time.Second},
		Language: "en",
		Region:   "US",
	}
}

func (c *Client) context(p ClientProfile) map[string]any {
	client := map[string]any{
		"clientName":    p.Name,
		"clientVersion": p.Version,
		"hl":            c.Language,
		"gl":            c.Region,
	}
	if p.AndroidSDK > 0 {
		client["androidSdkVersion"] = p.AndroidSDK
	}
	if c.VisitorData != "" {
		client["visitorData"] = c.VisitorData
	}
	return map[string]any{"client": client}
}

func (c *Client) post(ctx context.Context, p ClientProfile, endpoint string, body map[string]any) (map[string]any, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	endpoint = strings.TrimPrefix(endpoint, "/")
	u := fmt.Sprintf("https://%s/youtubei/v1/%s?prettyPrint=false", p.APIHost, endpoint)
	var lastErr error
	for attempt := 0; attempt < 4; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(1<<uint(attempt-1)) * 500 * time.Millisecond):
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(payload))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", p.UserAgent)
		req.Header.Set("X-YouTube-Client-Name", p.ClientID)
		req.Header.Set("X-YouTube-Client-Version", p.Version)
		req.Header.Set("Origin", "https://"+p.APIHost)
		req.Header.Set("Referer", "https://"+p.APIHost+"/")
		req.Header.Set("Accept-Language", c.Language)
		if c.VisitorData != "" {
			req.Header.Set("X-Goog-Visitor-Id", c.VisitorData)
		}

		resp, err := c.HTTP.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		raw, rerr := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
		resp.Body.Close()
		if rerr != nil {
			lastErr = rerr
			continue
		}
		if resp.StatusCode == http.StatusOK {
			dec := json.NewDecoder(bytes.NewReader(raw))
			dec.UseNumber()
			var out map[string]any
			if err := dec.Decode(&out); err != nil {
				return nil, fmt.Errorf("decode %s: %w", endpoint, err)
			}
			return out, nil
		}
		lastErr = fmt.Errorf("innertube %s (%s): HTTP %d", endpoint, p.Name, resp.StatusCode)
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
			continue
		}
		return nil, lastErr
	}
	return nil, lastErr
}

// FetchVisitorData grabs a visitor id, which some clients require to avoid
// LOGIN_REQUIRED on music-only tracks.
func (c *Client) FetchVisitorData(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://www.youtube.com/sw.js_data", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", webUA)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", err
	}
	s := string(raw)
	if i := strings.Index(s, "\n"); strings.HasPrefix(s, ")]}'") && i >= 0 {
		s = s[i+1:]
	}
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	var data []any
	if err := dec.Decode(&data); err != nil {
		return "", err
	}
	if v := digStr(data, "0", "2", "0", "0", "13"); v != "" {
		return v, nil
	}
	// The sw.js_data layout drifts; fall back to a recursive hunt.
	var vals []any
	findAll(data, "visitorData", &vals)
	if len(vals) > 0 {
		if s, ok := vals[0].(string); ok {
			return s, nil
		}
	}
	return "", fmt.Errorf("visitorData not found")
}

// probeURL checks that the whole file is reachable, not just a 1 MiB preview.
// googlevideo answers a bounded single-byte range at the end of the file with
// 206 when the URL is fully playable, and 403 when it is preview-limited.
func (c *Client) probeURL(ctx context.Context, st *Stream) bool {
	if st.ContentLength <= 0 {
		return true
	}
	last := st.ContentLength - 1
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, st.URL, nil)
	if err != nil {
		return false
	}
	for k, v := range st.Headers() {
		req.Header.Set(k, v)
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", last, last))
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<10))
	switch resp.StatusCode {
	case http.StatusPartialContent, http.StatusOK:
		return true
	default:
		return false
	}
}

// ExtractVideoID accepts a bare id, a watch URL, a youtu.be link or a
// music.youtube.com link and returns the 11-char video id.
func ExtractVideoID(s string) string {
	s = strings.TrimSpace(s)
	if !strings.ContainsAny(s, "/?&") && len(s) == 11 {
		return s
	}
	u, err := url.Parse(s)
	if err != nil {
		return s
	}
	if v := u.Query().Get("v"); v != "" {
		return v
	}
	if strings.Contains(u.Host, "youtu.be") {
		return strings.Trim(path.Base(u.Path), "/")
	}
	return path.Base(strings.TrimSuffix(u.Path, "/"))
}
