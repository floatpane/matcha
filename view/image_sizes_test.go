package view

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
)

func TestImagesHonourDeclaredSize(t *testing.T) {
	t.Setenv("TERM", "xterm-kitty")
	t.Setenv("KITTY_WINDOW_ID", "1")
	cellPixelOverride.w, cellPixelOverride.h = 10, 20
	t.Cleanup(func() { cellPixelOverride.w, cellPixelOverride.h = 0, 0 })

	uri := func(w, h int) string {
		var b bytes.Buffer
		if err := png.Encode(&b, image.NewNRGBA(image.Rect(0, 0, w, h))); err != nil {
			t.Fatal(err)
		}
		return "data:image/png;base64," + base64.StdEncoding.EncodeToString(b.Bytes())
	}
	body := `<p>a</p><img src="` + uri(200, 200) + `" width="24" height="24" alt="attr">` +
		`<p>b</p><img src="` + uri(201, 201) + `" style="width:32px;height:32px;display:block" alt="css">` +
		`<p>c</p><img src="` + uri(400, 100) + `" width="100%" alt="full">`
	r, err := RenderBody(body, BodyMIMETypeHTML, nil, lipgloss.NewStyle(), lipgloss.NewStyle(), lipgloss.NewStyle(),
		RenderOptions{Bounds: ImageBounds{MaxCols: 80, MaxRows: 40}})
	if err != nil {
		t.Fatal(err)
	}
	_, pl := r.Finalize(r.Text)
	if len(pl) != 3 {
		t.Fatalf("got %d placements", len(pl))
	}
	want := [][2]int{{3, 2}, {4, 2}, {40, 5}} // cols, rows
	for i, p := range pl {
		if p.Cols != want[i][0] || p.Rows != want[i][1] {
			t.Errorf("image %d: %dx%d cells, want %dx%d", i, p.Cols, p.Rows, want[i][0], want[i][1])
		}
	}
}

func TestTrackingPixelsAreNotRequested(t *testing.T) {
	body := `<p>hi</p><img src="https://img.example.com/logo.png" width="34" alt="logo">` +
		`<img src="https://track.example.com/open?id=1" width="1" height="1" style="width:1px!important;height:1px!important" alt="">` +
		`<img src="https://track.example.com/open?id=2" height="1" alt="">`
	r, err := RenderBody(body, BodyMIMETypeHTML, nil, lipgloss.NewStyle(), lipgloss.NewStyle(), lipgloss.NewStyle(),
		RenderOptions{DisableImages: true})
	if err != nil {
		t.Fatal(err)
	}
	if r.RemoteImages != 1 {
		t.Errorf("RemoteImages = %d, want 1 (tracking pixels excluded)", r.RemoteImages)
	}
	if strings.Contains(r.Text, "track.example.com") {
		t.Errorf("tracking pixel shown: %q", r.Text)
	}
}
