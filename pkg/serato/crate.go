// Package serato implements the portable .crate file format Serato DJ uses
// to store playlists on volumes. Serato has no playlist import API; crates
// are files it reads from <volume root>/_Serato_/Subcrates/ when the volume
// is connected (the documented portable-library mechanism).
//
// The format is a sequence of big-endian tagged records:
// <4-byte ASCII tag><u32 BE length><payload>. Payloads are UTF-16BE strings
// ("t" and "p" tags), nested record structs ("o" tags), 1-byte booleans
// ("b") or big-endian integers ("u"). The layout mirrors what current
// Serato versions write for a new crate, cross-checked against the
// independently maintained serato-tools reference implementation.
package serato

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"unicode/utf16"
)

// CrateVersion is the version string current Serato versions read and write.
const CrateVersion = "1.0/Serato ScratchLive Crate"

// maxCrateNameLen caps the crate filename (the crate name); longer names
// would make the drop location awkward to reach in a file browser.
const maxCrateNameLen = 150

// defaultColumns are the view columns Serato gives a new crate, in order,
// each with width "0".
var defaultColumns = []string{
	"song", "playCount", "artist", "bpm", "key",
	"album", "length", "comment", "added",
}

// Crate is a Serato playlist: an ordered list of tracks. Track paths are
// relative to the root of the volume the .crate file is dropped on
// (Serato's portable-library convention), forward-slash separated.
type Crate struct {
	Tracks []string
}

// Encode renders the crate as Serato "vrsn" records: the version, Serato's
// default view settings, then one otrk/ptrk record per track, in order.
func (c Crate) Encode() []byte {
	var b []byte
	b = appendRecord(b, "vrsn", utf16be(CrateVersion))

	var osrt []byte
	osrt = appendRecord(osrt, "tvcn", utf16be("key"))
	osrt = appendRecord(osrt, "brev", []byte{0})
	b = appendRecord(b, "osrt", osrt)

	for _, col := range defaultColumns {
		var ovct []byte
		ovct = appendRecord(ovct, "tvcn", utf16be(col))
		ovct = appendRecord(ovct, "tvcw", utf16be("0"))
		b = appendRecord(b, "ovct", ovct)
	}

	for _, track := range c.Tracks {
		var otrk []byte
		otrk = appendRecord(otrk, "ptrk", utf16be(track))
		b = appendRecord(b, "otrk", otrk)
	}
	return b
}

// ParsedCrate is the decoded content of a .crate file.
type ParsedCrate struct {
	Version string
	Tracks  []string
}

// Parse decodes a .crate file. Unknown record tags are skipped by length
// (forward compatibility); it fails on truncated input, out-of-range
// lengths, odd-length UTF-16 payloads, and a missing version record.
func Parse(data []byte) (ParsedCrate, error) {
	records, err := parseStruct(data, "crate")
	if err != nil {
		return ParsedCrate{}, err
	}
	out := ParsedCrate{}
	for _, r := range records {
		switch r.tag {
		case "vrsn":
			if out.Version != "" {
				continue
			}
			s, err := decodeUTF16BE(r.payload)
			if err != nil {
				return ParsedCrate{}, fmt.Errorf("vrsn: %w", err)
			}
			out.Version = s
		case "otrk":
			inner, err := parseStruct(r.payload, "otrk")
			if err != nil {
				return ParsedCrate{}, err
			}
			for _, ir := range inner {
				if ir.tag != "ptrk" {
					continue
				}
				s, err := decodeUTF16BE(ir.payload)
				if err != nil {
					return ParsedCrate{}, fmt.Errorf("ptrk: %w", err)
				}
				out.Tracks = append(out.Tracks, s)
			}
		}
	}
	if out.Version == "" {
		return ParsedCrate{}, errors.New("missing vrsn version record")
	}
	return out, nil
}

type record struct {
	tag     string
	payload []byte
}

// parseStruct decodes a flat sequence of tagged records.
func parseStruct(data []byte, ctx string) ([]record, error) {
	var out []record
	for i := 0; i < len(data); {
		if len(data)-i < 8 {
			return nil, fmt.Errorf("%s: truncated record header at offset %d", ctx, i)
		}
		tag := string(data[i : i+4])
		n := binary.BigEndian.Uint32(data[i+4 : i+8])
		if uint64(len(data)-i-8) < uint64(n) {
			return nil, fmt.Errorf("%s: record %q length %d exceeds input at offset %d", ctx, tag, n, i)
		}
		payload := data[i+8 : i+8+int(n)]
		if err := validatePayload(tag, payload); err != nil {
			return nil, fmt.Errorf("%s: %w", ctx, err)
		}
		out = append(out, record{tag: tag, payload: payload})
		i += 8 + int(n)
	}
	return out, nil
}

// validatePayload checks a record payload against its tag's type family.
func validatePayload(tag string, payload []byte) error {
	if tag == "" || len(tag) != 4 {
		return errors.New("invalid tag")
	}
	switch tag[0] {
	case 't', 'p': // UTF-16BE text
		if len(payload)%2 != 0 {
			return fmt.Errorf("record %q has odd-length utf-16 payload", tag)
		}
	case 'o': // nested struct: nothing to validate here; callers recurse
	case 'b':
		if len(payload) != 1 {
			return fmt.Errorf("record %q: bool payload must be 1 byte", tag)
		}
	case 'u':
		// "u?": 16-bit when the second character is 's', else 32-bit.
		size := 4
		if len(tag) > 1 && tag[1] == 's' {
			size = 2
		}
		if len(payload) != size {
			return fmt.Errorf("record %q: int payload must be %d bytes", tag, size)
		}
	case 's': // raw bytes (e.g. sbav): no validation
	}
	return nil
}

func decodeUTF16BE(b []byte) (string, error) {
	if len(b)%2 != 0 {
		return "", errors.New("odd-length utf-16 payload")
	}
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.BigEndian.Uint16(b[2*i : 2*i+2])
	}
	// utf16.Decode pairs surrogates and replaces malformed units, matching
	// the reference implementations' permissive decoding.
	return string(utf16.Decode(u)), nil
}

// runesFromUTF16 decodes UTF-16 code units, pairing surrogates, without
// failing on malformed units (replaced with U+FFFD, like the reference
// implementations).
// utf16be encodes s as UTF-16BE, using surrogate pairs for runes above
// the BMP, matching Python's "utf-16-be" and Serato's own writer.
func utf16be(s string) []byte {
	u := utf16.Encode([]rune(s))
	b := make([]byte, 2*len(u))
	for i, r := range u {
		b[2*i] = byte(r >> 8)
		b[2*i+1] = byte(r)
	}
	return b
}

// appendRecord appends one tagged record to b.
func appendRecord(b []byte, tag string, payload []byte) []byte {
	b = append(b, tag...)
	var lenb [4]byte
	binary.BigEndian.PutUint32(lenb[:], uint32(len(payload)))
	b = append(b, lenb[:]...)
	return append(b, payload...)
}

// VolumeRoot splits a base path into the volume root a crate file belongs
// to and the subpath under it. macOS external volumes mount at
// /Volumes/<name>; Windows drives at X:\. Any other absolute path is a
// home-library path: the crate goes in the user's Music/_Serato_ folder
// and tracks are relative to the system root.
//
// The subpath has no leading slash and always ends with one (unless empty),
// so track paths are sub + "<stored file_path>".
func VolumeRoot(base string) (string, string, error) {
	base = strings.TrimSpace(base)
	if base == "" {
		return "", "", errors.New("base path is required")
	}
	// Windows: X:\ or X:\sub\...
	if len(base) >= 2 && base[1] == ':' {
		letter := base[0]
		if (letter < 'A' || letter > 'Z') && (letter < 'a' || letter > 'z') {
			return "", "", fmt.Errorf("invalid drive letter in %q", base)
		}
		root := string(letter) + `:\`
		after := base[2:]
		if !strings.ContainsAny(after, `\`+"/") {
			return "", "", fmt.Errorf("windows base needs a separator: %q", base)
		}
		rest := strings.TrimLeft(after, `\`+"/")
		if rest == "" {
			return root, "", nil
		}
		return root, strings.ReplaceAll(rest, `\`, `/`) + "/", nil
	}
	if !strings.HasPrefix(base, "/") {
		return "", "", fmt.Errorf("base path must be absolute: %q", base)
	}
	if base == "/Volumes" || base == "/Volumes/" {
		return "", "", fmt.Errorf("no volume name in %q", base)
	}
	if strings.HasPrefix(base, "/Volumes/") {
		comps := strings.Split(strings.TrimPrefix(base, "/Volumes/"), "/")
		name := comps[0]
		if name == "" || name == "." || name == ".." {
			return "", "", fmt.Errorf("no volume name in %q", base)
		}
		root := "/Volumes/" + name
		if len(comps) == 1 {
			return root, "", nil
		}
		return root, strings.Join(comps[1:], "/") + "/", nil
	}
	if base == "/" {
		return "", "", errors.New("base path must name a folder")
	}
	return "/", strings.TrimPrefix(base, "/") + "/", nil
}

// crateNameInvalid replaces characters that would change the crate's
// meaning or break the filename: '/' and '\' (path separators), '%' (part
// of Serato's %% subcrate separator), and Windows-hostile characters.
var crateNameInvalid = strings.NewReplacer(
	"/", "-", `\`, "-", "<", ">", ":", "-", `"`, "-", "|", "-", "?", "*", "%", "-",
)

// SanitizeCrateName makes a playlist name safe to use as a crate filename.
// The filename IS the crate name in Serato, so nothing else is transformed.
func SanitizeCrateName(name string) string {
	out := crateNameInvalid.Replace(name)
	out = strings.TrimSpace(out)
	if len(out) > maxCrateNameLen {
		out = strings.TrimRight(out[:maxCrateNameLen], " -")
	}
	if out == "" {
		return "Playlist"
	}
	return out
}
