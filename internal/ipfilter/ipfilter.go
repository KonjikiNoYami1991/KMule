// Package ipfilter keeps a list of address ranges that KMule refuses to talk
// to. It reads the eMule format (ipfilter.dat) and the PeerGuardian text
// format, plain or inside a zip or gzip file.
package ipfilter

import (
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

// Range is a span of IPv4 addresses with its level. As in eMule, a lower
// level means a stronger reason to block; ranges below the chosen level
// are blocked.
type Range struct {
	From, To uint32
	Level    uint8
}

const maxUnpacked = 400 << 20

// Filter answers whether an address is blocked. The zero value blocks nothing.
type Filter struct {
	mu     sync.RWMutex
	all    []Range
	active []Range // below the level, sorted, without overlaps
	level  int
	hits   atomic.Int64
}

func ipNumber(ip net.IP) (uint32, bool) {
	v4 := ip.To4()
	if v4 == nil {
		return 0, false
	}
	return binary.BigEndian.Uint32(v4), true
}

// parseIP reads a dotted address whose numbers may carry leading zeros,
// which net.ParseIP refuses.
func parseIP(s string) (uint32, bool) {
	var v uint32
	parts := strings.Split(strings.TrimSpace(s), ".")
	if len(parts) != 4 {
		return 0, false
	}
	for _, p := range parts {
		n, err := strconv.ParseUint(p, 10, 16)
		if err != nil || n > 255 {
			return 0, false
		}
		v = v<<8 | uint32(n)
	}
	return v, true
}

// Unpack returns the list inside a downloaded file: the first entry of a zip
// archive, the content of a gzip file, or the data itself.
func Unpack(data []byte) ([]byte, error) {
	switch {
	case bytes.HasPrefix(data, []byte("PK\x03\x04")):
		z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return nil, err
		}
		for _, f := range z.File {
			if f.FileInfo().IsDir() {
				continue
			}
			r, err := f.Open()
			if err != nil {
				return nil, err
			}
			defer r.Close()
			return readLimited(r)
		}
		return nil, errors.New("the archive is empty")
	case bytes.HasPrefix(data, []byte{0x1f, 0x8b}):
		r, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		return readLimited(r)
	}
	return data, nil
}

func readLimited(r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, maxUnpacked+1))
	if err == nil && len(b) > maxUnpacked {
		err = errors.New("the list is too large")
	}
	return b, err
}

// Parse reads a list. Lines it does not understand are skipped; a file with
// no usable line at all is an error, so that a web page served in place of
// the list is not taken for an empty one.
func Parse(data []byte) ([]Range, error) {
	var out []Range
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' || line[0] == '/' {
			continue
		}
		var span string
		level := 0
		if line[0] >= '0' && line[0] <= '9' { // 1.2.3.4 - 1.2.3.9 , 100 , name
			fields := strings.SplitN(line, ",", 3)
			span = fields[0]
			if len(fields) > 1 {
				n, err := strconv.Atoi(strings.TrimSpace(fields[1]))
				if err != nil || n < 0 || n > 255 {
					continue
				}
				level = n
			}
		} else if i := strings.LastIndexByte(line, ':'); i >= 0 { // name:1.2.3.4-1.2.3.9
			span = line[i+1:]
		} else {
			continue
		}
		ends := strings.SplitN(span, "-", 2)
		if len(ends) != 2 {
			continue
		}
		from, ok1 := parseIP(ends[0])
		to, ok2 := parseIP(ends[1])
		if !ok1 || !ok2 || from > to {
			continue
		}
		out = append(out, Range{from, to, uint8(level)})
	}
	if len(out) == 0 {
		return nil, errors.New("no address ranges found in the list")
	}
	return out, nil
}

// Set replaces the list and the level below which ranges are blocked.
func (f *Filter) Set(ranges []Range, level int) {
	var active []Range
	for _, r := range ranges {
		if int(r.Level) < level {
			active = append(active, r)
		}
	}
	sort.Slice(active, func(i, j int) bool { return active[i].From < active[j].From })
	merged := active[:0]
	for _, r := range active {
		if n := len(merged); n > 0 && r.From <= merged[n-1].To+1 && merged[n-1].To != 0xFFFFFFFF {
			merged[n-1].To = max(merged[n-1].To, r.To)
			continue
		} else if n > 0 && merged[n-1].To == 0xFFFFFFFF {
			break
		}
		merged = append(merged, r)
	}
	f.mu.Lock()
	f.all, f.active, f.level = ranges, merged, level
	f.mu.Unlock()
}

// Ranges is the number of ranges being blocked.
func (f *Filter) Ranges() int {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return len(f.active)
}

// Hits is how many times Blocked said yes.
func (f *Filter) Hits() int64 { return f.hits.Load() }

func (f *Filter) contains(v uint32) bool {
	f.mu.RLock()
	defer f.mu.RUnlock()
	i := sort.Search(len(f.active), func(i int) bool { return f.active[i].To >= v })
	return i < len(f.active) && f.active[i].From <= v
}

// Blocked reports whether ip is in a blocked range, and counts it.
func (f *Filter) Blocked(ip net.IP) bool {
	v, ok := ipNumber(ip)
	if !ok || !f.contains(v) {
		return false
	}
	f.hits.Add(1)
	return true
}

// BlockedAddr is Blocked for "ip" or "ip:port"; names and bad input pass.
func (f *Filter) BlockedAddr(addr string) bool {
	host := addr
	if h, _, err := net.SplitHostPort(addr); err == nil {
		host = h
	}
	ip := net.ParseIP(host)
	return ip != nil && f.Blocked(ip)
}

// Save writes the whole list in a compact form: nine bytes a range.
func (f *Filter) Save(path string) error {
	f.mu.RLock()
	buf := make([]byte, 0, 9*len(f.all))
	for _, r := range f.all {
		buf = binary.BigEndian.AppendUint32(buf, r.From)
		buf = binary.BigEndian.AppendUint32(buf, r.To)
		buf = append(buf, r.Level)
	}
	f.mu.RUnlock()
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, buf, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Load reads a list written by Save.
func Load(path string) ([]Range, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(b)%9 != 0 {
		return nil, errors.New("damaged list")
	}
	out := make([]Range, len(b)/9)
	for i := range out {
		p := b[i*9:]
		out[i] = Range{binary.BigEndian.Uint32(p), binary.BigEndian.Uint32(p[4:]), p[8]}
	}
	return out, nil
}
