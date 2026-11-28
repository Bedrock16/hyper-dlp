// Package tag writes basic metadata tags (and cover art) into downloaded audio.
//
// Only the MP4/M4A container is handled natively today, so downloads default to
// the AAC/MP4 itags. Other containers are left untouched rather than corrupted.
package tag

import (
	"path/filepath"
	"strings"
)

// Meta is the set of tags to embed.
type Meta struct {
	Title       string
	Artist      string
	Album       string
	AlbumArtist string
	Date        string
	Cover       []byte
	CoverMIME   string
}

// Write embeds meta into path, choosing a writer by file extension.
func Write(path string, m Meta) error {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".m4a", ".m4b", ".mp4":
		return WriteM4A(path, m)
	case ".webm", ".weba", ".mka", ".mkv":
		return WriteWebM(path, m)
	default:
		return nil // unsupported container; skip rather than corrupt
	}
}
