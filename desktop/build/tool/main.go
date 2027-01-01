// Writes what a program needs beside its code: on Windows the icon, the
// manifest and the version (a .syso file the Go linker picks up), on macOS
// the .icns icon. Used by scripts/build-desktop.sh.
package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/png"
	"log"
	"os"

	"github.com/tc-hib/winres"
	"github.com/tc-hib/winres/version"
)

func main() {
	log.SetFlags(0)
	if len(os.Args) != 5 {
		log.Fatal("usage: tool syso|icns ICON.png VERSION|- OUT (GOARCH is read from the environment)")
	}
	src, err := os.ReadFile(os.Args[2])
	check(err)
	img, err := png.Decode(bytes.NewReader(src))
	check(err)
	out, err := os.Create(os.Args[4])
	check(err)
	if os.Args[1] == "icns" {
		check(icns(out, img))
	} else {
		check(syso(out, img, os.Args[3]))
	}
	check(out.Close())
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func syso(out *os.File, img image.Image, ver string) error {
	rs := winres.ResourceSet{}
	icon, err := winres.NewIconFromResizedImage(img, []int{256, 128, 64, 48, 32, 24, 20, 16})
	if err != nil {
		return err
	}
	if err := rs.SetIcon(winres.ID(3), icon); err != nil { // the toolkit looks for the window's icon under 3
		return err
	}
	rs.SetManifest(winres.AppManifest{ExecutionLevel: winres.AsInvoker, DPIAwareness: winres.DPIPerMonitorV2, UseCommonControlsV6: true, LongPathAware: true, Compatibility: winres.Win10AndAbove})
	vi := version.Info{}
	vi.SetFileVersion(ver)
	vi.SetProductVersion(ver)
	for k, v := range map[string]string{version.ProductName: "KMule", version.FileDescription: "KMule", version.OriginalFilename: "kmule-desktop.exe", version.LegalCopyright: "GPL-2.0-or-later"} {
		if err := vi.Set(version.LangDefault, k, v); err != nil {
			return err
		}
	}
	rs.SetVersionInfo(vi)
	arch := winres.ArchAMD64
	if os.Getenv("KMULE_ARCH") == "arm64" {
		arch = winres.ArchARM64
	}
	return rs.WriteObject(out, arch)
}

// icns holds PNG images as they are, each under its size's name.
func icns(out *os.File, img image.Image) error {
	var body bytes.Buffer
	for _, e := range []struct {
		name string
		size int
	}{{"ic11", 32}, {"ic07", 128}, {"ic08", 256}, {"ic09", 512}} {
		var p bytes.Buffer
		if err := png.Encode(&p, shrink(img, e.size)); err != nil {
			return err
		}
		body.WriteString(e.name)
		binary.Write(&body, binary.BigEndian, uint32(p.Len()+8))
		body.Write(p.Bytes())
	}
	out.WriteString("icns")
	binary.Write(out, binary.BigEndian, uint32(body.Len()+8))
	_, err := out.Write(body.Bytes())
	return err
}

// shrink averages the pixels each new one covers; the sizes here are
// whole fractions of the source.
func shrink(img image.Image, size int) image.Image {
	b := img.Bounds()
	n := b.Dx() / size
	if n <= 1 {
		return img
	}
	dst := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			var r, g, bl, a uint32
			for j := 0; j < n; j++ {
				for i := 0; i < n; i++ {
					cr, cg, cb, ca := img.At(b.Min.X+x*n+i, b.Min.Y+y*n+j).RGBA()
					r, g, bl, a = r+cr>>8, g+cg>>8, bl+cb>>8, a+ca>>8
				}
			}
			o := dst.PixOffset(x, y)
			if a > 0 {
				dst.Pix[o], dst.Pix[o+1], dst.Pix[o+2], dst.Pix[o+3] = uint8(r*255/a), uint8(g*255/a), uint8(bl*255/a), uint8(a/uint32(n*n))
			}
		}
	}
	return dst
}
