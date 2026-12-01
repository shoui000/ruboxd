package photos

import (
	"encoding/binary"
	"image"
)

// Phone cameras often store the pixels sideways and record the right
// rotation in the EXIF Orientation tag. Process drops EXIF when it re-encodes,
// so the rotation is applied to the pixels first (issue #50).

// exifOrientation returns the EXIF Orientation (1 to 8) of a JPEG, or 1 when
// there is none or the data is malformed. It reads only what it needs and
// never trusts an offset without checking it.
func exifOrientation(jpg []byte) int {
	if len(jpg) < 4 || jpg[0] != 0xFF || jpg[1] != 0xD8 {
		return 1
	}
	i := 2
	for i+4 <= len(jpg) {
		if jpg[i] != 0xFF {
			return 1
		}
		marker := jpg[i+1]
		switch {
		case marker == 0xFF: // fill byte
			i++
			continue
		case marker == 0x01 || (marker >= 0xD0 && marker <= 0xD7): // no length
			i += 2
			continue
		case marker == 0xDA || marker == 0xD9: // image data starts: no more metadata
			return 1
		}
		n := int(binary.BigEndian.Uint16(jpg[i+2:]))
		if n < 2 || i+2+n > len(jpg) {
			return 1
		}
		seg := jpg[i+4 : i+2+n]
		if marker == 0xE1 && len(seg) >= 6 && string(seg[:6]) == "Exif\x00\x00" {
			return tiffOrientation(seg[6:])
		}
		i += 2 + n
	}
	return 1
}

// tiffOrientation reads tag 0x0112 from the first IFD of a TIFF block.
func tiffOrientation(b []byte) int {
	if len(b) < 8 {
		return 1
	}
	var bo binary.ByteOrder
	switch string(b[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return 1
	}
	if bo.Uint16(b[2:]) != 42 {
		return 1
	}
	off := bo.Uint32(b[4:])
	if off > uint32(len(b))-2 {
		return 1
	}
	count := int(bo.Uint16(b[off:]))
	entries := b[off+2:]
	for e := 0; e < count && (e+1)*12 <= len(entries); e++ {
		ent := entries[e*12 : (e+1)*12]
		if bo.Uint16(ent) != 0x0112 {
			continue
		}
		// SHORT (type 3), one value, stored in the first 2 bytes of the value field.
		if bo.Uint16(ent[2:]) != 3 || bo.Uint32(ent[4:]) != 1 {
			return 1
		}
		if o := int(bo.Uint16(ent[8:])); o >= 1 && o <= 8 {
			return o
		}
		return 1
	}
	return 1
}

// orient returns src turned so it displays upright for EXIF orientation o.
// Orientations 5 to 8 swap width and height.
func orient(src *image.RGBA, o int) *image.RGBA {
	if o < 2 || o > 8 {
		return src
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dw, dh := w, h
	if o >= 5 {
		dw, dh = h, w
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := range dh {
		for x := range dw {
			var sx, sy int
			switch o {
			case 2: // mirrored
				sx, sy = w-1-x, y
			case 3: // upside down
				sx, sy = w-1-x, h-1-y
			case 4: // mirrored upside down
				sx, sy = x, h-1-y
			case 5: // mirrored, turned 90° counterclockwise
				sx, sy = y, x
			case 6: // needs 90° clockwise
				sx, sy = y, h-1-x
			case 7: // mirrored, turned 90° clockwise
				sx, sy = w-1-y, h-1-x
			case 8: // needs 90° counterclockwise
				sx, sy = w-1-y, x
			}
			si := src.PixOffset(b.Min.X+sx, b.Min.Y+sy)
			di := dst.PixOffset(x, y)
			copy(dst.Pix[di:di+4], src.Pix[si:si+4])
		}
	}
	return dst
}
