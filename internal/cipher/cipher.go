// Package cipher resolves YouTube's signatureCipher URLs.
//
// This is a best-effort, pure-Go implementation of the classic decipher. It is
// only reached when a client returns a protected URL; the mobile profiles used
// by the innertube package normally return plain URLs and never land here.
//
// When YouTube's player obfuscates the decipher behind helper objects (which
// changes over time), Resolve returns an explicit error so the caller can try
// another client profile. For maximum robustness wire in yt-dlp as a fallback.
package cipher

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var playerHashRe = regexp.MustCompile(`/s/player/([A-Za-z0-9_-]+)/`)

// Resolve turns a signatureCipher blob into a signed, playable URL.
func Resolve(ctx context.Context, hc *http.Client, blob string) (string, error) {
	vals, err := url.ParseQuery(blob)
	if err != nil {
		return "", fmt.Errorf("cipher: parse: %w", err)
	}
	raw := vals.Get("url")
	if raw == "" {
		return "", fmt.Errorf("cipher: missing url")
	}
	s := vals.Get("s")
	if s == "" {
		return raw, nil
	}
	sp := vals.Get("sp")
	if sp == "" {
		sp = "signature"
	}

	js, err := fetchPlayerJS(ctx, hc)
	if err != nil {
		return "", err
	}
	sig, err := decipherSignature(s, js)
	if err != nil {
		return "", err
	}

	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set(sp, sig)
	q.Set("ratebypass", "yes")
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func fetchPlayerJS(ctx context.Context, hc *http.Client) (string, error) {
	hash, err := fetchPlayerHash(ctx, hc)
	if err != nil {
		return "", err
	}
	var lastErr error
	for _, lang := range []string{"en_US", "en_GB"} {
		u := fmt.Sprintf("https://www.youtube.com/s/player/%s/player_ias.vflset/%s/base.js", hash, lang)
		body, err := get(ctx, hc, u)
		if err == nil && len(body) > 0 {
			return string(body), nil
		}
		lastErr = err
	}
	return "", fmt.Errorf("cipher: fetch player js: %w", lastErr)
}

func fetchPlayerHash(ctx context.Context, hc *http.Client) (string, error) {
	body, err := get(ctx, hc, "https://www.youtube.com/iframe_api")
	if err != nil {
		return "", err
	}
	m := playerHashRe.FindStringSubmatch(string(body))
	if len(m) < 2 {
		return "", fmt.Errorf("cipher: player hash not found")
	}
	return m[1], nil
}

func get(ctx context.Context, hc *http.Client, u string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64)")
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: HTTP %d", u, resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 12<<20))
}

// ---- signature deciphering --------------------------------------------------

type op struct {
	pos  int
	kind string
	a, b int
}

func decipherSignature(sig, js string) (string, error) {
	body, err := findSigFunction(js)
	if err != nil {
		return "", err
	}
	ops := parseOps(body)
	if len(ops) == 0 {
		return "", fmt.Errorf("cipher: no operations found in signature function")
	}
	b := []byte(sig)
	for _, o := range ops {
		switch o.kind {
		case "reverse":
			for i, j := 0, len(b)-1; i < j; i, j = i+1, j-1 {
				b[i], b[j] = b[j], b[i]
			}
		case "slice":
			if o.a < len(b) {
				b = b[o.a:]
			} else {
				b = nil
			}
		case "swap":
			if o.a < len(b) && o.b < len(b) {
				b[o.a], b[o.b] = b[o.b], b[o.a]
			}
		}
	}
	return string(b), nil
}

// findSigFunction locates the function whose body splits and rejoins a string.
func findSigFunction(js string) (string, error) {
	re := regexp.MustCompile(`function\(([a-zA-Z0-9_$]+)\)\{`)
	for _, loc := range re.FindAllStringSubmatchIndex(js, -1) {
		open := loc[1] - 1
		end, ok := matchBrace(js, open)
		if !ok {
			continue
		}
		body := js[loc[1]:end]
		if strings.Contains(body, `.split("")`) && strings.Contains(body, `.join("")`) {
			return body, nil
		}
	}
	return "", fmt.Errorf("cipher: signature function not found (player uses helper indirection)")
}

func parseOps(body string) []op {
	var ops []op
	for _, m := range regexp.MustCompile(`\.reverse\(\)`).FindAllStringIndex(body, -1) {
		ops = append(ops, op{pos: m[0], kind: "reverse"})
	}
	for _, m := range regexp.MustCompile(`\.slice\(\s*(\d+)\s*\)`).FindAllStringSubmatchIndex(body, -1) {
		n, _ := strconv.Atoi(body[m[2]:m[3]])
		ops = append(ops, op{pos: m[0], kind: "slice", a: n})
	}
	for _, m := range regexp.MustCompile(`\.splice\(\s*0\s*,\s*(\d+)\s*\)`).FindAllStringSubmatchIndex(body, -1) {
		n, _ := strconv.Atoi(body[m[2]:m[3]])
		ops = append(ops, op{pos: m[0], kind: "slice", a: n})
	}
	for _, m := range regexp.MustCompile(`([a-zA-Z0-9_$]+)\[(\d+)\]\s*=\s*\1\[(\d+)\]`).FindAllStringSubmatchIndex(body, -1) {
		i, _ := strconv.Atoi(body[m[4]:m[5]])
		j, _ := strconv.Atoi(body[m[6]:m[7]])
		ops = append(ops, op{pos: m[0], kind: "swap", a: i, b: j})
	}
	sort.Slice(ops, func(i, j int) bool { return ops[i].pos < ops[j].pos })
	return ops
}

// matchBrace returns the index of the brace closing the one at open.
func matchBrace(s string, open int) (int, bool) {
	if open < 0 || open >= len(s) || s[open] != '{' {
		return 0, false
	}
	depth := 0
	var inStr byte
	for i := open; i < len(s); i++ {
		ch := s[i]
		if inStr != 0 {
			if ch == '\\' {
				i++
				continue
			}
			if ch == inStr {
				inStr = 0
			}
			continue
		}
		switch ch {
		case '"', '\'', '`':
			inStr = ch
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i, true
			}
		}
	}
	return 0, false
}
