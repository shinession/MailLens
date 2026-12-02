package main

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
)

const (
	fileHeaderSize = 20
	sectHeaderSize = 40
	relocSize      = 10
	symbolSize     = 18
	subdir         = 0x80000000
)

func allZero(b []byte) bool {
	for _, v := range b {
		if v != 0 {
			return false
		}
	}
	return true
}

// openObject reads a COFF object with the standard library and returns it with the data of its resource section.
func openObject(t *testing.T, obj []byte) (*pe.File, []byte) {
	t.Helper()
	f, err := pe.NewFile(bytes.NewReader(obj))
	if err != nil {
		t.Fatalf("not a COFF file: %v", err)
	}
	if len(f.Sections) != 1 || f.Sections[0].Name != ".rsrc" {
		t.Fatalf("want one section, .rsrc: got %d sections", len(f.Sections))
	}
	data, err := f.Sections[0].Data()
	if err != nil {
		t.Fatal(err)
	}
	return f, data
}

// found is one resource read back from the tree.
type found struct {
	kind, id uint32
	entry    uint32 // where its data entry is in the section
	addr     uint32 // the field OffsetToData of that entry: in an object, an offset in the section
	data     []byte
}

// walk reads the resource tree of a section (type, id and language directories, then the data entries) and fails on
// what a program that reads resources would trip over: ids that do not rise, an id that is a name, a header that is not
// empty, a language other than the one that was asked for, a code page or reserved field that is not 0, data that is
// not aligned to 4 bytes or overlaps other data.
func walk(t *testing.T, sec []byte) []found {
	t.Helper()
	slice := func(at, n uint32) []byte {
		if uint64(at)+uint64(n) > uint64(len(sec)) {
			t.Fatalf("%d bytes at %d are outside the section of %d", n, at, len(sec))
		}
		return sec[at : at+n]
	}
	u32 := func(at uint32) uint32 { return binary.LittleEndian.Uint32(slice(at, 4)) }
	dir := func(at uint32) (ids, targets []uint32) {
		h := slice(at, 16)
		if !allZero(h[:12]) {
			t.Fatalf("directory at %d: the first 12 bytes of the header must be 0: % x", at, h[:12])
		}
		if binary.LittleEndian.Uint16(h[12:]) != 0 {
			t.Fatalf("directory at %d has named entries", at)
		}
		n := uint32(binary.LittleEndian.Uint16(h[14:]))
		prev := int64(-1)
		for i := uint32(0); i < n; i++ {
			id := u32(at + 16 + 8*i)
			if id&subdir != 0 || int64(id) <= prev {
				t.Fatalf("directory at %d: the ids must rise and not be names, got %d after %d", at, id, prev)
			}
			prev = int64(id)
			ids = append(ids, id)
			targets = append(targets, u32(at+16+8*i+4))
		}
		return ids, targets
	}

	var out []found
	kinds, kt := dir(0)
	for i, kind := range kinds {
		if kt[i]&subdir == 0 {
			t.Fatalf("type %d does not lead to a directory", kind)
		}
		ids, it := dir(kt[i] &^ subdir)
		for j, id := range ids {
			if it[j]&subdir == 0 {
				t.Fatalf("resource %d/%d does not lead to a directory", kind, id)
			}
			langs, lt := dir(it[j] &^ subdir)
			if len(langs) != 1 || langs[0] != langEnUS || lt[0]&subdir != 0 {
				t.Fatalf("resource %d/%d: want the one language %#x leading to a data entry, got %v", kind, id, langEnUS, langs)
			}
			entry := lt[0]
			addr, size := u32(entry), u32(entry+4)
			if u32(entry+8) != 0 || u32(entry+12) != 0 {
				t.Fatalf("resource %d/%d: code page and reserved of the data entry must be 0", kind, id)
			}
			if addr%4 != 0 {
				t.Fatalf("resource %d/%d: the data is at %d, not aligned to 4 bytes", kind, id, addr)
			}
			out = append(out, found{kind, id, entry, addr, slice(addr, size)})
		}
	}
	byAddr := append([]found(nil), out...)
	sort.Slice(byAddr, func(i, j int) bool { return byAddr[i].addr < byAddr[j].addr })
	for i := 1; i < len(byAddr); i++ {
		if byAddr[i].addr < byAddr[i-1].addr+uint32(len(byAddr[i-1].data)) {
			t.Fatalf("the data of resource %d/%d overlaps the data of %d/%d", byAddr[i].kind, byAddr[i].id, byAddr[i-1].kind, byAddr[i-1].id)
		}
	}
	return out
}

// checkObject checks a whole COFF object file: file header, section header, section symbol and its auxiliary
// record, string table, the resource tree, and that there is one relocation on the OffsetToData field of each data
// entry. It returns the resources.
func checkObject(t *testing.T, obj []byte) []found {
	t.Helper()
	f, sec := openObject(t, obj)
	blocks := walk(t, sec)
	if len(sec)%4 != 0 {
		t.Errorf("the section has %d bytes, not a multiple of 4", len(sec))
	}

	symStart := fileHeaderSize + sectHeaderSize + len(sec) + relocSize*len(blocks)
	h := f.FileHeader
	if h.Machine != pe.IMAGE_FILE_MACHINE_AMD64 || h.NumberOfSections != 1 || h.TimeDateStamp != 0 ||
		h.SizeOfOptionalHeader != 0 || h.Characteristics != 0 || h.NumberOfSymbols != 2 || int(h.PointerToSymbolTable) != symStart {
		t.Errorf("file header %+v (the symbols should be at %d)", h, symStart)
	}

	s := f.Sections[0]
	sh := s.SectionHeader
	if sh.VirtualSize != 0 || sh.VirtualAddress != 0 || int(sh.Size) != len(sec) || sh.Offset != fileHeaderSize+sectHeaderSize ||
		int(sh.PointerToRelocations) != fileHeaderSize+sectHeaderSize+len(sec) || int(sh.NumberOfRelocations) != len(blocks) ||
		sh.PointerToLineNumbers != 0 || sh.NumberOfLineNumbers != 0 || sh.Characteristics != 0x40300040 {
		t.Errorf("section header %+v", sh)
	}

	if len(f.COFFSymbols) != 2 {
		t.Fatalf("%d symbol records, want the section symbol and its auxiliary record", len(f.COFFSymbols))
	}
	sym := f.COFFSymbols[0]
	if string(bytes.TrimRight(sym.Name[:], string([]byte{0}))) != ".rsrc" || sym.Value != 0 || sym.SectionNumber != 1 ||
		sym.Type != 0 || sym.StorageClass != 3 || sym.NumberOfAuxSymbols != 1 {
		t.Errorf("section symbol %+v", sym)
	}
	aux := obj[symStart+symbolSize : symStart+2*symbolSize]
	if int(binary.LittleEndian.Uint32(aux[0:])) != len(sec) || int(binary.LittleEndian.Uint16(aux[4:])) != len(blocks) || !allZero(aux[6:]) {
		t.Errorf("auxiliary record % x", aux)
	}
	if len(obj) != symStart+2*symbolSize+4 || binary.LittleEndian.Uint32(obj[symStart+2*symbolSize:]) != 4 {
		t.Errorf("string table: the file has %d bytes, the symbols end at %d, and the table must be just its size, 4", len(obj), symStart+2*symbolSize)
	}

	var at, want []int
	for _, r := range s.Relocs {
		if r.Type != 3 || r.SymbolTableIndex != 0 { // IMAGE_REL_AMD64_ADDR32NB against the section symbol
			t.Errorf("relocation %+v", r)
		}
		at = append(at, int(r.VirtualAddress))
	}
	for _, b := range blocks {
		want = append(want, int(b.entry))
	}
	sort.Ints(at)
	sort.Ints(want)
	if !reflect.DeepEqual(at, want) {
		t.Errorf("the relocations are at %v, the data entries at %v", at, want)
	}
	return blocks
}

func TestRenderDrawsTheTileAndTheLoupe(t *testing.T) {
	img := render(128)
	at := func(x, y int) color.NRGBA { return img.NRGBAAt(x, y) }
	if c := at(1, 1); c.A != 0 {
		t.Errorf("the corner is outside the rounded tile and must be transparent: %v", c)
	}
	if c := at(64, 108); c.A != 255 || c.B <= c.R {
		t.Errorf("the tile is opaque and blue: %v", c)
	}
	if c := at(16, 53); c.R < 250 || c.G < 250 || c.B < 250 {
		t.Errorf("the outline of the envelope is white: %v", c)
	}
	if c := at(54, 63); c.R < 250 || c.G < 250 || c.B < 250 {
		t.Errorf("the tip of the flap is white: %v", c)
	}
	if c := at(28, 36); c.A != 255 || c.R < 90 || c.R > 200 {
		t.Errorf("the glass inside the outline is the tile lightened a little: %v", c)
	}
	if c := at(100, 88); c.R < 240 || c.G < 180 || c.G > 215 || c.B > 90 {
		t.Errorf("the handle is amber: %v", c)
	}
}

func TestSmallImagesKeepTheirParts(t *testing.T) {
	img := render(16)
	var amberPixels, whitePixels int
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			c := img.NRGBAAt(x, y)
			switch {
			case c.A == 255 && c.R > 220 && c.G > 160 && c.B < 140:
				amberPixels++
			case c.A == 255 && c.R > 235 && c.G > 235 && c.B > 235:
				whitePixels++
			}
		}
	}
	if amberPixels < 4 || whitePixels < 12 {
		t.Errorf("at 16 pixels the handle and the outline must still be there: %d amber, %d white", amberPixels, whitePixels)
	}
}

func TestSegmentOfNoLengthIsAPoint(t *testing.T) {
	if d := segment(3, 4, 0, 0, 0, 0); d != 5 {
		t.Errorf("distance to a point: %v, want 5", d)
	}
}

func TestObjectIsAValidCOFFWithOneRelocationPerBlock(t *testing.T) {
	obj, _, err := build()
	if err != nil {
		t.Fatal(err)
	}
	blocks := checkObject(t, obj)
	if len(blocks) != len(sizes)+1 {
		t.Fatalf("%d resources, want %d icons and 1 group", len(blocks), len(sizes))
	}
}

func TestGroupListsEveryImageAndThePNGsHaveTheirSize(t *testing.T) {
	obj, _, err := build()
	if err != nil {
		t.Fatal(err)
	}
	icons := map[uint32][]byte{}
	var group []byte
	groups := 0
	for _, r := range checkObject(t, obj) {
		switch r.kind {
		case rtIcon:
			icons[r.id] = r.data
		case rtGroupIcon:
			groups++
			group = r.data
			if r.id != 1 {
				t.Errorf("the icon group has the id %d, want 1", r.id)
			}
		default:
			t.Errorf("unexpected resource type %d", r.kind)
		}
	}
	if groups != 1 || len(group) < 6 {
		t.Fatalf("want exactly one icon group, got %d", groups)
	}
	if binary.LittleEndian.Uint16(group[0:]) != 0 || binary.LittleEndian.Uint16(group[2:]) != 1 {
		t.Error("the group header must say: reserved 0, type 1 (icon)")
	}
	count := int(binary.LittleEndian.Uint16(group[4:]))
	if count != len(sizes) || len(group) != 6+14*count {
		t.Fatalf("the group lists %d images in %d bytes, want %d images", count, len(group), len(sizes))
	}
	seen := map[uint32]bool{}
	for i := 0; i < count; i++ {
		e := group[6+14*i:]
		w, h := int(e[0]), int(e[1])
		if w == 0 {
			w = 256
		}
		if h == 0 {
			h = 256
		}
		planes, bits := binary.LittleEndian.Uint16(e[4:]), binary.LittleEndian.Uint16(e[6:])
		if e[2] != 0 || e[3] != 0 || planes != 1 || bits != 32 {
			t.Errorf("entry %d: colours %d, reserved %d, planes %d, bits per pixel %d; want 0, 0, 1, 32", i, e[2], e[3], planes, bits)
		}
		id := uint32(binary.LittleEndian.Uint16(e[12:]))
		blob, ok := icons[id]
		if !ok || id == 0 || seen[id] {
			t.Fatalf("entry %d points at icon %d, which does not exist, is 0 or is listed twice", i, id)
		}
		seen[id] = true
		if int(binary.LittleEndian.Uint32(e[8:])) != len(blob) {
			t.Errorf("entry %d: size in the group %d, size of the data %d", i, binary.LittleEndian.Uint32(e[8:]), len(blob))
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(blob))
		if err != nil {
			t.Fatalf("icon %d is not a PNG: %v", id, err)
		}
		if cfg.Width != w || cfg.Height != h || w != sizes[i] || h != sizes[i] {
			t.Errorf("icon %d: the group says %dx%d, the PNG is %dx%d, the size list says %d", id, w, h, cfg.Width, cfg.Height, sizes[i])
		}
	}
	if len(seen) != len(icons) {
		t.Errorf("%d icon images, but the group lists %d", len(icons), len(seen))
	}
}

func TestResourceSectionSortsItsInputAndRefusesDuplicates(t *testing.T) {
	rs := []resource{{rtIcon, 3, []byte{3}}, {rtGroupIcon, 1, []byte{9, 9}}, {rtIcon, 1, []byte{1}}, {rtIcon, 2, []byte{2, 2, 2, 2, 2}}}
	before := append([]resource(nil), rs...)
	sec, fixups := resourceSection(rs)
	if !reflect.DeepEqual(rs, before) {
		t.Error("the slice of the caller was reordered")
	}
	if len(fixups) != 4 {
		t.Errorf("%d places for relocations, want 4", len(fixups))
	}
	blocks := walk(t, sec) // fails when the ids are not in order or the data is not aligned
	var order []uint32
	for _, b := range blocks {
		order = append(order, b.kind<<8|b.id)
	}
	if want := []uint32{rtIcon<<8 | 1, rtIcon<<8 | 2, rtIcon<<8 | 3, rtGroupIcon<<8 | 1}; !reflect.DeepEqual(order, want) {
		t.Errorf("order in the tree %v, want %v", order, want)
	}
	for _, b := range blocks {
		if len(b.data) == 0 || b.data[0] != byte(b.id) && b.kind == rtIcon {
			t.Errorf("resource %d/%d holds the wrong data %v", b.kind, b.id, b.data)
		}
	}

	defer func() {
		if recover() == nil {
			t.Error("a resource that is there twice must be refused")
		}
	}()
	resourceSection([]resource{{rtIcon, 1, nil}, {rtIcon, 1, nil}})
}

// TestCommittedObjectIsCurrent keeps the drawing here and the .syso that was committed in step: whoever changes the
// drawing has to run the program again. The committed file gets the same structural check as a new one; its icons are
// compared as images (the PNG bytes may differ between versions of Go), everything else byte for byte.
func TestCommittedObjectIsCurrent(t *testing.T) {
	committed, err := os.ReadFile(filepath.Join("..", "..", "cmd", "maillens", "icon_windows_amd64.syso"))
	if err != nil {
		t.Fatalf("%v (create it with: go run ./scripts/genicon)", err)
	}
	fresh, _, err := build()
	if err != nil {
		t.Fatal(err)
	}
	have, want := checkObject(t, committed), checkObject(t, fresh)
	if len(have) != len(want) {
		t.Fatalf("the committed object holds %d resources, the drawing makes %d: run go run ./scripts/genicon", len(have), len(want))
	}
	for i := range want {
		if have[i].kind != want[i].kind || have[i].id != want[i].id {
			t.Fatalf("resource %d differs in type or id: run go run ./scripts/genicon", i)
		}
		if want[i].kind != rtIcon {
			if !bytes.Equal(have[i].data, want[i].data) {
				t.Errorf("resource %d/%d of the committed object differs: run go run ./scripts/genicon", want[i].kind, want[i].id)
			}
			continue
		}
		x, err1 := png.Decode(bytes.NewReader(have[i].data))
		y, err2 := png.Decode(bytes.NewReader(want[i].data))
		if err1 != nil || err2 != nil {
			t.Fatalf("PNG of icon %d: %v, %v", want[i].id, err1, err2)
		}
		if !similar(x, y) {
			t.Errorf("icon %d of the committed object differs from the drawing: run go run ./scripts/genicon", want[i].id)
		}
	}
}

// similar compares two images; one step in a colour channel is allowed (floating point may round differently).
func similar(a, b image.Image) bool {
	if a.Bounds() != b.Bounds() {
		return false
	}
	diff := func(p, q uint32) bool {
		if p > q {
			p, q = q, p
		}
		return q-p > 257 // 1/255 of a 16 bit channel
	}
	for y := a.Bounds().Min.Y; y < a.Bounds().Max.Y; y++ {
		for x := a.Bounds().Min.X; x < a.Bounds().Max.X; x++ {
			r1, g1, b1, a1 := a.At(x, y).RGBA()
			r2, g2, b2, a2 := b.At(x, y).RGBA()
			if diff(r1, r2) || diff(g1, g2) || diff(b1, b2) || diff(a1, a2) {
				return false
			}
		}
	}
	return true
}
