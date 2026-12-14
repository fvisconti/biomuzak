package metadata

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"io"

	"github.com/dhowden/tag"
)

// picture is an embedded cover-art payload extracted from a container header.
type picture struct {
	mime string
	data []byte
}

// extractPicture pulls the first embedded cover picture from an audio stream.
// It reads strictly sequentially: object-storage streams may reject the seeks
// a full tag parser performs. FLAC PICTURE blocks and ID3v2 APIC frames live
// in the file header, so a sequential read suffices; anything else falls back
// to buffering the whole stream for the tag parser.
func ExtractPicture(r io.Reader) (string, []byte, bool) {
	br := bufio.NewReader(r)
	magic, err := br.Peek(4)
	if err != nil {
		return "", nil, false
	}
	switch {
	case string(magic) == "fLaC":
		return flacPicture(br)
	case len(magic) >= 3 && string(magic[:3]) == "ID3":
		return mp3Picture(br)
	}
	whole, err := io.ReadAll(br)
	if err != nil {
		return "", nil, false
	}
	meta, err := tag.ReadFrom(bytes.NewReader(whole))
	if err != nil {
		return "", nil, false
	}
	pic := meta.Picture()
	if pic == nil || len(pic.Data) == 0 {
		return "", nil, false
	}
	return pic.MIMEType, pic.Data, true
}

// flacPicture walks metadata blocks until the first PICTURE (type 6).
func flacPicture(br *bufio.Reader) (string, []byte, bool) {
	if _, err := br.Discard(4); err != nil { // "fLaC"
		return "", nil, false
	}
	for {
		var header [4]byte
		if _, err := io.ReadFull(br, header[:]); err != nil {
			return "", nil, false
		}
		last := header[0]&0x80 != 0
		length := int(header[1])<<16 | int(header[2])<<8 | int(header[3])
		blockType := header[0] & 0x7F
		if blockType != 6 {
			if _, err := br.Discard(length); err != nil {
				return "", nil, false
			}
			if last {
				return "", nil, false
			}
			continue
		}
		body := make([]byte, length)
		if _, err := io.ReadFull(br, body); err != nil {
			return "", nil, false
		}
		if p, ok := parseFLACPictureBody(body); ok && len(p.data) > 0 {
			return p.mime, p.data, true
		}
		if last {
			return "", nil, false
		}
	}
}

// parseFLACPictureBody decodes a FLAC PICTURE block payload:
// picture type, MIME length+string, description length+NUL string, width,
// height, depth, colors used, data length+data.
func parseFLACPictureBody(b []byte) (picture, bool) {
	off := 0
	u32 := func() (uint32, bool) {
		if off+4 > len(b) {
			return 0, false
		}
		v := binary.BigEndian.Uint32(b[off : off+4])
		off += 4
		return v, true
	}
	if _, ok := u32(); !ok { // picture type
		return picture{}, false
	}
	mimeLen, ok := u32()
	if !ok || int(mimeLen) > len(b)-off {
		return picture{}, false
	}
	mime := string(b[off : off+int(mimeLen)])
	off += int(mimeLen)
	descLen, ok := u32()
	if !ok || int(descLen) > len(b)-off {
		return picture{}, false
	}
	off += int(descLen)      // length-prefixed; no NUL walk
	for i := 0; i < 4; i++ { // width, height, depth, colors used
		if _, ok := u32(); !ok {
			return picture{}, false
		}
	}
	dataLen, ok2 := u32()
	if !ok2 || int(dataLen) > len(b)-off {
		return picture{}, false
	}
	return picture{mime: mime, data: b[off : off+int(dataLen)]}, true
}

// mp3Picture scans ID3v2 frames for the first APIC.
func mp3Picture(br *bufio.Reader) (string, []byte, bool) {
	var head [10]byte
	if _, err := io.ReadFull(br, head[:]); err != nil {
		return "", nil, false
	}
	if string(head[:3]) != "ID3" {
		return "", nil, false
	}
	size := int(head[6]&0x7F)<<21 | int(head[7]&0x7F)<<14 |
		int(head[8]&0x7F)<<7 | int(head[9]&0x7F)
	major := head[3]
	body := make([]byte, size)
	if _, err := io.ReadFull(br, body); err != nil {
		return "", nil, false
	}
	off := 0
	for off+10 <= len(body) {
		if body[off] == 0 {
			break // padding
		}
		id := string(body[off : off+4])
		frameSize := int(body[off+4])<<24 | int(body[off+5])<<16 |
			int(body[off+6])<<8 | int(body[off+7])
		if major >= 4 { // ID3v2.4 frame sizes are synchsafe
			frameSize = int(body[off+4]&0x7F)<<21 | int(body[off+5]&0x7F)<<14 |
				int(body[off+6]&0x7F)<<7 | int(body[off+7]&0x7F)
		}
		if frameSize < 1 || off+10+frameSize > len(body) {
			break
		}
		if id == "APIC" {
			if p, ok := parseAPIC(body[off+10 : off+10+frameSize]); ok && len(p.data) > 0 {
				return p.mime, p.data, true
			}
		}
		off += 10 + frameSize
	}
	return "", nil, false
}

// parseAPIC decodes an APIC frame payload: encoding byte, NUL-terminated
// MIME, NUL-terminated description, then the picture data.
func parseAPIC(b []byte) (picture, bool) {
	if len(b) < 2 {
		return picture{}, false
	}
	enc := b[0] // text encoding: 0/3 latin-1, 1/2 UTF-16
	off := 1
	end := bytes.IndexByte(b[off:], 0)
	if end < 0 {
		return picture{}, false
	}
	mime := string(b[off : off+end])
	off += end + 1
	// Description is NUL-terminated: a single NUL for latin-1, a zero pair
	// for UTF-16.
	if enc == 1 || enc == 2 {
		for off < len(b) {
			if b[off] == 0 && off+1 < len(b) && b[off+1] == 0 {
				off += 2
				break
			}
			off++
		}
	} else {
		for off < len(b) && b[off] != 0 {
			off++
		}
		if off < len(b) {
			off++
		}
	}
	if off >= len(b) {
		return picture{}, false
	}
	return picture{mime: mime, data: b[off:]}, true
}
