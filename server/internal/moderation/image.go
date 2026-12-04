package moderation

import (
	"bytes"
	"image"
	"image/jpeg"
	"io"

	"github.com/gen2brain/webp"
	"golang.org/x/image/draw"
)

// PreparePhoto turns a stored WebP (already re-encoded without metadata) into a
// JPEG whose longest side is at most maxSide, for the model. It re-encodes from
// pixels, so nothing but the picture leaves the server.
func PreparePhoto(r io.Reader, maxSide int) ([]byte, error) {
	img, err := webp.Decode(r)
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	if long := max(b.Dx(), b.Dy()); long > maxSide {
		w, h := b.Dx()*maxSide/long, b.Dy()*maxSide/long
		dst := image.NewRGBA(image.Rect(0, 0, max(w, 1), max(h, 1)))
		draw.CatmullRom.Scale(dst, dst.Bounds(), img, b, draw.Over, nil)
		img = dst
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: 80}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
