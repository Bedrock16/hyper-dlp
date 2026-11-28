package download

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// googlevideo rejects open-ended ranges (HTTP 403) for some client profiles, so
// we always request a bounded range. VISIONOS allows very large bounded ranges,
// so the sequential path starts large and halves on rejection.
const (
	maxChunk = 16 << 20
	minChunk = 1 << 20

	parallelThreshold = 6 << 20
	parallelChunk     = 4 << 20
	parallelWorkers   = 4

	maxRefreshes = 3
)

// Refresher re-resolves a fresh stream URL when the current one expires or is
// rejected.
type Refresher func(ctx context.Context) (url string, headers map[string]string, err error)

// ToFile streams rawurl to dest, resuming a previous ".part" file when present.
// A 403/410/429 triggers refresh (when provided) and resume, so long downloads
// survive URL expiry.
func ToFile(ctx context.Context, hc *http.Client, rawurl, dest string, headers map[string]string, contentLength int64, refresh Refresher) error {
	part := dest + ".part"
	var offset int64
	if fi, err := os.Stat(part); err == nil {
		offset = fi.Size()
	}

	if offset == 0 && contentLength >= parallelThreshold {
		if err := parallelDownload(ctx, hc, rawurl, part, headers, contentLength); err == nil {
			return os.Rename(part, dest)
		}
		// Server refused concurrent ranges (or something else): restart cleanly
		// and let the resumable path (with refresh) take over.
		_ = os.Remove(part)
		offset = 0
	}
	return sequentialDownload(ctx, hc, rawurl, part, dest, headers, contentLength, offset, refresh)
}

func sequentialDownload(ctx context.Context, hc *http.Client, rawurl, part, dest string, headers map[string]string, contentLength, offset int64, refresh Refresher) error {
	f, err := os.OpenFile(part, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()

	total := contentLength
	pr := &progress{total: total}
	chunk := int64(maxChunk)
	refreshes := 0

	for total <= 0 || offset < total {
		end := offset + chunk - 1
		if total > 0 && end > total-1 {
			end = total - 1
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawurl, nil)
		if err != nil {
			return err
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		req.Header.Set("Accept-Encoding", "identity")
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", offset, end))

		resp, err := hc.Do(req)
		if err != nil {
			return err
		}

		switch resp.StatusCode {
		case http.StatusPartialContent:
			// expected
		case http.StatusOK:
			// Server ignored the range and sent everything: restart cleanly.
			if offset > 0 {
				f.Close()
				if err := os.Remove(part); err != nil {
					resp.Body.Close()
					return err
				}
				if f, err = os.OpenFile(part, os.O_CREATE|os.O_WRONLY, 0o644); err != nil {
					resp.Body.Close()
					return err
				}
				offset = 0
			}
		case http.StatusRequestedRangeNotSatisfiable:
			resp.Body.Close()
			total = offset
			continue
		case http.StatusForbidden, http.StatusGone, http.StatusTooManyRequests:
			code := resp.StatusCode
			resp.Body.Close()
			// Expired URL or throttling: re-resolve and resume from where we are.
			if refresh != nil && refreshes < maxRefreshes && (code == http.StatusTooManyRequests || code == http.StatusGone || urlExpired(rawurl)) {
				if u, h, rerr := refresh(ctx); rerr == nil {
					refreshes++
					rawurl, headers = u, h
					backoff(refreshes)
					continue
				}
			}
			if code == http.StatusForbidden && chunk > minChunk {
				chunk /= 2 // this range size was rejected; try smaller
				continue
			}
			if refresh != nil && refreshes < maxRefreshes {
				if u, h, rerr := refresh(ctx); rerr == nil {
					refreshes++
					rawurl, headers = u, h
					backoff(refreshes)
					continue
				}
			}
			return fmt.Errorf("download: HTTP %d", code)
		default:
			resp.Body.Close()
			return fmt.Errorf("download: HTTP %d", resp.StatusCode)
		}

		if total <= 0 {
			total = discoverTotal(resp, offset)
		}

		pr.set(offset)
		n, copyErr := io.Copy(f, io.TeeReader(resp.Body, pr))
		resp.Body.Close()
		if copyErr != nil {
			return copyErr
		}
		if n == 0 {
			break
		}
		offset += n
	}

	if err := f.Close(); err != nil {
		return err
	}
	if total > 0 && offset < total {
		return fmt.Errorf("download: truncated (%d/%d bytes)", offset, total)
	}
	pr.finish()
	return os.Rename(part, dest)
}

// parallelDownload fetches the file in fixed-size ranges across several
// connections, writing each chunk at its file offset.
func parallelDownload(ctx context.Context, hc *http.Client, rawurl, part string, headers map[string]string, total int64) error {
	f, err := os.Create(part)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := f.Truncate(total); err != nil {
		return err
	}

	pr := &progress{total: total}
	jobs := make(chan [2]int64)
	errCh := make(chan error, parallelWorkers)

	var wg sync.WaitGroup
	for i := 0; i < parallelWorkers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				if err := fetchRange(ctx, hc, rawurl, headers, j[0], j[1], f, pr); err != nil {
					select {
					case errCh <- err:
					default:
					}
					return
				}
			}
		}()
	}

	var failed error
sendLoop:
	for start := int64(0); start < total; start += parallelChunk {
		end := start + parallelChunk - 1
		if end > total-1 {
			end = total - 1
		}
		select {
		case jobs <- [2]int64{start, end}:
		case failed = <-errCh:
			break sendLoop
		}
	}
	close(jobs)
	wg.Wait()
	if failed == nil {
		select {
		case failed = <-errCh:
		default:
		}
	}
	if failed != nil {
		return failed
	}
	pr.finish()
	return nil
}

func fetchRange(ctx context.Context, hc *http.Client, rawurl string, headers map[string]string, start, end int64, w io.WriterAt, pr *progress) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawurl, nil)
	if err != nil {
		return err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end))

	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent && resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	buf := make([]byte, 64<<10)
	pos := start
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := w.WriteAt(buf[:n], pos); werr != nil {
				return werr
			}
			pos += int64(n)
			pr.add(int64(n))
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return rerr
		}
	}
	return nil
}

// urlExpired reports whether a googlevideo URL's `expire` timestamp has passed
// (with a small safety margin).
func urlExpired(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	e := u.Query().Get("expire")
	if e == "" {
		return false
	}
	sec, err := strconv.ParseInt(e, 10, 64)
	if err != nil {
		return false
	}
	return time.Now().Unix() > sec-60
}

func backoff(n int) {
	d := time.Duration(1<<uint(n-1)) * 400 * time.Millisecond
	if d > 5*time.Second {
		d = 5 * time.Second
	}
	time.Sleep(d)
}

func discoverTotal(resp *http.Response, offset int64) int64 {
	if cr := resp.Header.Get("Content-Range"); cr != "" {
		if i := strings.IndexByte(cr, '/'); i >= 0 && i+1 < len(cr) {
			if t, err := strconv.ParseInt(cr[i+1:], 10, 64); err == nil {
				return t
			}
		}
	}
	if cl := resp.Header.Get("Content-Length"); cl != "" {
		if n, err := strconv.ParseInt(cl, 10, 64); err == nil {
			return n + offset
		}
	}
	return 0
}

// Fetch downloads a small resource (e.g. cover art) fully into memory.
func Fetch(ctx context.Context, hc *http.Client, rawurl string) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawurl, nil)
	if err != nil {
		return nil, "", err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("fetch %s: HTTP %d", rawurl, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 12<<20))
	if err != nil {
		return nil, "", err
	}
	return data, resp.Header.Get("Content-Type"), nil
}

type progress struct {
	mu    sync.Mutex
	done  int64
	total int64
	last  int64
}

func (p *progress) Write(b []byte) (int, error) {
	p.add(int64(len(b)))
	return len(b), nil
}

func (p *progress) add(n int64) {
	p.mu.Lock()
	p.done += n
	show := p.done-p.last > 512<<10
	if show {
		p.last = p.done
	}
	done, total := p.done, p.total
	p.mu.Unlock()
	if show {
		renderProgress(done, total)
	}
}

func (p *progress) set(n int64) {
	p.mu.Lock()
	p.done, p.last = n, n
	done, total := p.done, p.total
	p.mu.Unlock()
	renderProgress(done, total)
}

func (p *progress) finish() {
	p.mu.Lock()
	done, total := p.done, p.total
	p.mu.Unlock()
	renderProgress(done, total)
	fmt.Fprintln(os.Stderr)
}

func renderProgress(done, total int64) {
	if total > 0 {
		fmt.Fprintf(os.Stderr, "\r  %s / %s (%.0f%%)", human(done), human(total), float64(done)/float64(total)*100)
	} else {
		fmt.Fprintf(os.Stderr, "\r  %s", human(done))
	}
}

func human(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for x := n / unit; x >= unit; x /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}
