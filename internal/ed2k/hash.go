package ed2k

import (
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
)

// PartSize is the size of an eD2K part. Each part has its own MD4 hash.
const PartSize = 9728000

// BlockSize is the largest block requested from a peer at once.
const BlockSize = 184320

// Hash is an MD4 hash: a file id, a part hash or a user id.
type Hash [16]byte

func (h Hash) String() string { return hex.EncodeToString(h[:]) }

// ParseHash reads a 32-digit hexadecimal hash.
func ParseHash(s string) (Hash, error) {
	var h Hash
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != 16 {
		return h, errors.New("not a 32-digit hexadecimal hash")
	}
	copy(h[:], b)
	return h, nil
}

// MarshalText and UnmarshalText make Hash usable in JSON, also as a map key.
func (h Hash) MarshalText() ([]byte, error) { return []byte(h.String()), nil }
func (h *Hash) UnmarshalText(b []byte) error {
	v, err := ParseHash(string(b))
	*h = v
	return err
}

// PartCount is the number of parts that hold data.
func PartCount(size int64) int {
	if size == 0 {
		return 0
	}
	return int((size + PartSize - 1) / PartSize)
}

// HashsetCount is the number of hashes in a file's hashset. A file whose size
// is an exact multiple of the part size has one more hash, of no data: this
// is how eMule computes it, and the file hash depends on it.
func HashsetCount(size int64) int {
	if size < PartSize {
		return 0
	}
	return int(size/PartSize) + 1
}

// FileHash derives the file hash from the part hashes.
func FileHash(parts []Hash) Hash {
	var out Hash
	if len(parts) == 1 {
		return parts[0]
	}
	d := NewMD4()
	for _, p := range parts {
		d.Write(p[:])
	}
	copy(out[:], d.Sum(nil))
	return out
}

// HashReader hashes a whole file. It returns the file hash and the hashset
// (empty for files smaller than one part). progress, if not nil, receives the
// number of bytes read so far.
func HashReader(r io.Reader, progress func(int64)) (Hash, []Hash, int64, error) {
	h, set, _, n, err := HashReaderAICH(r, progress)
	return h, set, n, err
}

// HashReaderAICH is HashReader that builds the file's AICH tree in the
// same pass.
func HashReaderAICH(r io.Reader, progress func(int64)) (Hash, []Hash, *AICHSet, int64, error) {
	var parts []Hash
	var blocks [][]AICHHash
	var total int64
	buf := make([]byte, 256*1024)
	for {
		d := NewMD4()
		var sha AICHBlockHasher
		n, err := io.CopyBuffer(io.MultiWriter(d, &sha), io.LimitReader(r, PartSize), buf)
		total += n
		if progress != nil {
			progress(total)
		}
		if err != nil {
			return Hash{}, nil, nil, 0, err
		}
		var h Hash
		copy(h[:], d.Sum(nil))
		parts = append(parts, h)
		if n > 0 {
			blocks = append(blocks, sha.Done())
		}
		if n < PartSize {
			break
		}
	}
	aich, _ := NewAICHSet(total, blocks) // nil for an empty file
	if total < PartSize {
		return parts[0], nil, aich, total, nil
	}
	return FileHash(parts), parts, aich, total, nil
}

// HashPart hashes one part's data.
func HashPart(data []byte) Hash {
	var h Hash
	d := NewMD4()
	d.Write(data)
	copy(h[:], d.Sum(nil))
	return h
}

// Link is an ed2k file link.
type Link struct {
	Name    string
	Size    int64
	Hash    Hash
	Sources []string  // "ip:port"
	AICH    *AICHHash // the root of the AICH tree, when the link carries it
}

// ParseLink reads ed2k://|file|name|size|hash|/ with optional sources.
func ParseLink(s string) (Link, error) {
	var l Link
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(strings.ToLower(s), "ed2k://|file|") {
		return l, errors.New("not an ed2k file link")
	}
	f := strings.Split(s[len("ed2k://|"):], "|")
	if len(f) < 4 {
		return l, errors.New("incomplete ed2k link")
	}
	name, err := url.PathUnescape(f[1])
	if err != nil {
		name = f[1]
	}
	l.Name = SafeName(name)
	l.Size, err = strconv.ParseInt(f[2], 10, 64)
	if err != nil || l.Size <= 0 {
		return l, errors.New("bad size in ed2k link")
	}
	if l.Hash, err = ParseHash(f[3]); err != nil {
		return l, errors.New("bad hash in ed2k link")
	}
	for _, field := range f[4:] {
		if rest, ok := strings.CutPrefix(field, "h="); ok {
			if h, err := ParseAICH(rest); err == nil {
				l.AICH = &h
			}
		}
		if rest, ok := strings.CutPrefix(field, "sources,"); ok {
			for _, src := range strings.Split(rest, ",") {
				if strings.Count(src, ":") == 1 {
					l.Sources = append(l.Sources, src)
				}
			}
		}
	}
	return l, nil
}

func (l Link) String() string {
	aich := ""
	if l.AICH != nil {
		aich = "h=" + l.AICH.String() + "|"
	}
	return fmt.Sprintf("ed2k://|file|%s|%d|%s|%s/", url.PathEscape(l.Name), l.Size, strings.ToUpper(l.Hash.String()), aich)
}

// SafeName makes a name received from the network safe to use as a file
// name: no path separators, no control characters, never empty or a dot name.
func SafeName(name string) string {
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '_'
		}
		return r
	}, name)
	name = strings.Trim(name, " .")
	if name == "" {
		name = "unnamed"
	}
	if len(name) > 200 {
		name = strings.ToValidUTF8(name[:200], "")
	}
	// Windows keeps these names for devices, with any extension.
	stem, _, _ := strings.Cut(strings.ToUpper(name), ".")
	switch stem = strings.TrimSpace(stem); {
	case stem == "CON", stem == "PRN", stem == "AUX", stem == "NUL",
		len(stem) == 4 && (strings.HasPrefix(stem, "COM") || strings.HasPrefix(stem, "LPT")) && stem[3] >= '0' && stem[3] <= '9':
		name = "_" + name
	}
	return name
}
