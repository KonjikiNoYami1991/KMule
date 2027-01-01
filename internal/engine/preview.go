package engine

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"kmule/internal/ed2k"
)

// A preview shows a file while it stays where it is: only the bytes a
// player asks for leave the machine. For a download, only parts that
// passed verification are shown, so nothing made up or damaged passes for
// the file's content; what is missing is reported as missing.

// ErrNotThere says that the bytes asked for have not been downloaded yet.
var ErrNotThere = errors.New("this part of the file has not been downloaded yet")

// PreviewInfo says what can be shown of a file and how.
type PreviewInfo struct {
	Hash     string `json:"hash"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Complete bool   `json:"complete"`
	// Kind is what the content is, read from its first bytes and not from
	// its name: video, audio, image, text, archive, document, program or
	// other. Format names it ("Matroska", "ZIP"); both are empty while the
	// start of the file is missing.
	Kind   string `json:"kind"`
	Format string `json:"format"`
	// MIME is the type a browser is given. Empty: the content is only
	// offered as a download, never shown in the page.
	MIME string `json:"mime"`
	// Browser says that browsers usually play or show this format
	// themselves; otherwise an external player is needed.
	Browser bool `json:"browser"`
	// Misleading is set when the name promises something the content is
	// not: "program" (a program behind a media name), "double" (a name
	// like film.avi.exe) or "other" (another kind than the name says).
	Misleading string `json:"misleading,omitempty"`
	Available  int64  `json:"available"`  // verified bytes
	FromStart  int64  `json:"from_start"` // of those, the ones in a row from the start
	// Spans are the verified stretches, as [start, end) pairs.
	Spans [][2]int64 `json:"spans"`
	// FirstAndLast: the first and the last part are there, which is what
	// most players need to start and to seek.
	FirstAndLast bool `json:"first_and_last"`
	// PreviewFirst is the download's setting to fetch those two first.
	PreviewFirst bool `json:"preview_first"`
	// Wait says why nothing can be shown yet: "start" (the first part is
	// not there), or empty.
	Wait string `json:"wait,omitempty"`
}

// PreviewFile reads the verified bytes of a download or of a shared file.
type PreviewFile struct {
	Name string
	Size int64
	d    *Download
	f    *os.File // a shared file
}

// OpenPreview opens a download or a shared file for reading.
func (e *Engine) OpenPreview(h ed2k.Hash) (*PreviewFile, error) {
	e.mu.Lock()
	d, sf := e.downloads[h], e.shared[h]
	e.mu.Unlock()
	// A file can be both, when it is downloaded again: the finished one is
	// worth showing, unless it is gone from its folder.
	var gone error
	if sf != nil {
		f, err := os.Open(sf.Path)
		if err == nil {
			return &PreviewFile{Name: sf.Name, Size: sf.Size, f: f}, nil
		}
		gone = err
	}
	if d != nil {
		return &PreviewFile{Name: d.Name, Size: d.Size, d: d}, nil
	}
	if gone != nil {
		return nil, gone
	}
	return nil, errors.New("no such file")
}

func (p *PreviewFile) Close() {
	if p.f != nil {
		p.f.Close()
	}
}

// Spans lists the verified stretches of the file.
func (p *PreviewFile) Spans() [][2]int64 {
	if p.d == nil {
		return [][2]int64{{0, p.Size}}
	}
	p.d.mu.Lock()
	defer p.d.mu.Unlock()
	var out [][2]int64
	for part, ok := range p.d.Done {
		if !ok {
			continue
		}
		start := int64(part) * ed2k.PartSize
		end := start + partLen(p.d.Size, part)
		if n := len(out); n > 0 && out[n-1][1] == start {
			out[n-1][1] = end
		} else {
			out = append(out, [2]int64{start, end})
		}
	}
	return out
}

// Available is the number of verified bytes in a row from off.
func (p *PreviewFile) Available(off int64) int64 {
	if off < 0 || off >= p.Size {
		return 0
	}
	if p.d == nil {
		return p.Size - off
	}
	p.d.mu.Lock()
	defer p.d.mu.Unlock()
	end := off
	for part := int(off / ed2k.PartSize); part < len(p.d.Done) && p.d.Done[part]; part++ {
		end = int64(part)*ed2k.PartSize + partLen(p.d.Size, part)
	}
	return end - off
}

// ReadAt reads verified bytes only. It returns ErrNotThere when the first
// byte asked for is missing, and fewer bytes than asked when the verified
// stretch ends sooner.
func (p *PreviewFile) ReadAt(b []byte, off int64) (int, error) {
	if off >= p.Size {
		return 0, io.EOF
	}
	n := min(int64(len(b)), p.Available(off))
	if n == 0 {
		return 0, ErrNotThere
	}
	var f io.ReaderAt = p.f
	if p.f == nil {
		f = p.d.file
	}
	got, err := f.ReadAt(b[:n], off)
	if errors.Is(err, os.ErrClosed) { // the download was just completed or removed
		return 0, ErrNotThere
	}
	if err == io.EOF && int64(got) == n {
		err = nil
	}
	if err == nil && got < len(b) && off+int64(got) < p.Size {
		err = ErrNotThere
	}
	return got, err
}

// Preview says what can be shown of a file.
func (e *Engine) Preview(h ed2k.Hash) (PreviewInfo, error) {
	p, err := e.OpenPreview(h)
	if err != nil {
		return PreviewInfo{}, err
	}
	defer p.Close()
	info := PreviewInfo{Hash: h.String(), Name: p.Name, Size: p.Size, Complete: p.d == nil, Spans: p.Spans()}
	if info.Spans == nil {
		info.Spans = [][2]int64{}
	}
	for _, s := range info.Spans {
		info.Available += s[1] - s[0]
	}
	info.FromStart = p.Available(0)
	if p.d != nil {
		p.d.mu.Lock()
		info.PreviewFirst = p.d.PreviewFirst
		n := len(p.d.Done)
		info.FirstAndLast = n > 0 && p.d.Done[0] && p.d.Done[n-1]
		p.d.mu.Unlock()
	} else {
		info.FirstAndLast = true
	}
	if info.FromStart == 0 && p.Size > 0 {
		info.Wait = "start"
		return info, nil
	}
	head := make([]byte, min(4096, info.FromStart))
	if _, err := p.ReadAt(head, 0); err != nil && len(head) > 0 {
		info.Wait = "start"
		return info, nil
	}
	c := sniff(head)
	info.Kind, info.Format, info.MIME, info.Browser = c.kind, c.format, c.mime, c.browser
	info.Misleading = misleading(p.Name, c.kind)
	return info, nil
}

// SetPreviewFirst makes a download fetch its first and last part before
// the others, as eMule does for previews.
func (e *Engine) SetPreviewFirst(h ed2k.Hash, on bool) error {
	return e.changeDownload(h, func(d *Download) { d.PreviewFirst = on })
}

type content struct {
	kind, format, mime string
	browser            bool
}

// sniff names the content from its first bytes. Only types that cannot run
// anything in a page get a MIME type: HTML, SVG, XML and scripts stay
// without one and are offered as plain downloads.
func sniff(b []byte) content {
	has := func(off int, sig string) bool { return len(b) >= off+len(sig) && string(b[off:off+len(sig)]) == sig }
	switch {
	case has(0, "\x1a\x45\xdf\xa3"):
		if bytes.Contains(b[:min(len(b), 64)], []byte("webm")) {
			return content{"video", "WebM", "video/webm", true}
		}
		return content{"video", "Matroska", "video/x-matroska", false}
	case has(4, "ftyp"):
		brand := ""
		if len(b) >= 12 {
			brand = string(b[8:12])
		}
		switch {
		case strings.HasPrefix(brand, "M4A"):
			return content{"audio", "MPEG-4 audio", "audio/mp4", true}
		case brand == "qt  ":
			return content{"video", "QuickTime", "video/quicktime", true} // H.264 inside plays in Chromium and Safari; the page says so when it does not
		case brand == "avif" || brand == "heic" || brand == "mif1":
			return content{"image", "HEIF/AVIF", "", false}
		}
		return content{"video", "MP4", "video/mp4", true}
	case has(0, "RIFF") && has(8, "AVI "):
		return content{"video", "AVI", "video/x-msvideo", false}
	case has(0, "RIFF") && has(8, "WAVE"):
		return content{"audio", "WAV", "audio/wav", true}
	case has(0, "RIFF") && has(8, "WEBP"):
		return content{"image", "WebP", "image/webp", true}
	case has(0, "\x00\x00\x01\xba"), has(0, "\x00\x00\x01\xb3"):
		return content{"video", "MPEG", "video/mpeg", false}
	case len(b) >= 189 && b[0] == 0x47 && b[188] == 0x47:
		return content{"video", "MPEG-TS", "video/mp2t", false}
	case has(0, "\x30\x26\xb2\x75\x8e\x66\xcf\x11"):
		return content{"video", "ASF/WMV", "video/x-ms-asf", false}
	case has(0, "FLV\x01"):
		return content{"video", "Flash video", "video/x-flv", false}
	case has(0, "OggS"):
		return content{"audio", "Ogg", "audio/ogg", true}
	case has(0, "fLaC"):
		return content{"audio", "FLAC", "audio/flac", true}
	case has(0, "ID3"), len(b) >= 2 && b[0] == 0xff && b[1]&0xe6 == 0xe2:
		return content{"audio", "MP3", "audio/mpeg", true}
	case has(0, "\xff\xd8\xff"):
		return content{"image", "JPEG", "image/jpeg", true}
	case has(0, "\x89PNG\r\n\x1a\n"):
		return content{"image", "PNG", "image/png", true}
	case has(0, "GIF87a"), has(0, "GIF89a"):
		return content{"image", "GIF", "image/gif", true}
	case has(0, "BM") && len(b) > 14 && b[6] == 0 && b[7] == 0:
		return content{"image", "BMP", "image/bmp", true}
	case has(0, "PK\x03\x04"), has(0, "PK\x05\x06"):
		return content{"archive", "ZIP", "", false}
	case has(0, "Rar!\x1a\x07"):
		return content{"archive", "RAR", "", false}
	case has(0, "7z\xbc\xaf\x27\x1c"):
		return content{"archive", "7-Zip", "", false}
	case has(0, "\x1f\x8b"):
		return content{"archive", "gzip", "", false}
	case has(0, "BZh"), has(0, "\xfd7zXZ\x00"):
		return content{"archive", "compressed", "", false}
	case has(0x8001, "CD001"), has(0, "\x00\x00\x00\x00\x00\x00\x00\x00") && len(b) >= 4096 && bytes.Count(b, []byte{0}) == len(b):
		return content{"archive", "disc image", "", false}
	case has(0, "%PDF-"):
		return content{"document", "PDF", "", false}
	case has(0, "MZ"):
		return content{"program", "Windows program", "", false}
	case has(0, "\x7fELF"):
		return content{"program", "Linux program", "", false}
	case has(0, "\xcf\xfa\xed\xfe"), has(0, "\xca\xfe\xba\xbe"), has(0, "#!"):
		return content{"program", "program or script", "", false}
	case has(0, "\xd0\xcf\x11\xe0"):
		return content{"document", "Office or installer file", "", false}
	}
	if len(b) > 0 && looksLikeText(b) {
		low := strings.ToLower(string(b[:min(len(b), 512)]))
		for _, tag := range []string{"<!doctype", "<html", "<svg", "<?xml", "<script", "<head", "<body", "<iframe"} {
			if strings.Contains(low, tag) {
				return content{"document", "HTML or XML", "", false}
			}
		}
		return content{"text", "text", "text/plain; charset=utf-8", true}
	}
	return content{"other", "", "", false}
}

func looksLikeText(b []byte) bool {
	if bytes.IndexByte(b, 0) >= 0 {
		return false
	}
	// A cut in the middle of a character at the end does not count.
	for cut := 0; cut < 4 && cut < len(b); cut++ {
		if utf8.Valid(b[:len(b)-cut]) {
			return true
		}
	}
	odd := 0
	for _, c := range b { // old 8-bit text: few control characters
		if c < 0x20 && c != '\n' && c != '\r' && c != '\t' {
			odd++
		}
	}
	return odd*100 < len(b)
}

var kindByExt = map[string]string{
	"avi": "video", "mkv": "video", "mp4": "video", "m4v": "video", "mov": "video", "wmv": "video", "mpg": "video", "mpeg": "video", "ts": "video", "webm": "video", "flv": "video", "divx": "video", "ogm": "video", "vob": "video",
	"mp3": "audio", "flac": "audio", "ogg": "audio", "wav": "audio", "m4a": "audio", "wma": "audio", "aac": "audio", "opus": "audio", "ape": "audio",
	"jpg": "image", "jpeg": "image", "png": "image", "gif": "image", "bmp": "image", "webp": "image",
	"txt": "text", "nfo": "text", "srt": "text", "sub": "text", "log": "text", "md": "text", "csv": "text",
	"zip": "archive", "rar": "archive", "7z": "archive", "gz": "archive", "iso": "archive", "tar": "archive", "cbz": "archive", "cbr": "archive",
	"pdf": "document", "epub": "archive", "doc": "document", "docx": "archive",
	"exe": "program", "msi": "document", "scr": "program", "com": "program", "bat": "program", "cmd": "program", "dll": "program", "sh": "program", "ps1": "program", "vbs": "program", "js": "program", "jar": "archive", "apk": "archive", "lnk": "program",
}

// misleading compares what the name promises with what the content is.
func misleading(name, kind string) string {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
	promised := kindByExt[ext]
	inner := strings.ToLower(strings.TrimPrefix(filepath.Ext(strings.TrimSuffix(name, filepath.Ext(name))), "."))
	if promised == "program" && kindByExt[inner] != "" && kindByExt[inner] != "program" && kindByExt[inner] != "archive" {
		return "double" // film.avi.exe
	}
	if kind == "" || kind == "other" || promised == "" || promised == kind {
		return ""
	}
	if kind == "program" {
		return "program"
	}
	media := func(k string) bool { return k == "video" || k == "audio" }
	if media(promised) && media(kind) { // a video container with sound only, and the like
		return ""
	}
	if promised == "text" && kind == "document" || promised == "document" && kind == "archive" || promised == "program" {
		return ""
	}
	return "other"
}

// ArchiveEntry is one file inside an archive.
type ArchiveEntry struct {
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	Program bool   `json:"program,omitempty"` // by its name, something that runs
}

// PreviewArchive lists what a ZIP file holds. The list is at the end of a
// ZIP, so a download needs its last part. Other archive formats are not
// read.
func (e *Engine) PreviewArchive(h ed2k.Hash) ([]ArchiveEntry, error) {
	p, err := e.OpenPreview(h)
	if err != nil {
		return nil, err
	}
	defer p.Close()
	head := make([]byte, 4)
	if _, err := p.ReadAt(head, 0); err != nil {
		return nil, ErrNotThere
	}
	if string(head[:2]) != "PK" {
		return nil, errors.New("only ZIP archives can be listed")
	}
	zr, err := zip.NewReader(p, p.Size)
	if err != nil {
		if errors.Is(err, ErrNotThere) {
			return nil, errors.New("the list of a ZIP is at its end: the last part has not been downloaded yet")
		}
		return nil, errors.New("the ZIP could not be read: " + err.Error())
	}
	out := []ArchiveEntry{}
	for i, f := range zr.File {
		if i == 2000 {
			break
		}
		name := strings.ToValidUTF8(f.Name, "?")
		if len(name) > 300 {
			name = name[:300]
		}
		ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
		out = append(out, ArchiveEntry{Name: name, Size: int64(f.UncompressedSize64), Program: kindByExt[ext] == "program"})
	}
	return out, nil
}
