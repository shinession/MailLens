// Command genicon draws the program icon and writes it as a Windows resource object (a .syso file), which
// "go build" links into maillens.exe by its name (the _windows_amd64 suffix keeps it out of other builds).
//
// The icon is the blue tile with the envelope loupe of the logo (docs/logo.md). It is drawn with the same numbers as
// internal/web/static/favicon.svg: change one, change the other, and run this program again.
//
// The standard library has no vector renderer, so the shapes are drawn here by testing sample points (8 x 8 per
// pixel): a rounded rectangle, its outline and a thick line with round ends are all a distance test. The images go
// into the resource as PNG, as an icon may since Windows Vista.
//
// From the repository folder:
//
//	go run ./scripts/genicon                 writes cmd/maillens/icon_windows_amd64.syso
//	go run ./scripts/genicon -png folder     also writes icon-<size>.png into the folder, to look at
package main

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"sort"
)

// The drawing is made in a 128 x 128 square, like the SVG files, and scaled to each size.
const (
	drawing = 128.0
	samples = 8 // samples per pixel, in each direction
)

// sizes of the images in the icon. Windows takes the one that is nearest to the size it needs.
var sizes = []int{16, 20, 24, 32, 40, 48, 64, 128, 256}

type rgba struct{ r, g, b, a float64 } // straight (not premultiplied) alpha, each 0..1

func hex(r, g, b uint8) rgba { return rgba{float64(r) / 255, float64(g) / 255, float64(b) / 255, 1} }

var (
	tileTop    = hex(0x41, 0x77, 0xf7)
	tileBottom = hex(0x1c, 0x46, 0xb6)
	amber      = hex(0xff, 0xc5, 0x3d)
	white      = hex(0xff, 0xff, 0xff)
	glass      = rgba{1, 1, 1, 0.24}
)

// the numbers of the drawing, the same as in internal/web/static/favicon.svg
const (
	tileRadius = 28.0
	// the loupe: a rounded rectangle (the envelope), its outline, the flap and the handle
	frameLeft, frameTop, frameWidth, frameHeight, frameRadius = 16.0, 26.0, 76.0, 54.0, 13.0
	frameStroke                                               = 13.0
	flapStroke                                                = 11.0
	handleStroke                                              = 21.0
)

var (
	flap   = [][2]float64{{34, 47}, {54, 63}, {74, 47}}
	handle = [][2]float64{{91, 79}, {106, 94}} // starts under the outline, so that its round end does not show through the glass
)

// layer is one painted shape: where it is, and its colour at a height.
type layer struct {
	hit   func(x, y float64) bool
	color func(y float64) rgba
}

func fixed(c rgba) func(float64) rgba { return func(float64) rgba { return c } }

// roundedRect is the signed distance to a rounded rectangle: negative inside, positive outside.
func roundedRect(x, y, left, top, w, h, r float64) float64 {
	qx := math.Abs(x-(left+w/2)) - (w/2 - r)
	qy := math.Abs(y-(top+h/2)) - (h/2 - r)
	return math.Hypot(math.Max(qx, 0), math.Max(qy, 0)) + math.Min(math.Max(qx, qy), 0) - r
}

// segment is the distance from a point to the line between two points.
func segment(x, y, x0, y0, x1, y1 float64) float64 {
	dx, dy := x1-x0, y1-y0
	if dx == 0 && dy == 0 {
		return math.Hypot(x-x0, y-y0) // a point
	}
	t := math.Max(0, math.Min(1, ((x-x0)*dx+(y-y0)*dy)/(dx*dx+dy*dy)))
	return math.Hypot(x-(x0+t*dx), y-(y0+t*dy))
}

// thickLine is a line of the given width with round ends and round corners.
func thickLine(width float64, pts [][2]float64) func(x, y float64) bool {
	return func(x, y float64) bool {
		for i := 0; i+1 < len(pts); i++ {
			if segment(x, y, pts[i][0], pts[i][1], pts[i+1][0], pts[i+1][1]) <= width/2 {
				return true
			}
		}
		return false
	}
}

func frameDistance(x, y float64) float64 {
	return roundedRect(x, y, frameLeft, frameTop, frameWidth, frameHeight, frameRadius)
}

// layers in painting order, as in favicon.svg: tile, handle, glass, outline, flap.
func layers() []layer {
	return []layer{
		{func(x, y float64) bool { return roundedRect(x, y, 0, 0, drawing, drawing, tileRadius) <= 0 },
			func(y float64) rgba {
				t := y / drawing
				return rgba{tileTop.r + (tileBottom.r-tileTop.r)*t, tileTop.g + (tileBottom.g-tileTop.g)*t, tileTop.b + (tileBottom.b-tileTop.b)*t, 1}
			}},
		{thickLine(handleStroke, handle), fixed(amber)},
		{func(x, y float64) bool { return frameDistance(x, y) <= 0 }, fixed(glass)},
		{func(x, y float64) bool { return math.Abs(frameDistance(x, y)) <= frameStroke/2 }, fixed(white)},
		{thickLine(flapStroke, flap), fixed(white)},
	}
}

func u8(v float64) uint8 { return uint8(math.Round(math.Max(0, math.Min(1, v)) * 255)) }

// render draws the icon at size x size pixels.
func render(size int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	ls := layers()
	scale := drawing / float64(size)
	for py := 0; py < size; py++ {
		for px := 0; px < size; px++ {
			var sr, sg, sb, sa float64 // sum of the premultiplied samples
			for iy := 0; iy < samples; iy++ {
				for ix := 0; ix < samples; ix++ {
					x := (float64(px) + (float64(ix)+0.5)/samples) * scale
					y := (float64(py) + (float64(iy)+0.5)/samples) * scale
					var r, g, b, a float64
					for _, l := range ls {
						if !l.hit(x, y) {
							continue
						}
						c := l.color(y)
						r = c.r*c.a + r*(1-c.a) // source over
						g = c.g*c.a + g*(1-c.a)
						b = c.b*c.a + b*(1-c.a)
						a = c.a + a*(1-c.a)
					}
					sr, sg, sb, sa = sr+r, sg+g, sb+b, sa+a
				}
			}
			n := float64(samples * samples)
			sr, sg, sb, sa = sr/n, sg/n, sb/n, sa/n
			if sa > 0 {
				img.SetNRGBA(px, py, color.NRGBA{R: u8(sr / sa), G: u8(sg / sa), B: u8(sb / sa), A: u8(sa)})
			}
		}
	}
	return img
}

func encodePNG(img image.Image) ([]byte, error) {
	var b bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(&b, img); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// ---- the resource ----

const (
	rtIcon      = 3
	rtGroupIcon = 14
	langEnUS    = 0x0409
)

type resource struct {
	kind, id uint16
	data     []byte
}

// iconResources makes one RT_ICON per image and the RT_GROUP_ICON that lists them.
func iconResources(pngs map[int][]byte) []resource {
	var rs []resource
	var group bytes.Buffer
	le := func(v any) { _ = binary.Write(&group, binary.LittleEndian, v) }
	le(uint16(0))
	le(uint16(1)) // type: icon
	le(uint16(len(sizes)))
	for i, s := range sizes {
		id := uint16(i + 1)
		rs = append(rs, resource{rtIcon, id, pngs[s]})
		if s < 1 || s > 256 {
			panic(fmt.Sprintf("an icon image cannot be %d pixels wide: it is 1 to 256", s))
		}
		dim := byte(s) // 0 means 256
		if s == 256 {
			dim = 0
		}
		group.Write([]byte{dim, dim, 0, 0}) // width, height, colours, reserved
		le(uint16(1))                       // planes
		le(uint16(32))                      // bits per pixel
		le(uint32(len(pngs[s])))
		le(id)
	}
	return append(rs, resource{rtGroupIcon, 1, group.Bytes()})
}

// resourceSection lays out the resource tree (type, id, language) and the data. It returns the section and the
// places in it that hold the address of a data block: the object file gets a relocation for each.
func resourceSection(in []resource) (sec []byte, fixups []uint32) {
	rs := append([]resource(nil), in...) // the slice of the caller stays as it was
	sort.SliceStable(rs, func(i, j int) bool {
		if rs[i].kind != rs[j].kind {
			return rs[i].kind < rs[j].kind
		}
		return rs[i].id < rs[j].id
	})
	for i := 1; i < len(rs); i++ {
		if rs[i].kind == rs[i-1].kind && rs[i].id == rs[i-1].id {
			panic(fmt.Sprintf("resource %d/%d is there twice", rs[i].kind, rs[i].id))
		}
	}
	var kinds []uint16
	perKind := map[uint16][]int{}
	for i, r := range rs {
		if len(perKind[r.kind]) == 0 {
			kinds = append(kinds, r.kind)
		}
		perKind[r.kind] = append(perKind[r.kind], i)
	}

	const dirHeader, dirEntry, idDirSize, dataEntry = 16, 8, 16 + 8, 16
	off := dirHeader + dirEntry*len(kinds) // after the root directory
	kindDir := map[uint16]int{}
	for _, k := range kinds {
		kindDir[k] = off
		off += dirHeader + dirEntry*len(perKind[k])
	}
	idDir := make([]int, len(rs))
	for i := range rs {
		idDir[i] = off
		off += idDirSize
	}
	entryAt := make([]int, len(rs))
	for i := range rs {
		entryAt[i] = off
		off += dataEntry
	}
	blobAt := make([]int, len(rs))
	for i, r := range rs {
		blobAt[i] = off
		off += (len(r.data) + 3) &^ 3
	}
	if off >= 0x80000000 { // the top bit of an offset in the tree says "a directory"
		panic("the resources are too large for one section")
	}

	sec = make([]byte, off)
	put32 := func(at int, v uint32) { binary.LittleEndian.PutUint32(sec[at:], v) }
	put16 := func(at int, v uint16) { binary.LittleEndian.PutUint16(sec[at:], v) }
	const subdir = 0x80000000
	directory := func(at, ids int) { put16(at+14, uint16(ids)) } // NumberOfIdEntries; the rest of the header stays 0

	directory(0, len(kinds))
	for n, k := range kinds {
		at := dirHeader + dirEntry*n
		put32(at, uint32(k))
		put32(at+4, subdir|uint32(kindDir[k]))
		directory(kindDir[k], len(perKind[k]))
		for m, i := range perKind[k] {
			e := kindDir[k] + dirHeader + dirEntry*m
			put32(e, uint32(rs[i].id))
			put32(e+4, subdir|uint32(idDir[i]))
		}
	}
	for i, r := range rs {
		directory(idDir[i], 1)
		put32(idDir[i]+dirHeader, langEnUS)
		put32(idDir[i]+dirHeader+4, uint32(entryAt[i]))
		// the data entry: where the data is (an address relative to the image, which the linker completes: until
		// then the offset in this section), its size, code page, reserved
		put32(entryAt[i], uint32(blobAt[i]))
		put32(entryAt[i]+4, uint32(len(r.data)))
		copy(sec[blobAt[i]:], r.data)
		fixups = append(fixups, uint32(entryAt[i]))
	}
	return sec, fixups
}

// coffObject wraps the resource section into a COFF object file for 64 bit Windows: one section, one relocation per
// data block (type ADDR32NB: an address relative to the image), and the symbol of the section the relocations refer to.
func coffObject(rs []resource) []byte {
	sec, fixups := resourceSection(rs)
	const (
		fileHeader  = 20
		sectHeader  = 40
		relocSize   = 10
		machineAMD  = 0x8664
		relAddr32NB = 3
		classStatic = 3
		initData    = 0x00000040
		align4      = 0x00300000
		memRead     = 0x40000000
	)
	if len(fixups) > 0xfffe {
		panic("too many relocations for the 16 bit count of a section header")
	}
	secStart := fileHeader + sectHeader
	relocStart := secStart + len(sec)
	symStart := relocStart + relocSize*len(fixups)

	var b bytes.Buffer
	le := func(v any) { _ = binary.Write(&b, binary.LittleEndian, v) }
	name := func(s string) { var n [8]byte; copy(n[:], s); b.Write(n[:]) }

	// file header
	le(uint16(machineAMD))
	le(uint16(1))        // sections
	le(uint32(0))        // time stamp
	le(uint32(symStart)) // where the symbols are
	le(uint32(2))        // symbols: the section symbol and its auxiliary record
	le(uint16(0))        // no optional header
	le(uint16(0))        // characteristics
	// section header
	name(".rsrc")
	le(uint32(0)) // virtual size
	le(uint32(0)) // virtual address
	le(uint32(len(sec)))
	le(uint32(secStart))
	if len(fixups) == 0 {
		le(uint32(0)) // no relocations, no pointer to them
	} else {
		le(uint32(relocStart))
	}
	le(uint32(0)) // line numbers
	le(uint16(len(fixups)))
	le(uint16(0))
	le(uint32(initData | align4 | memRead))
	b.Write(sec)
	// relocations: all refer to symbol 0, the section itself; the value in the field is added
	for _, at := range fixups {
		le(at)
		le(uint32(0))
		le(uint16(relAddr32NB))
	}
	// symbol table: the section symbol and its auxiliary record
	name(".rsrc")
	le(uint32(0))
	le(int16(1)) // section number
	le(uint16(0))
	b.WriteByte(classStatic)
	b.WriteByte(1) // auxiliary records
	le(uint32(len(sec)))
	le(uint16(len(fixups)))
	le(uint16(0))
	le(uint32(0))
	le(uint16(0))
	b.Write([]byte{0, 0, 0, 0}) // selection and 3 unused bytes
	// string table: only its size (no long names)
	le(uint32(4))
	return b.Bytes()
}

// build draws the images and returns the resource object and the PNG of each size.
func build() (obj []byte, pngs map[int][]byte, err error) {
	pngs = map[int][]byte{}
	for _, s := range sizes {
		if pngs[s], err = encodePNG(render(s)); err != nil {
			return nil, nil, err
		}
	}
	return coffObject(iconResources(pngs)), pngs, nil
}

func main() {
	out := flag.String("o", filepath.Join("cmd", "maillens", "icon_windows_amd64.syso"), "the resource object to write")
	dir := flag.String("png", "", "also write icon-<size>.png into this folder")
	flag.Parse()

	obj, pngs, err := build()
	if err != nil {
		fmt.Fprintln(os.Stderr, "genicon:", err)
		os.Exit(1)
	}
	if err := os.WriteFile(*out, obj, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "genicon:", err)
		os.Exit(1)
	}
	fmt.Printf("%s: %d bytes, %d images (%v)\n", *out, len(obj), len(sizes), sizes)
	if *dir != "" {
		if err := os.MkdirAll(*dir, 0o755); err != nil {
			fmt.Fprintln(os.Stderr, "genicon:", err)
			os.Exit(1)
		}
		for _, s := range sizes {
			if err := os.WriteFile(filepath.Join(*dir, fmt.Sprintf("icon-%d.png", s)), pngs[s], 0o644); err != nil {
				fmt.Fprintln(os.Stderr, "genicon:", err)
				os.Exit(1)
			}
		}
	}
}
