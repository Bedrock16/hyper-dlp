package download

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
)

// googlevideo rejects open-ended ranges (HTTP 403) for some client profiles, so
// we always request a bounded chunk. VISIONOS allows very large bounded ranges
// (even the whole file), so we start large and halve on rejection to stay fast
// for full-file URLs while still working with stricter clients.
const (
	maxChunk = 16 << 20
	minChunk = 1 << 20
)

// ToFile streams rawurl to dest in bounded ranges, resuming a previous ".part"
// file when present.
func ToFile(ctx context.Context, hc *http.Client, rawurl, dest string, headers map[string]string, contentLength int64) error {
	part := dest + ".part"
	var offset int64
	if fi, err := os.Stat(part); err == nil {
		offset = fi.Size()
	}
	f, err := os.OpenFile(part, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()

	total := contentLength
	pr := &progress{total: total}
	chunk := int64(maxChunk)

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
		case http.StatusForbidden:
			resp.Body.Close()
			if chunk > minChunk {
				chunk /= 2 // this range size was rejected; try smaller
				continue
			}
			return fmt.Errorf("download: HTTP %d (range rejected)", resp.StatusCode)
		default:
			resp.Body.Close()
			return fmt.Errorf("download: HTTP %d", resp.StatusCode)
		}

		if total <= 0 {
			total = discoverTotal(resp, offset)
		}

		pr.done = offset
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
	done  int64
	total int64
	last  int64
}

func (p *progress) Write(b []byte) (int, error) {
	p.done += int64(len(b))
	if p.done-p.last > 512<<10 {
		p.last = p.done
		p.render()
	}
	return len(b), nil
}

func (p *progress) render() {
	if p.total > 0 {
		fmt.Fprintf(os.Stderr, "\r  %s / %s (%.0f%%)", human(p.done), human(p.total), float64(p.done)/float64(p.total)*100)
	} else {
		fmt.Fprintf(os.Stderr, "\r  %s", human(p.done))
	}
}

func (p *progress) finish() {
	p.render()
	fmt.Fprintln(os.Stderr)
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
