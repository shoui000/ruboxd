// Package photos validates an uploaded image and turns it into the JPEG files
// that are stored: a photo of at most 1600 px and a 400 px thumbnail
// (docs/SPEC.md §6).
package photos

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	_ "image/png" // accepted upload format
	"io"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // accepted upload format
)

// Limits from SPEC §6.
const (
	MaxBytes  = 8 << 20    // per uploaded file
	MaxPixels = 40_000_000 // width × height, checked before decoding
	MaxSide   = 1600       // longer side of the stored photo
	ThumbSide = 400        // longer side of the thumbnail
	Quality   = 82         // JPEG quality of both files
)

// Errors the upload handler shows to the user (in Portuguese, in the web layer).
var (
	ErrTooLarge  = errors.New("file is larger than 8 MB")
	ErrTooBig    = errors.New("image has more than 40 megapixels")
	ErrFormat    = errors.New("only JPEG, PNG and WebP are accepted")
	ErrCorrupted = errors.New("image could not be read")
)

// accepted lists the formats image.DecodeConfig may report. Other decoders
// registered elsewhere in the program (e.g. GIF) are refused.
var accepted = map[string]bool{"jpeg": true, "png": true, "webp": true}

// Result is a processed upload.
type Result struct {
	Photo         []byte // JPEG, longer side at most MaxSide
	Thumb         []byte // JPEG, longer side at most ThumbSide
	Width, Height int    // of Photo
}

// Process reads an upload of at most MaxBytes and re-encodes it. Re-encoding
// drops EXIF (and its GPS position) and anything else embedded in the file;
// the EXIF orientation of a JPEG is applied to the pixels first.
// The size is checked with DecodeConfig before the pixels are decoded, so a
// small file claiming a huge image never allocates its pixels.
func Process(r io.Reader) (Result, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxBytes+1))
	if err != nil {
		return Result{}, fmt.Errorf("read upload: %w", err)
	}
	if len(data) > MaxBytes {
		return Result{}, ErrTooLarge
	}

	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if errors.Is(err, image.ErrFormat) {
		return Result{}, ErrFormat
	}
	if err != nil {
		return Result{}, fmt.Errorf("%w: %v", ErrCorrupted, err)
	}
	if !accepted[format] {
		return Result{}, ErrFormat
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return Result{}, ErrCorrupted
	}
	if int64(cfg.Width)*int64(cfg.Height) > MaxPixels {
		return Result{}, ErrTooBig
	}

	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return Result{}, fmt.Errorf("%w: %v", ErrCorrupted, err)
	}

	// Turning after scaling is cheaper (at most 1600 px) and gives the same pixels.
	o := 1
	if format == "jpeg" {
		o = exifOrientation(data)
	}
	photo := orient(fit(img, MaxSide), o)
	thumb := fit(photo, ThumbSide)
	var res Result
	if res.Photo, err = encode(photo); err != nil {
		return Result{}, err
	}
	if res.Thumb, err = encode(thumb); err != nil {
		return Result{}, err
	}
	b := photo.Bounds()
	res.Width, res.Height = b.Dx(), b.Dy()
	return res, nil
}

// fit scales img down so its longer side is at most side (never up), onto a
// white background: JPEG has no transparency, and transparent PNG pixels
// would otherwise turn black.
func fit(img image.Image, side int) *image.RGBA {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w > side || h > side {
		if w >= h {
			w, h = side, max(1, h*side/b.Dx())
		} else {
			w, h = max(1, w*side/b.Dy()), side
		}
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, b, draw.Over, nil)
	return dst
}

func encode(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: Quality}); err != nil {
		return nil, fmt.Errorf("encode jpeg: %w", err)
	}
	return buf.Bytes(), nil
}
