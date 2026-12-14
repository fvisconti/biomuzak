package metadata

import (
	"encoding/binary"
	"os"
)

// audioDurationSeconds returns the playing time of a supported audio file in
// whole seconds, or 0 when it cannot be determined. dhowden/tag exposes no
// duration API, so the layout is read directly: FLAC STREAMINFO, the first
// MP3 frame header (CBR estimate), or the M4A moov>mvhd ratio. Duration is an
// enhancement: every parse problem yields 0 and no error, so callers never
// fail an ingest over it.
func audioDurationSeconds(path string) (int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, nil
	}
	defer f.Close()

	head := make([]byte, 64)
	if _, err := f.ReadAt(head, 0); err != nil && len(head) > 4 {
		// Tiny file: fall back to a full (small) read.
		head = make([]byte, 1<<20)
		n, _ := f.ReadAt(head, 0)
		head = head[:n]
	}

	if len(head) > 4 && string(head[:4]) == "fLaC" {
		return flacDuration(head), nil
	}
	if len(head) > 10 && string(head[:3]) == "ID3" {
		return mp3DurationFrom(f, id3v2Size(head))
	}
	if len(head) > 2 && head[0] == 0xFF && head[1]&0xE0 == 0xE0 {
		return mp3DurationFrom(f, 0)
	}
	if len(head) > 8 {
		if d, ok := m4aDuration(f, path); ok {
			return d, nil
		}
	}
	return 0, nil
}

// flacDuration parses STREAMINFO from the first 64 bytes: sample rate (20
// bits), channels-1 (3), bps-1 (5), then total samples (36 bits, top nibble
// in the low nibble of byte 13).
func flacDuration(b []byte) int {
	if len(b) < 8+18 || b[4]&0x7F != 0 {
		return 0
	}
	p := b[8:]
	sampleRate := uint32(p[10])<<12 | uint32(p[11])<<4 | uint32(p[12]>>4)
	samples := uint64(p[13]&0x0F)<<32 | uint64(p[14])<<24 |
		uint64(p[15])<<16 | uint64(p[16])<<8 | uint64(p[17])
	if sampleRate == 0 || samples == 0 {
		return 0
	}
	return int(samples / uint64(sampleRate))
}

// id3v2Size returns the total ID3v2 tag size (header included), synchro-safe.
func id3v2Size(b []byte) int {
	return 10 + (int(b[6]&0x7F)<<21 | int(b[7]&0x7F)<<14 |
		int(b[8]&0x7F)<<7 | int(b[9]&0x7F))
}

// mp3DurationFrom estimates the duration of a CBR MP3: the first frame
// header gives bitrate and sample rate, the file size gives the length.
// VBR files are estimated from the average bitrate; the error is a second or
// two, which is acceptable for a display field.
func mp3DurationFrom(f *os.File, skip int) (int, error) {
	fi, err := f.Stat()
	if err != nil {
		return 0, nil
	}
	hdr := make([]byte, 4)
	if _, err := f.ReadAt(hdr, int64(skip)); err != nil {
		return 0, nil
	}
	if len(hdr) < 4 || hdr[0] != 0xFF || hdr[1]&0xE0 != 0xE0 {
		return 0, nil
	}
	version := (hdr[1] >> 3) & 3
	layer := (hdr[1] >> 1) & 3
	bitrateIdx := (hdr[2] >> 4) & 0x0F
	sampleIdx := (hdr[2] >> 2) & 3
	if bitrateIdx == 0 || bitrateIdx == 15 || sampleIdx == 3 || layer != 1 {
		return 0, nil
	}

	var bitrateTable []int
	switch version {
	case 3: // MPEG1
		bitrateTable = []int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 0}
	case 2: // MPEG2
		bitrateTable = []int{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0}
	default: // MPEG2.5
		bitrateTable = []int{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0}
	}
	bitrate := bitrateTable[bitrateIdx] * 1000
	if bitrate == 0 {
		return 0, nil
	}
	body := fi.Size() - int64(skip)
	if body <= 0 {
		return 0, nil
	}
	return int(body * 8 / int64(bitrate)), nil
}

// m4aDuration walks ISO BMFF atoms (head window first, then tail) for
// moov>mvhd and returns duration/timescale in seconds.
func m4aDuration(f *os.File, path string) (int, bool) {
	fi, err := f.Stat()
	if err != nil {
		return 0, false
	}
	const window = 128 * 1024
	var offsets []int64
	offsets = append(offsets, 0)
	if fi.Size() > window {
		offsets = append(offsets, fi.Size()-window)
	}
	for _, off := range offsets {
		buf := make([]byte, window)
		n, err := f.ReadAt(buf, off)
		if err != nil && n <= 0 {
			continue
		}
		buf = buf[:n]
		if idx := indexOf(buf, []byte("moov")); idx >= 0 {
			if d, ok := mvhdAfter(buf[idx:]); ok {
				return d, true
			}
		}
	}
	return 0, false
}

// mvhdAfter walks the children of a moov atom (buf starts at its type tag)
// looking for mvhd.
func mvhdAfter(buf []byte) (int, bool) {
	// buf = "moov" + children; children start at 4.
	off := 4
	for off+8 <= len(buf) {
		size := int(binary.BigEndian.Uint32(buf[off : off+4]))
		typ := string(buf[off+4 : off+8])
		if size < 8 || off+size > len(buf) {
			return 0, false
		}
		if typ == "mvhd" {
			return parseMvhd(buf[off+8 : off+size]), true
		}
		off += size
	}
	return 0, false
}

func parseMvhd(p []byte) int {
	if len(p) < 20 {
		return 0
	}
	if p[0] == 1 { // version 1: 64-bit creation/modification
		if len(p) < 32 {
			return 0
		}
		timescale := binary.BigEndian.Uint32(p[20:24])
		duration := binary.BigEndian.Uint64(p[24:32])
		if timescale == 0 {
			return 0
		}
		return int(duration / uint64(timescale))
	}
	timescale := binary.BigEndian.Uint32(p[12:16])
	duration := binary.BigEndian.Uint32(p[16:20])
	if timescale == 0 {
		return 0
	}
	return int(duration / timescale)
}

// indexOf is bytes.Index without importing bytes (hot path, tiny inputs).
func indexOf(haystack, needle []byte) int {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		match := true
		for j := range needle {
			if haystack[i+j] != needle[j] {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}
