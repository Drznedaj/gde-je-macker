package photos

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
)

// chunks lists the RIFF chunk FourCCs of a WebP file.
func chunks(d []byte) []string {
	var out []string
	for i := 12; i+8 <= len(d); {
		n := int(binary.LittleEndian.Uint32(d[i+4:]))
		out = append(out, string(d[i:i+4]))
		i += 8 + n + n%2
	}
	return out
}

func TestNoMetadataChunks(t *testing.T) {
	res, err := Process(bytes.NewReader(jpegWithEXIF(t, photoLike(640, 480, 1), 6)))
	if err != nil {
		t.Fatal(err)
	}
	cs := chunks(res.WebP)
	if len(cs) == 0 {
		t.Fatal("no chunks parsed")
	}
	for _, c := range cs {
		switch c {
		case "EXIF", "XMP ", "ICCP":
			t.Fatalf("output has %q chunk (chunks %v)", c, cs)
		}
	}
}

// photoLike makes a deterministic image with gradients, a blob and sensor noise.
func photoLike(w, h int, seed uint32) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	s := seed*2654435761 + 1
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			s = s*1664525 + 1013904223
			n := int(s>>24)%17 - 8
			fx, fy := float64(x)/float64(w), float64(y)/float64(h)
			dx, dy := fx-0.5, fy-0.5
			blob := 0.0
			if dx*dx+dy*dy < 0.06 {
				blob = 60
			}
			c := func(v float64) uint8 { return uint8(max(0, min(255, int(v)+n))) }
			img.SetRGBA(x, y, color.RGBA{c(40 + 160*fx + blob), c(60 + 140*fy), c(200 - 120*fx*fy + blob/2), 255})
		}
	}
	return img
}

func BenchmarkProcess(b *testing.B) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, photoLike(1920, 1440, 7), &jpeg.Options{Quality: 90}); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := Process(bytes.NewReader(buf.Bytes())); err != nil {
			b.Fatal(err)
		}
	}
}
