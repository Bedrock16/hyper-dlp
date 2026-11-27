package tag

import (
	"encoding/binary"
	"fmt"
	"os"
	"strings"
)

// This is a small ISO-BMFF (MP4) box editor. It inserts an iTunes-style
// udta/meta/ilst into the moov box and, when the moov sits before the media
// data, shifts the chunk offset tables so playback stays intact.

type box struct {
	typ   string
	start int // offset of the size field, relative to the buffer
	size  int // total box size including header
	hdr   int // 8, or 16 for 64-bit sizes
}

func (b box) content(buf []byte) []byte { return buf[b.start+b.hdr : b.start+b.size] }

func parseBoxes(b []byte) []box {
	var out []box
	for off := 0; off+8 <= len(b); {
		size := int(binary.BigEndian.Uint32(b[off:]))
		typ := string(b[off+4 : off+8])
		hdr := 8
		switch size {
		case 1:
			if off+16 > len(b) {
				return out
			}
			size = int(binary.BigEndian.Uint64(b[off+8 : off+16]))
			hdr = 16
		case 0:
			size = len(b) - off
		}
		if size < hdr || off+size > len(b) {
			return out
		}
		out = append(out, box{typ: typ, start: off, size: size, hdr: hdr})
		off += size
	}
	return out
}

func makeBox(typ string, payload []byte) []byte {
	buf := make([]byte, 8+len(payload))
	binary.BigEndian.PutUint32(buf, uint32(8+len(payload)))
	copy(buf[4:8], typ)
	copy(buf[8:], payload)
	return buf
}

func findBox(b []byte, typ string) (box, bool) {
	for _, bx := range parseBoxes(b) {
		if bx.typ == typ {
			return bx, true
		}
	}
	return box{}, false
}

// replaceChild returns content with the child of type typ rebuilt by build
// (which receives the child's existing content), appending a fresh one when
// absent and create is true.
func replaceChild(content []byte, typ string, build func(existing []byte) []byte, create bool) []byte {
	out := make([]byte, 0, len(content)+256)
	found := false
	for _, bx := range parseBoxes(content) {
		if bx.typ == typ {
			found = true
			out = append(out, build(bx.content(content))...)
		} else {
			out = append(out, content[bx.start:bx.start+bx.size]...)
		}
	}
	if !found && create {
		out = append(out, build(nil)...)
	}
	return out
}

var managed = map[string]bool{"\xa9nam": true, "\xa9ART": true, "\xa9alb": true, "\xa9day": true, "aART": true, "covr": true}

func textItem(typ, value string) []byte {
	p := make([]byte, 8+len(value))
	binary.BigEndian.PutUint32(p, 1) // well-known type 1 = UTF-8 text
	copy(p[8:], value)
	return makeBox(typ, makeBox("data", p))
}

func coverItem(data []byte, mime string) []byte {
	flags := uint32(13) // JPEG
	if strings.Contains(strings.ToLower(mime), "png") {
		flags = 14
	}
	p := make([]byte, 8+len(data))
	binary.BigEndian.PutUint32(p, flags)
	copy(p[8:], data)
	return makeBox("covr", makeBox("data", p))
}

// WriteM4A embeds meta into an MP4/M4A file in place.
func WriteM4A(path string, m Meta) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	tops := parseBoxes(data)
	moov, ok := findBox(data, "moov")
	if !ok {
		return fmt.Errorf("tag: no moov box (not an MP4)")
	}
	_ = tops

	var items []byte
	if m.Title != "" {
		items = append(items, textItem("\xa9nam", m.Title)...)
	}
	if m.Artist != "" {
		items = append(items, textItem("\xa9ART", m.Artist)...)
	}
	if m.AlbumArtist != "" {
		items = append(items, textItem("aART", m.AlbumArtist)...)
	}
	if m.Album != "" {
		items = append(items, textItem("\xa9alb", m.Album)...)
	}
	if m.Date != "" {
		items = append(items, textItem("\xa9day", m.Date)...)
	}
	if len(m.Cover) > 0 {
		items = append(items, coverItem(m.Cover, m.CoverMIME)...)
	}

	buildIlst := func(existing []byte) []byte {
		var out []byte
		for _, bx := range parseBoxes(existing) {
			if managed[bx.typ] {
				continue
			}
			out = append(out, existing[bx.start:bx.start+bx.size]...)
		}
		return makeBox("ilst", append(out, items...))
	}
	buildMeta := func(existing []byte) []byte {
		verflags := []byte{0, 0, 0, 0}
		kids := existing
		if len(existing) >= 4 {
			verflags = existing[:4]
			kids = existing[4:]
		}
		kids = replaceChild(kids, "ilst", buildIlst, true)
		return makeBox("meta", append(append([]byte{}, verflags...), kids...))
	}
	buildUdta := func(existing []byte) []byte {
		return makeBox("udta", replaceChild(existing, "meta", buildMeta, true))
	}

	newMoovContent := replaceChild(data[moov.start+moov.hdr:moov.start+moov.size], "udta", buildUdta, true)
	newMoov := makeBox("moov", newMoovContent)
	delta := len(newMoov) - moov.size

	// The moov moved/grew; fix chunk offsets that point past its old position.
	adjustChunkOffsets(newMoov[8:], moov.start, delta)

	out := make([]byte, 0, len(data)+delta)
	out = append(out, data[:moov.start]...)
	out = append(out, newMoov...)
	out = append(out, data[moov.start+moov.size:]...)
	return os.WriteFile(path, out, 0o644)
}

var containers = map[string]bool{
	"moov": true, "trak": true, "mdia": true, "minf": true,
	"stbl": true, "edts": true, "mvex": true, "udta": true,
}

func adjustChunkOffsets(b []byte, moovStart, delta int) {
	if delta == 0 {
		return
	}
	for _, bx := range parseBoxes(b) {
		c := bx.content(b)
		switch bx.typ {
		case "stco":
			patch32(c, moovStart, delta)
		case "co64":
			patch64(c, moovStart, delta)
		default:
			if containers[bx.typ] {
				adjustChunkOffsets(c, moovStart, delta)
			}
		}
	}
}

func patch32(c []byte, moovStart, delta int) {
	if len(c) < 8 {
		return
	}
	n := int(binary.BigEndian.Uint32(c[4:8]))
	for i, off := 0, 8; i < n && off+4 <= len(c); i, off = i+1, off+4 {
		v := int(binary.BigEndian.Uint32(c[off:]))
		if v > moovStart {
			binary.BigEndian.PutUint32(c[off:], uint32(v+delta))
		}
	}
}

func patch64(c []byte, moovStart, delta int) {
	if len(c) < 8 {
		return
	}
	n := int(binary.BigEndian.Uint32(c[4:8]))
	for i, off := 0, 8; i < n && off+8 <= len(c); i, off = i+1, off+8 {
		v := int(binary.BigEndian.Uint64(c[off:]))
		if v > moovStart {
			binary.BigEndian.PutUint64(c[off:], uint64(v+delta))
		}
	}
}
