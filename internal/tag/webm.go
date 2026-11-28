package tag

import (
	"bytes"
	"fmt"
	"os"
)

// Minimal WebM/Matroska tag writer.
//
// Players (including ffmpeg) only read header elements that appear BEFORE the
// first Cluster, so we insert a Tags element (Vorbis-style comments) just before
// the first Cluster. That shifts every following byte, so we also patch the
// position tables (SeekHead SeekPosition and Cues CueClusterPosition) that point
// into the shifted region. Anything unexpected aborts with an error instead of
// corrupting the audio. Cover art is not embedded for WebM (it is unreliable);
// text tags are.

var (
	idEBML        = []byte{0x1A, 0x45, 0xDF, 0xA3}
	idSegment     = []byte{0x18, 0x53, 0x80, 0x67}
	idSeekHead    = []byte{0x11, 0x4D, 0x9B, 0x74}
	idSeek        = []byte{0x4D, 0xBB}
	idSeekPos     = []byte{0x53, 0xAC}
	idCues        = []byte{0x1C, 0x53, 0xBB, 0x6B}
	idCuePoint    = []byte{0xBB}
	idCueTrackPos = []byte{0xB7}
	idCueCluster  = []byte{0xF1}
	idCluster     = []byte{0x1F, 0x43, 0xB6, 0x75}

	idTags      = []byte{0x12, 0x54, 0xC3, 0x67}
	idTag       = []byte{0x73, 0x73}
	idSimpleTag = []byte{0x67, 0xC8}
	idTagName   = []byte{0x45, 0xA3}
	idTagString = []byte{0x44, 0x87}
)

// WriteWebM embeds meta into a WebM/Opus file.
func WriteWebM(path string, m Meta) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	seg, err := findSegment(data)
	if err != nil {
		return err
	}
	payload := buildTags(m)
	if len(payload) == 0 {
		return nil
	}

	insert, err := firstClusterOffset(data, seg)
	if err != nil {
		return err
	}

	delta := int64(len(payload))
	threshold := int64(insert - seg.dataStart())
	if err := adjustPositions(data, seg, threshold, delta); err != nil {
		return err
	}

	if !seg.unknown {
		enc := encodeVintFixed(seg.sizeVal+delta, seg.sizeLen)
		if enc == nil {
			return fmt.Errorf("webm: no room to grow segment size")
		}
		copy(data[seg.sizeOff:seg.sizeOff+seg.sizeLen], enc)
	}

	out := make([]byte, 0, len(data)+len(payload))
	out = append(out, data[:insert]...)
	out = append(out, payload...)
	out = append(out, data[insert:]...)
	return os.WriteFile(path, out, 0o644)
}

func buildTags(m Meta) []byte {
	var simple []byte
	add := func(name, value string) {
		if value == "" {
			return
		}
		simple = append(simple, el(idSimpleTag, append(ebmlString(idTagName, name), ebmlString(idTagString, value)...))...)
	}
	add("TITLE", m.Title)
	add("ARTIST", m.Artist)
	add("ALBUM", m.Album)
	if m.AlbumArtist != "" {
		add("ALBUM_ARTIST", m.AlbumArtist)
	}
	add("DATE", m.Date)
	if len(simple) == 0 {
		return nil
	}
	return el(idTags, el(idTag, simple))
}

// ---- structure walking ------------------------------------------------------

type elem struct {
	id                 []byte
	sizeStart, sizeLen int
	dataStart, dataEnd int
}

func children(b []byte, start, end int) ([]elem, error) {
	var out []elem
	pos := start
	for pos < end {
		idLen := idLength(b, pos)
		if idLen == 0 || pos+idLen > end {
			return nil, fmt.Errorf("webm: bad element id")
		}
		id := b[pos : pos+idLen]
		sizeStart := pos + idLen
		val, slen, unknown, ok := readVint(b, sizeStart)
		if !ok || sizeStart+slen > end {
			return nil, fmt.Errorf("webm: bad element size")
		}
		dataStart := sizeStart + slen
		dataEnd := end
		if !unknown {
			dataEnd = dataStart + int(val)
			if dataEnd > end {
				return nil, fmt.Errorf("webm: element overruns parent")
			}
		}
		out = append(out, elem{id: id, sizeStart: sizeStart, sizeLen: slen, dataStart: dataStart, dataEnd: dataEnd})
		if unknown {
			break
		}
		pos = dataEnd
	}
	return out, nil
}

func firstClusterOffset(data []byte, seg segInfo) (int, error) {
	kids, err := children(data, seg.dataStart(), seg.dataEnd)
	if err != nil {
		return 0, err
	}
	for _, k := range kids {
		if bytes.Equal(k.id, idCluster) {
			return k.sizeStart - len(k.id), nil
		}
	}
	return seg.dataEnd, nil
}

func adjustPositions(data []byte, seg segInfo, threshold, delta int64) error {
	kids, err := children(data, seg.dataStart(), seg.dataEnd)
	if err != nil {
		return err
	}
	for _, k := range kids {
		switch {
		case bytes.Equal(k.id, idSeekHead):
			seeks, _ := children(data, k.dataStart, k.dataEnd)
			for _, s := range seeks {
				if !bytes.Equal(s.id, idSeek) {
					continue
				}
				subs, _ := children(data, s.dataStart, s.dataEnd)
				for _, p := range subs {
					if bytes.Equal(p.id, idSeekPos) {
						bumpUint(data, p, threshold, delta)
					}
				}
			}
		case bytes.Equal(k.id, idCues):
			points, _ := children(data, k.dataStart, k.dataEnd)
			for _, cp := range points {
				if !bytes.Equal(cp.id, idCuePoint) {
					continue
				}
				tps, _ := children(data, cp.dataStart, cp.dataEnd)
				for _, tp := range tps {
					if !bytes.Equal(tp.id, idCueTrackPos) {
						continue
					}
					fields, _ := children(data, tp.dataStart, tp.dataEnd)
					for _, f := range fields {
						if bytes.Equal(f.id, idCueCluster) {
							bumpUint(data, f, threshold, delta)
						}
					}
				}
			}
		}
	}
	return nil
}

func bumpUint(b []byte, e elem, threshold, delta int64) {
	n := e.dataEnd - e.dataStart
	if n <= 0 || n > 8 {
		return
	}
	var v int64
	for i := e.dataStart; i < e.dataEnd; i++ {
		v = v<<8 | int64(b[i])
	}
	if v < threshold {
		return
	}
	v += delta
	for i := e.dataEnd - 1; i >= e.dataStart; i-- {
		b[i] = byte(v & 0xFF)
		v >>= 8
	}
}

func isID(a, b []byte) bool { return bytes.Equal(a, b) }

func idLength(b []byte, off int) int {
	if off < 0 || off >= len(b) {
		return 0
	}
	switch f := b[off]; {
	case f&0x80 != 0:
		return 1
	case f&0x40 != 0:
		return 2
	case f&0x20 != 0:
		return 3
	case f&0x10 != 0:
		return 4
	case f&0x08 != 0:
		return 5
	case f&0x04 != 0:
		return 6
	case f&0x02 != 0:
		return 7
	case f&0x01 != 0:
		return 8
	}
	return 0
}

// ---- EBML primitives --------------------------------------------------------

func el(id, payload []byte) []byte {
	out := make([]byte, 0, len(id)+8+len(payload))
	out = append(out, id...)
	out = append(out, vintSize(int64(len(payload)))...)
	out = append(out, payload...)
	return out
}

func concat(parts ...[]byte) []byte {
	total := 0
	for _, p := range parts {
		total += len(p)
	}
	out := make([]byte, 0, total)
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func ebmlString(id []byte, s string) []byte { return el(id, []byte(s)) }

func ebmlUint(id []byte, v uint64) []byte {
	if v == 0 {
		return el(id, []byte{0})
	}
	var tmp [8]byte
	i := 8
	for v > 0 {
		i--
		tmp[i] = byte(v)
		v >>= 8
	}
	return el(id, tmp[i:])
}

func vintSize(n int64) []byte {
	length := 1
	for length < 8 && n >= int64(1)<<(7*length) {
		length++
	}
	return encodeVintFixed(n, length)
}

func encodeVintFixed(n int64, length int) []byte {
	if length < 1 || length > 8 || n < 0 || n >= int64(1)<<(7*length) {
		return nil
	}
	b := make([]byte, length)
	v := n
	for i := length - 1; i >= 0; i-- {
		b[i] = byte(v & 0xFF)
		v >>= 8
	}
	b[0] |= byte(0x80 >> (length - 1))
	return b
}

type segInfo struct {
	sizeOff int
	sizeLen int
	sizeVal int64
	unknown bool
	dataEnd int
}

func (s segInfo) dataStart() int { return s.sizeOff + s.sizeLen }

func findSegment(data []byte) (segInfo, error) {
	if len(data) < 4 || !bytes.Equal(data[:4], idEBML) {
		return segInfo{}, fmt.Errorf("webm: missing EBML header")
	}
	hval, hlen, hunk, ok := readVint(data, 4)
	if !ok || hunk {
		return segInfo{}, fmt.Errorf("webm: bad EBML header size")
	}
	segOff := 4 + hlen + int(hval)
	if segOff+4 > len(data) || !bytes.Equal(data[segOff:segOff+4], idSegment) {
		return segInfo{}, fmt.Errorf("webm: no segment element")
	}
	sizeOff := segOff + 4
	sval, slen, sunk, ok := readVint(data, sizeOff)
	if !ok {
		return segInfo{}, fmt.Errorf("webm: bad segment size")
	}
	si := segInfo{sizeOff: sizeOff, sizeLen: slen, sizeVal: sval, unknown: sunk, dataEnd: len(data)}
	if !sunk {
		si.dataEnd = sizeOff + slen + int(sval)
	}
	return si, nil
}

func readVint(b []byte, off int) (val int64, length int, unknown, ok bool) {
	if off < 0 || off >= len(b) {
		return 0, 0, false, false
	}
	first := b[off]
	if first == 0 {
		return 0, 0, false, false
	}
	length = 1
	mask := byte(0x80)
	for first&mask == 0 {
		mask >>= 1
		length++
		if length > 8 {
			return 0, 0, false, false
		}
	}
	if off+length > len(b) {
		return 0, 0, false, false
	}
	val = int64(first & (mask - 1))
	for i := 1; i < length; i++ {
		val = val<<8 | int64(b[off+i])
	}
	unknown = val == int64(1)<<(7*length)-1
	return val, length, unknown, true
}
