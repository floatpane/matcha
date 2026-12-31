package view

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"testing"
)

// Kitty stretches an image to fill the cells it is placed in, so the
// payload must be exactly as large as that cell box or a small icon,
// rounded up to whole cells, comes out oblong.
func TestKittyImagesFillTheirCellBoxExactly(t *testing.T) {
	cellPixelOverride.w, cellPixelOverride.h = 10, 22
	t.Cleanup(func() { cellPixelOverride.w, cellPixelOverride.h = 0, 0 })
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewNRGBA(image.Rect(0, 0, 68, 68))); err != nil {
		t.Fatal(err)
	}
	payload := base64.StdEncoding.EncodeToString(b.Bytes())
	for _, proto := range []ImageProtocol{ImageProtocolKitty, ImageProtocolKittyPlaceholder} {
		p, err := prepareImage(payload, proto, ImageBounds{MaxCols: 4, MaxRows: 40})
		if err != nil {
			t.Fatal(err)
		}
		if p.pixelW != p.cols*10 || p.pixelH != p.rows*22 {
			t.Errorf("%v: %dx%d px for %dx%d cells; kitty would stretch it", proto, p.pixelW, p.pixelH, p.cols, p.rows)
		}
	}
}
