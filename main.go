package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"hyper-dlp/internal/api"
	"hyper-dlp/internal/download"
	"hyper-dlp/internal/innertube"
	"hyper-dlp/internal/tag"
)

const usage = `hyper-dlp - lightweight YouTube Music grabber + API

Usage:
  hyper-dlp search   <query> [--limit N] [--json]
  hyper-dlp url      <videoId|URL> [--json]
  hyper-dlp download <videoId|URL> [-o DIR] [--name NAME] [--quality Q] [--no-tag] [--json]
  hyper-dlp serve    [--addr :8080]
  hyper-dlp browse   <browseId> [--json]
  hyper-dlp radio    <videoId|URL> [--json]

Examples:
  hyper-dlp search "lo-fi beats" --limit 5
  hyper-dlp download "https://music.youtube.com/watch?v=dQw4w9WgXcQ" -o music
  hyper-dlp serve --addr :8080
`

func main() {
	if len(os.Args) < 2 {
		fmt.Print(usage)
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "search", "s":
		err = cmdSearch(os.Args[2:])
	case "url":
		err = cmdURL(os.Args[2:])
	case "download", "dl", "d":
		err = cmdDownload(os.Args[2:])
	case "serve", "server":
		err = cmdServe(os.Args[2:])
	case "browse":
		err = cmdBrowse(os.Args[2:])
	case "radio", "r":
		err = cmdRadio(os.Args[2:])
	case "help", "-h", "--help":
		fmt.Print(usage)
		return
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", os.Args[1], usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

// ---- tiny flag parser (flags may appear before or after the positional) ------

type argSet struct {
	vals map[string]string
	pos  []string
}

func parseFlags(args []string, valueFlags ...string) *argSet {
	vf := map[string]bool{}
	for _, v := range valueFlags {
		vf[v] = true
	}
	as := &argSet{vals: map[string]string{}}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") && a != "-" {
			name := strings.TrimLeft(a, "-")
			if eq := strings.Index(name, "="); eq >= 0 {
				as.vals[name[:eq]] = name[eq+1:]
				continue
			}
			if vf[name] {
				if i+1 < len(args) {
					as.vals[name] = args[i+1]
					i++
				}
				continue
			}
			as.vals[name] = "true"
			continue
		}
		as.pos = append(as.pos, a)
	}
	return as
}

func (a *argSet) has(name string) bool { return a.vals[name] == "true" }
func (a *argSet) get(names ...string) string {
	for _, n := range names {
		if v, ok := a.vals[n]; ok {
			return v
		}
	}
	return ""
}

func parseQuality(as *argSet) (innertube.Quality, error) {
	s := as.get("quality", "q")
	if s == "" {
		return innertube.QualityAuto, nil
	}
	q, ok := innertube.ParseQuality(s)
	if !ok {
		return innertube.QualityAuto, fmt.Errorf("unknown quality %q (use auto|high|opus|aac|low)", s)
	}
	return q, nil
}

// ---- commands ---------------------------------------------------------------

func newClient(ctx context.Context) *innertube.Client {
	c := innertube.New()
	if vd, err := c.Visitor(ctx); err == nil {
		c.VisitorData = vd
	}
	return c
}

func cmdSearch(args []string) error {
	as := parseFlags(args, "limit", "n")
	query := strings.Join(as.pos, " ")
	if query == "" {
		return fmt.Errorf("missing search query")
	}
	limit := 10
	if v := as.get("limit", "n"); v != "" {
		fmt.Sscanf(v, "%d", &limit)
	}

	ctx := context.Background()
	tracks, err := newClient(ctx).Search(ctx, query, limit)
	if err != nil {
		return err
	}
	if as.has("json") {
		return printJSON(tracks)
	}
	for i, t := range tracks {
		line := fmt.Sprintf("%2d. %s", i+1, t.Title)
		if t.Artists != "" {
			line += "  -  " + t.Artists
		}
		fmt.Println(line)
		meta := t.VideoID
		if t.Album != "" {
			meta += "  |  " + t.Album
		}
		if t.Duration != "" {
			meta += "  |  " + t.Duration
		}
		fmt.Println("    " + meta)
	}
	return nil
}

func cmdURL(args []string) error {
	as := parseFlags(args, "quality", "q")
	if len(as.pos) < 1 {
		return fmt.Errorf("missing video id or URL")
	}
	q, err := parseQuality(as)
	if err != nil {
		return err
	}
	ctx := context.Background()
	st, err := newClient(ctx).GetStreamQuality(ctx, innertube.ExtractVideoID(as.pos[0]), q)
	if err != nil {
		return err
	}
	if as.has("json") {
		return printJSON(st)
	}
	fmt.Printf("%s - %s\n", st.Title, st.Artist)
	fmt.Printf("client : %s\n", st.Client)
	fmt.Printf("itag   : %d (%s, %d kbps)\n", st.Itag, st.MimeType, st.Bitrate/1000)
	fmt.Printf("size   : %s\n", human(st.ContentLength))
	fmt.Printf("url    : %s\n", st.URL)
	return nil
}

func cmdDownload(args []string) error {
	as := parseFlags(args, "o", "output", "name", "quality", "q")
	if len(as.pos) < 1 {
		return fmt.Errorf("missing video id or URL")
	}
	q, err := parseQuality(as)
	if err != nil {
		return err
	}
	outDir := as.get("o", "output")
	if outDir == "" {
		outDir = "."
	}
	id := innertube.ExtractVideoID(as.pos[0])

	ctx := context.Background()
	c := newClient(ctx)
	st, err := c.GetStreamQuality(ctx, id, q)
	if err != nil {
		return err
	}
	st.VideoID = id

	base := as.get("name")
	if base == "" {
		base = sanitize(joinName(st.Artist, st.Title))
	}
	if base == "" {
		base = id
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	dest := filepath.Join(outDir, base+"."+st.Extension)

	refresh := func(ctx context.Context) (string, map[string]string, error) {
		st2, rerr := c.GetStreamQuality(ctx, id, q)
		if rerr != nil {
			return "", nil, rerr
		}
		return st2.URL, st2.Headers(), nil
	}
	if err := download.ToFile(ctx, c.HTTP, st.URL, dest, st.Headers(), st.ContentLength, refresh); err != nil {
		return err
	}

	if !as.has("no-tag") {
		m := tag.Meta{Title: st.Title, Artist: st.Artist}
		if st.Thumbnail != "" {
			if cover, mime, ferr := download.Fetch(ctx, c.HTTP, st.Thumbnail); ferr == nil {
				m.Cover = cover
				m.CoverMIME = mime
			}
		}
		if terr := tag.Write(dest, m); terr != nil {
			fmt.Fprintln(os.Stderr, "warning: tagging failed:", terr)
		}
	}

	infoPath := filepath.Join(outDir, base+".info.json")
	_ = writeJSONFile(infoPath, st)

	if as.has("json") {
		return printJSON(map[string]any{"file": dest, "info": infoPath, "stream": st})
	}
	fmt.Printf("saved %s (%s)\n", dest, human(st.ContentLength))
	return nil
}

func cmdServe(args []string) error {
	as := parseFlags(args, "addr", "port")
	addr := as.get("addr")
	if addr == "" {
		port := as.get("port")
		if port == "" {
			port = "8080"
		}
		addr = ":" + port
	}
	ctx := context.Background()
	c := innertube.New()
	if vd, err := c.FetchVisitorData(ctx); err == nil {
		c.VisitorData = vd
	}
	srv := api.New(c)
	fmt.Printf("hyper-dlp API listening on http://localhost%s\n\n", addr)
	fmt.Println("  GET /search?q=&type=songs|albums|artists|playlists|videos&limit=20")
	fmt.Println("  GET /suggest?q=")
	fmt.Println("  GET /song/{id}")
	fmt.Println("  GET /stream/{id}         -> resolved stream JSON")
	fmt.Println("  GET /stream/{id}/audio   -> live audio (Range / seeking)")
	fmt.Println("  GET /album/{id}  /artist/{id}  /playlist/{id}")
	fmt.Println("  GET /radio/{id}  /home  /browse?id=")
	server := &http.Server{Addr: addr, Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	return server.ListenAndServe()
}

func cmdBrowse(args []string) error {
	as := parseFlags(args)
	if len(as.pos) < 1 {
		return fmt.Errorf("missing browse id")
	}
	ctx := context.Background()
	page, err := newClient(ctx).Browse(ctx, as.pos[0])
	if err != nil {
		return err
	}
	if as.has("json") {
		return printJSON(page)
	}
	printPage(page)
	return nil
}

func cmdRadio(args []string) error {
	as := parseFlags(args)
	if len(as.pos) < 1 {
		return fmt.Errorf("missing video id or URL")
	}
	ctx := context.Background()
	page, err := newClient(ctx).Next(ctx, innertube.ExtractVideoID(as.pos[0]), as.get("playlist"))
	if err != nil {
		return err
	}
	if as.has("json") {
		return printJSON(page)
	}
	printPage(page)
	return nil
}

func printPage(page *innertube.Page) {
	if page.Title != "" {
		fmt.Println(page.Title)
		if page.Subtitle != "" {
			fmt.Println(page.Subtitle)
		}
	}
	for i, it := range page.Items {
		line := fmt.Sprintf("%2d. [%s] %s", i+1, it.Type, it.Title)
		if it.Artists != "" {
			line += "  -  " + it.Artists
		}
		if it.Duration != "" {
			line += "  [" + it.Duration + "]"
		}
		if it.VideoID != "" {
			line += "  " + it.VideoID
		}
		if it.BrowseID != "" {
			line += "  " + it.BrowseID
		}
		fmt.Println(line)
	}
}

// ---- helpers ----------------------------------------------------------------
func printJSON(v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(b))
	return nil
}

func writeJSONFile(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

func joinName(artist, title string) string {
	artist, title = strings.TrimSpace(artist), strings.TrimSpace(title)
	switch {
	case artist == "":
		return title
	case title == "":
		return artist
	default:
		return artist + " - " + title
	}
}

func sanitize(s string) string {
	r := strings.NewReplacer(
		"/", "_", "\\", "_", ":", " -", "*", "", "?", "",
		"\"", "'", "<", "", ">", "", "|", "_",
	)
	s = strings.TrimSpace(r.Replace(s))
	for strings.Contains(s, "  ") {
		s = strings.ReplaceAll(s, "  ", " ")
	}
	if len(s) > 120 {
		s = strings.TrimSpace(s[:120])
	}
	return s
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
