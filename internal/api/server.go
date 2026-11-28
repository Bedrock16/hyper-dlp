// Package api exposes the InnerTube client as a small JSON + streaming HTTP API.
package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"hyper-dlp/internal/innertube"
)

// Server serves the hyper-dlp HTTP API.
type Server struct {
	client *innertube.Client
	cache  *streamCache
}

func New(c *innertube.Client) *Server {
	return &Server{client: c, cache: newStreamCache()}
}

// Handler wires all routes. The API is intentionally open (CORS *) so any web
// app, mobile app or script can call it directly.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleIndex)
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "service": "hyper-dlp"})
	})
	mux.HandleFunc("/search", s.handleSearch)
	mux.HandleFunc("/suggest", s.handleSuggest)
	mux.HandleFunc("/song/", s.handleSong)
	mux.HandleFunc("/stream/", s.handleStream)
	mux.HandleFunc("/artist/", s.handleBrowse)
	mux.HandleFunc("/album/", s.handleBrowse)
	mux.HandleFunc("/playlist/", s.handleBrowse)
	mux.HandleFunc("/radio/", s.handleRadio)
	mux.HandleFunc("/browse", s.handleBrowseQuery)
	mux.HandleFunc("/home", s.handleHome)
	return withCORS(mux)
}

// ---- routes -----------------------------------------------------------------

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = io.WriteString(w, indexHTML)
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeError(w, http.StatusBadRequest, fmt.Errorf("missing ?q="))
		return
	}
	kind := r.URL.Query().Get("type")
	if kind == "" {
		kind = "songs"
	}
	limit := atoiDefault(r.URL.Query().Get("limit"), 20)
	items, err := s.client.SearchType(r.Context(), q, kind, limit)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"query": q, "type": kind, "results": items})
}

func (s *Server) handleSuggest(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeError(w, http.StatusBadRequest, fmt.Errorf("missing ?q="))
		return
	}
	out, err := s.client.Suggestions(r.Context(), q)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"query": q, "suggestions": out})
}

func (s *Server) handleSong(w http.ResponseWriter, r *http.Request) {
	id := innertube.ExtractVideoID(strings.TrimPrefix(r.URL.Path, "/song/"))
	if id == "" {
		writeError(w, http.StatusBadRequest, fmt.Errorf("missing video id"))
		return
	}
	st, err := s.resolve(r.Context(), id, qualityFromQuery(r))
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// handleStream serves either resolved JSON (/stream/{id}) or the proxied audio
// bytes (/stream/{id}/audio).
func (s *Server) handleStream(w http.ResponseWriter, r *http.Request) {
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/stream/"), "/")
	if rest == "" {
		writeError(w, http.StatusBadRequest, fmt.Errorf("missing video id"))
		return
	}
	if strings.HasSuffix(rest, "/audio") {
		s.proxyAudio(w, r, innertube.ExtractVideoID(strings.TrimSuffix(rest, "/audio")))
		return
	}
	st, err := s.resolve(r.Context(), innertube.ExtractVideoID(rest), qualityFromQuery(r))
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleBrowse(w http.ResponseWriter, r *http.Request) {
	id := ""
	switch {
	case strings.HasPrefix(r.URL.Path, "/artist/"):
		id = strings.TrimPrefix(r.URL.Path, "/artist/")
	case strings.HasPrefix(r.URL.Path, "/album/"):
		id = strings.TrimPrefix(r.URL.Path, "/album/")
	case strings.HasPrefix(r.URL.Path, "/playlist/"):
		id = strings.TrimPrefix(r.URL.Path, "/playlist/")
		if id != "" && !strings.HasPrefix(id, "VL") {
			id = "VL" + id
		}
	}
	id = strings.Trim(id, "/")
	if id == "" {
		writeError(w, http.StatusBadRequest, fmt.Errorf("missing browse id"))
		return
	}
	page, err := s.client.Browse(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) handleBrowseQuery(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		writeError(w, http.StatusBadRequest, fmt.Errorf("missing ?id="))
		return
	}
	page, err := s.client.Browse(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) handleHome(w http.ResponseWriter, r *http.Request) {
	page, err := s.client.Browse(r.Context(), "FEmusic_home")
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) handleRadio(w http.ResponseWriter, r *http.Request) {
	id := innertube.ExtractVideoID(strings.TrimPrefix(r.URL.Path, "/radio/"))
	if id == "" {
		writeError(w, http.StatusBadRequest, fmt.Errorf("missing video id"))
		return
	}
	page, err := s.client.Next(r.Context(), id, strings.TrimSpace(r.URL.Query().Get("playlist")))
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

// ---- streaming proxy --------------------------------------------------------

func (s *Server) proxyAudio(w http.ResponseWriter, r *http.Request, id string) {
	ctx := r.Context()
	if id == "" {
		writeError(w, http.StatusBadRequest, fmt.Errorf("missing video id"))
		return
	}
	q := qualityFromQuery(r)
	st, err := s.resolve(ctx, id, q)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}

	total := st.ContentLength
	if total <= 0 {
		if t, perr := s.probeTotal(ctx, st); perr == nil {
			total = t
		}
	}
	if total <= 0 {
		writeError(w, http.StatusBadGateway, fmt.Errorf("unknown content length"))
		return
	}

	start, end := int64(0), total-1
	if rh := r.Header.Get("Range"); rh != "" {
		if a, b, ok := parseRangeHeader(rh, total); ok {
			start, end = a, b
		}
	}
	if start >= total {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", total))
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return
	}
	if end > total-1 {
		end = total - 1
	}

	resp, err := s.upstreamAudio(ctx, st, start, end)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	// A cached URL can expire mid-session: invalidate it, re-resolve and retry.
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusGone {
		resp.Body.Close()
		s.cache.del(id + "|" + q.String())
		if st2, rerr := s.resolve(ctx, id, q); rerr == nil {
			if resp2, rerr2 := s.upstreamAudio(ctx, st2, start, end); rerr2 == nil {
				st, resp = st2, resp2
			}
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent && resp.StatusCode != http.StatusOK {
		writeError(w, http.StatusBadGateway, fmt.Errorf("upstream HTTP %d", resp.StatusCode))
		return
	}

	w.Header().Set("Content-Type", st.MimeType)
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Content-Length", strconv.FormatInt(end-start+1, 10))
	w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, total))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusPartialContent)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = io.Copy(w, resp.Body)
}

func (s *Server) upstreamAudio(ctx context.Context, st *innertube.Stream, start, end int64) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, st.URL, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range st.Headers() {
		req.Header.Set(k, v)
	}
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end))
	return s.client.HTTP.Do(req)
}

func (s *Server) probeTotal(ctx context.Context, st *innertube.Stream) (int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, st.URL, nil)
	if err != nil {
		return 0, err
	}
	for k, v := range st.Headers() {
		req.Header.Set(k, v)
	}
	req.Header.Set("Range", "bytes=0-0")
	resp, err := s.client.HTTP.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<10))
	if cr := resp.Header.Get("Content-Range"); cr != "" {
		if i := strings.IndexByte(cr, '/'); i >= 0 {
			return strconv.ParseInt(cr[i+1:], 10, 64)
		}
	}
	return 0, fmt.Errorf("no content-range")
}

// ---- cache ------------------------------------------------------------------

type cachedStream struct {
	st  *innertube.Stream
	exp time.Time
}

type streamCache struct {
	mu sync.Mutex
	m  map[string]cachedStream
}

func newStreamCache() *streamCache { return &streamCache{m: map[string]cachedStream{}} }

func (c *streamCache) get(id string) *innertube.Stream {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.m[id]
	if !ok || time.Now().After(v.exp) {
		delete(c.m, id)
		return nil
	}
	return v.st
}

func (c *streamCache) set(key string, st *innertube.Stream) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.m[key] = cachedStream{st: st, exp: time.Now().Add(30 * time.Minute)}
}

func (c *streamCache) del(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.m, key)
}

func (s *Server) resolve(ctx context.Context, id string, q innertube.Quality) (*innertube.Stream, error) {
	key := id + "|" + q.String()
	if st := s.cache.get(key); st != nil {
		return st, nil
	}
	st, err := s.client.GetStreamQuality(ctx, id, q)
	if err != nil {
		return nil, err
	}
	s.cache.set(key, st)
	return st, nil
}

func qualityFromQuery(r *http.Request) innertube.Quality {
	if q, ok := innertube.ParseQuality(r.URL.Query().Get("quality")); ok {
		return q
	}
	return innertube.QualityAuto
}

// ---- helpers ----------------------------------------------------------------

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Range, Content-Type")
		w.Header().Set("Access-Control-Expose-Headers", "Content-Length, Content-Range, Accept-Ranges")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]any{"error": err.Error()})
}

func atoiDefault(s string, def int) int {
	if s == "" {
		return def
	}
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 {
		return def
	}
	return n
}

func parseRangeHeader(h string, total int64) (start, end int64, ok bool) {
	h = strings.TrimSpace(h)
	if !strings.HasPrefix(h, "bytes=") {
		return 0, total - 1, false
	}
	spec := strings.TrimPrefix(h, "bytes=")
	if i := strings.IndexByte(spec, ','); i >= 0 {
		spec = spec[:i]
	}
	parts := strings.SplitN(spec, "-", 2)
	if len(parts) != 2 {
		return 0, total - 1, false
	}
	start, end = 0, total-1
	if parts[0] != "" {
		v, err := strconv.ParseInt(parts[0], 10, 64)
		if err != nil {
			return 0, total - 1, false
		}
		start = v
	}
	if parts[1] != "" {
		v, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil {
			return 0, total - 1, false
		}
		end = v
	}
	if end < start {
		return 0, total - 1, false
	}
	return start, end, true
}
