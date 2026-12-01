package photos

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"testing"
)

var (
	red  = color.RGBA{220, 30, 30, 255}
	blue = color.RGBA{30, 30, 220, 255}
)

// marked returns a w×h blue image whose top-left quadrant is red, so every
// orientation moves the red corner somewhere else.
func marked(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), image.NewUniform(blue), image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(0, 0, w/2, h/2), image.NewUniform(red), image.Point{}, draw.Src)
	return img
}

// redCorner says which corner of img is red: "TL", "TR", "BL" or "BR".
func redCorner(t *testing.T, img image.Image) string {
	t.Helper()
	b := img.Bounds()
	isRed := func(x, y int) bool {
		r, _, bl, _ := img.At(x, y).RGBA()
		return r > bl
	}
	corners := map[string][2]int{
		"TL": {b.Min.X + 2, b.Min.Y + 2}, "TR": {b.Max.X - 3, b.Min.Y + 2},
		"BL": {b.Min.X + 2, b.Max.Y - 3}, "BR": {b.Max.X - 3, b.Max.Y - 3},
	}
	found := ""
	for name, p := range corners {
		if isRed(p[0], p[1]) {
			if found != "" {
				t.Fatalf("both %s and %s are red", found, name)
			}
			found = name
		}
	}
	return found
}

func TestOrient(t *testing.T) {
	tests := []struct {
		o      int
		corner string
		w, h   int
	}{
		{1, "TL", 40, 20},
		{2, "TR", 40, 20}, // mirrored
		{3, "BR", 40, 20}, // upside down
		{4, "BL", 40, 20}, // mirrored upside down
		{5, "TL", 20, 40}, // transposed
		{6, "TR", 20, 40}, // turned 90° clockwise
		{7, "BR", 20, 40}, // transverse
		{8, "BL", 20, 40}, // turned 90° counterclockwise
		{0, "TL", 40, 20}, // invalid values keep the image
		{9, "TL", 40, 20},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprint(tt.o), func(t *testing.T) {
			got := orient(marked(40, 20), tt.o)
			if b := got.Bounds(); b.Dx() != tt.w || b.Dy() != tt.h {
				t.Errorf("size = %v, want %d×%d", b.Size(), tt.w, tt.h)
			}
			if c := redCorner(t, got); c != tt.corner {
				t.Errorf("red corner = %s, want %s", c, tt.corner)
			}
		})
	}
}

// tiff builds a TIFF block whose first IFD has the given entries
// (tag, type, count, value).
func tiff(bo binary.ByteOrder, entries ...[4]uint32) []byte {
	var b bytes.Buffer
	if bo == binary.LittleEndian {
		b.WriteString("II")
	} else {
		b.WriteString("MM")
	}
	_ = binary.Write(&b, bo, uint16(42))
	_ = binary.Write(&b, bo, uint32(8)) // IFD right after the header
	_ = binary.Write(&b, bo, uint16(len(entries)))
	for _, e := range entries {
		_ = binary.Write(&b, bo, uint16(e[0]))
		_ = binary.Write(&b, bo, uint16(e[1]))
		_ = binary.Write(&b, bo, e[2])
		_ = binary.Write(&b, bo, uint16(e[3])) // SHORT value, left-justified
		_ = binary.Write(&b, bo, uint16(0))
	}
	_ = binary.Write(&b, bo, uint32(0)) // no next IFD
	return b.Bytes()
}

// jpegWithAPP1 puts an APP1 segment with payload after the SOI marker.
func jpegWithAPP1(jpg, payload []byte) []byte {
	seg := []byte{0xFF, 0xE1, 0, 0}
	binary.BigEndian.PutUint16(seg[2:], uint16(len(payload)+2))
	out := append([]byte{}, jpg[:2]...)
	out = append(out, seg...)
	out = append(out, payload...)
	return append(out, jpg[2:]...)
}

func exif(tiffBlock []byte) []byte { return append([]byte("Exif\x00\x00"), tiffBlock...) }

func TestExifOrientation(t *testing.T) {
	jpg := encJPEG(t, gradient(8, 8))
	orientation := func(bo binary.ByteOrder, v uint32) []byte {
		return jpegWithAPP1(jpg, exif(tiff(bo, [4]uint32{0x010F, 2, 4, 0}, [4]uint32{0x0112, 3, 1, v})))
	}
	tests := []struct {
		name string
		in   []byte
		want int
	}{
		{"little endian", orientation(binary.LittleEndian, 6), 6},
		{"big endian", orientation(binary.BigEndian, 8), 8},
		{"each value", orientation(binary.BigEndian, 3), 3},
		{"no EXIF", jpg, 1},
		{"value 0 is invalid", orientation(binary.LittleEndian, 0), 1},
		{"value 9 is invalid", orientation(binary.LittleEndian, 9), 1},
		{"wrong type", jpegWithAPP1(jpg, exif(tiff(binary.LittleEndian, [4]uint32{0x0112, 4, 1, 6}))), 1},
		{"wrong count", jpegWithAPP1(jpg, exif(tiff(binary.LittleEndian, [4]uint32{0x0112, 3, 2, 6}))), 1},
		{"no orientation tag", jpegWithAPP1(jpg, exif(tiff(binary.LittleEndian, [4]uint32{0x010F, 2, 4, 0}))), 1},
		{"APP1 that is not EXIF (XMP)", jpegWithAPP1(jpg, []byte("http://ns.adobe.com/xap/1.0/\x00<x/>")), 1},
		{"bad byte order", jpegWithAPP1(jpg, exif([]byte("XX\x00\x2a\x00\x00\x00\x08"))), 1},
		{"bad magic", jpegWithAPP1(jpg, exif([]byte("II\x2b\x00\x08\x00\x00\x00"))), 1},
		{"IFD offset past the end", jpegWithAPP1(jpg, exif([]byte("II\x2a\x00\xff\xff\xff\xff"))), 1},
		{"entry count past the end", jpegWithAPP1(jpg, exif([]byte("II\x2a\x00\x08\x00\x00\x00\xff\xff"))), 1},
		{"short TIFF", jpegWithAPP1(jpg, exif([]byte("II\x2a"))), 1},
		{"segment length past the end", []byte{0xFF, 0xD8, 0xFF, 0xE1, 0xFF, 0xFF, 'E'}, 1},
		{"segment length too small", []byte{0xFF, 0xD8, 0xFF, 0xE1, 0x00, 0x01, 0, 0}, 1},
		{"not a JPEG", []byte("\x89PNG\r\n\x1a\n"), 1},
		{"empty", nil, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := exifOrientation(tt.in); got != tt.want {
				t.Errorf("exifOrientation = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestProcessAppliesOrientation(t *testing.T) {
	// A sideways 400×200 photo whose EXIF says "turn 90° clockwise".
	jpg := encJPEG(t, marked(400, 200))
	for _, bo := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
		in := jpegWithAPP1(jpg, exif(tiff(bo, [4]uint32{0x0112, 3, 1, 6})))
		res, err := Process(bytes.NewReader(in))
		if err != nil {
			t.Fatal(err)
		}
		if res.Width != 200 || res.Height != 400 {
			t.Errorf("%v: size = %d×%d, want 200×400 (upright)", bo, res.Width, res.Height)
		}
		if c := redCorner(t, decodeJPEG(t, res.Photo)); c != "TR" {
			t.Errorf("%v: red corner = %s, want TR", bo, c)
		}
		if b := decodeJPEG(t, res.Thumb).Bounds(); b.Dx() != 200 || b.Dy() != 400 {
			t.Errorf("%v: thumbnail is %v, want upright 200×400", bo, b.Size())
		}
	}
}

// The parser reads untrusted bytes: it must never panic.
func FuzzExifOrientation(f *testing.F) {
	f.Add([]byte{0xFF, 0xD8, 0xFF, 0xE1, 0x00, 0x10, 'E', 'x', 'i', 'f', 0, 0, 'I', 'I', 0x2a, 0, 8, 0, 0, 0})
	f.Add([]byte{0xFF, 0xD8, 0xFF, 0xFF, 0xD0, 0xFF, 0xDA})
	f.Fuzz(func(t *testing.T, b []byte) {
		if o := exifOrientation(b); o < 1 || o > 8 {
			t.Errorf("exifOrientation = %d, want 1..8", o)
		}
	})
}
