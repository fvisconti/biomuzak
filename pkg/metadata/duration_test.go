// Tests for per-format audio duration extraction.
//
// Objective: audioDurationSeconds returns the playing time of a supported
// audio file without depending on tags or external tools, because
// dhowden/tag exposes no duration API.
//
// Given/When/Then: given a file with a known header layout, when the duration
// is parsed, then it equals samples/rate (FLAC), the CBR estimate
// (MP3) or the mvhd ratio (M4A).
//
// Edge cases: unsupported/unknown format returns 0 with no error; truncated
// files return 0 with no error (duration is an enhancement, never fatal).
package metadata

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// packFLAC writes a minimal FLAC whose STREAMINFO declares sampleRate and
// totalSamples using the real bit layout: sample rate (20 bits),
// channels-1 (3 bits), bps-1 (5 bits), then total samples (36 bits, of
// which the top nibble sits in the low nibble of the fourth byte).
func packFLAC(t *testing.T, path string, sampleRate uint32, totalSamples uint64) {
	t.Helper()
	payload := make([]byte, 34)
	binary.BigEndian.PutUint16(payload[0:2], 4096) // min blocksize
	binary.BigEndian.PutUint16(payload[2:4], 4096) // max blocksize
	// bytes 4-9: frame sizes (unused), zero.
	hi := uint32(totalSamples>>32) & 0x0F
	lo := uint32(totalSamples & 0xFFFFFFFF)
	binary.BigEndian.PutUint32(payload[10:14], sampleRate<<12|(1<<9)|hi) // sr20 | ch-1 | bps-1 | samples hi
	binary.BigEndian.PutUint32(payload[14:18], lo)

	block := make([]byte, 4+len(payload))
	block[0] = 0x00 // STREAMINFO, not last
	block[1] = byte(len(payload) >> 16)
	block[2] = byte(len(payload) >> 8)
	block[3] = byte(len(payload))
	copy(block[4:], payload)

	fl := append([]byte("fLaC"), block...)
	require.NoError(t, os.WriteFile(path, fl, 0o644))
}

func TestAudioDurationFLAC(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tone.flac")
	packFLAC(t, path, 44100, 44100*4)

	got, err := audioDurationSeconds(path)
	require.NoError(t, err)
	require.Equal(t, 4, got)
}

func TestAudioDurationMP3(t *testing.T) {
	// MPEG1 Layer III, no CRC, bitrate index 9 (128 kbps), sample rate 44100.
	header := []byte{0xFF, 0xFB, 0x90, 0xC4}
	body := make([]byte, 128000-len(header)) // ~8 s of CBR 128 kbps audio

	path := filepath.Join(t.TempDir(), "tone.mp3")
	require.NoError(t, os.WriteFile(path, append(header, body...), 0o644))

	got, err := audioDurationSeconds(path)
	require.NoError(t, err)
	require.InDelta(t, 8, got, 1)
}

func TestAudioDurationMP3WithID3v2(t *testing.T) {
	id3 := []byte{'I', 'D', '3', 0x04, 0x00, 0x00, 0x00, 0x00, 0x00, 0x0A} // synchro-safe size 10
	id3 = append(id3, make([]byte, 10)...)
	header := []byte{0xFF, 0xFB, 0x90, 0xC4}
	body := make([]byte, 128000-len(id3)-len(header))

	path := filepath.Join(t.TempDir(), "tone.mp3")
	require.NoError(t, os.WriteFile(path, append(append(id3, header...), body...), 0o644))

	got, err := audioDurationSeconds(path)
	require.NoError(t, err)
	require.InDelta(t, 8, got, 1)
}

// atom renders an ISO BMFF atom: 4-byte length, 4-byte type, payload.
func atom(typ string, payload []byte) []byte {
	out := make([]byte, 8+len(payload))
	binary.BigEndian.PutUint32(out[0:4], uint32(len(payload)+8))
	copy(out[4:8], typ)
	copy(out[8:], payload)
	return out
}

func TestAudioDurationM4A(t *testing.T) {
	// mvhd v0: version/flags, creation, modification, timescale, duration.
	mvhd := make([]byte, 20)
	binary.BigEndian.PutUint32(mvhd[12:16], 1000) // timescale
	binary.BigEndian.PutUint32(mvhd[16:20], 5000) // duration

	data := atom("ftyp", []byte("M4A "))
	data = append(data, atom("moov", atom("mvhd", mvhd))...)

	path := filepath.Join(t.TempDir(), "tone.m4a")
	require.NoError(t, os.WriteFile(path, data, 0o644))

	got, err := audioDurationSeconds(path)
	require.NoError(t, err)
	require.Equal(t, 5, got)
}

func TestAudioDurationUnknownFormat(t *testing.T) {
	path := filepath.Join(t.TempDir(), "notes.txt")
	require.NoError(t, os.WriteFile(path, []byte("hello"), 0o644))

	got, err := audioDurationSeconds(path)
	require.NoError(t, err)
	require.Equal(t, 0, got)
}

func TestAudioDurationTruncatedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "trunc.flac")
	require.NoError(t, os.WriteFile(path, []byte("fLaC\x00"), 0o644))

	got, err := audioDurationSeconds(path)
	require.NoError(t, err)
	require.Equal(t, 0, got)
}
