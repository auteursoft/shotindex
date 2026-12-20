package pigo

import (
	"image"
	_ "image/jpeg"
	"os"
	"testing"
)

func TestDetectSample(t *testing.T) {
	f, err := os.Open("testdata/sample.jpg")
	if err != nil {
		t.Skip("sample image not present")
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	b := img.Bounds()
	pix := make([]uint8, b.Dx()*b.Dy())
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			r, g, bl, _ := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			pix[y*b.Dx()+x] = uint8((299*r + 587*g + 114*bl) / 1000 >> 8)
		}
	}
	d, err := New()
	if err != nil {
		t.Fatal(err)
	}
	dets := Cluster(d.Run(Params{Pixels: pix, Rows: b.Dy(), Cols: b.Dx(), MinSize: 20, MaxSize: b.Dy(), ShiftFactor: 0.1, ScaleFactor: 1.1}), 0.2)
	strong := 0
	for _, det := range dets {
		if det.Q >= 5 {
			strong++
		}
	}
	t.Logf("image %dx%d: %d clusters, %d strong", b.Dx(), b.Dy(), len(dets), strong)
	if strong < 1 {
		t.Errorf("expected at least one confident face in the sample image")
	}
}
