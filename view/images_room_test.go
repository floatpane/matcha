package view

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"image"
	"image/png"
	"reflect"
	"slices"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// blankPNG returns a w×h PNG, its pixels in the decoded-image cache so that
// preparing it starts no sandboxed decoder.
func blankPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if w > maxDecodedSide || h > maxDecodedSide {
		w, h = fitWithin(w, h, maxDecodedSide, maxDecodedSide)
		img = scaleImage(img, w, h)
	}
	decodedImages.Add(sha256.Sum256(buf.Bytes()), img)
	return buf.Bytes()
}

// TestRoomForImagesFitsThem: a render that decodes no embedded image lays the
// body out as the one that draws them does, so nothing moves when they come,
// and once they are drawn, renders at any size have the right room for them.
func TestRoomForImagesFitsThem(t *testing.T) {
	style := lipgloss.NewStyle()
	sizes := [][2]int{{80, 32}, {1, 1}, {1600, 40}, {30, 900}, {1200, 1000}, {3000, 90}}
	bounds := []ImageBounds{{MaxCols: 60, MaxRows: 12}, {MaxCols: 17, MaxRows: 40}, {MaxCols: 300, MaxRows: 90}}
	body := "<p>top</p>"
	for i := range sizes {
		body += fmt.Sprintf(`<img src="cid:%d" alt="picture %d"><p>text %d</p>`, i, i, i)
	}
	for name, terminal := range map[string]struct {
		env      map[string]string
		protocol ImageProtocol
	}{
		"kitty":     {map[string]string{"TERM": "xterm-kitty"}, ImageProtocolKitty},
		"sixel":     {map[string]string{"TERM": "foot"}, ImageProtocolSixel},
		"iterm2":    {map[string]string{"TERM": "xterm-256color", "TERM_PROGRAM": "iTerm.app"}, ImageProtocolITerm2},
		"halfblock": {map[string]string{"TERM_PROGRAM": "warp"}, ImageProtocolHalfBlock},
		"tmux":      {map[string]string{"GHOSTTY_RESOURCES_DIR": "/g"}, ImageProtocolKittyPlaceholder},
	} {
		t.Run(name, func(t *testing.T) {
			useImageTerminal(t, terminal.env)
			if name == "tmux" {
				useTmux(t, "xterm-ghostty|on\n", nil)
			}
			if got := ActiveImageProtocol(); got != terminal.protocol {
				t.Fatalf("the terminal shows images with %v", got)
			}
			inline := make([]InlineImage, len(sizes))
			for i, size := range sizes {
				inline[i] = InlineImage{CID: fmt.Sprint(i), Data: blankPNG(t, size[0], size[1])}
			}
			render := func(bounds ImageBounds, drawn *RenderedBody) (*RenderedBody, []string, []ImagePlacement) {
				t.Helper()
				rendered, err := RenderBody(body, BodyMIMETypeHTML, inline, style, style, style, RenderOptions{Bounds: bounds, Drawn: drawn})
				if err != nil {
					t.Fatal(err)
				}
				text, placements := rendered.Finalize(rendered.Text)
				return rendered, strings.Split(ansi.Strip(text), "\n"), placements
			}
			// layout is the lines of the body's own text.
			layout := func(lines []string) []string {
				rows := []string{fmt.Sprint(len(lines), " lines")}
				for i, line := range lines {
					if strings.Contains(line, "text ") {
						rows = append(rows, fmt.Sprint(i, line))
					}
				}
				return rows
			}

			drawn, _, _ := render(bounds[0], nil)
			for i, at := range bounds {
				waiting, room, placements := render(at, &RenderedBody{})
				if !waiting.ImagesMissing || len(placements) != 0 {
					t.Fatalf("a render without decoding has %d images and is complete: %v", len(placements), !waiting.ImagesMissing)
				}
				notes := slices.DeleteFunc(slices.Clone(room), func(line string) bool { return !strings.Contains(line, "[Image: pic") })
				if len(notes) != 1 || ansi.StringWidth(notes[0]) > at.MaxCols {
					t.Errorf("at %+v the notes on the images are %q, want one on the large image", at, notes)
				}
				_, want, placements := render(at, nil)
				if !slices.Equal(layout(room), layout(want)) {
					t.Errorf("at %+v the images move the text from\n%v\nto\n%v", at, layout(room), layout(want))
				}
				again, got, drawnAgain := render(at, drawn)
				if !slices.Equal(layout(got), layout(want)) {
					t.Errorf("at %+v the room leaves the text at\n%v\nthe images at\n%v", at, layout(got), layout(want))
				}
				if again.ImagesMissing != (i > 0) {
					t.Errorf("at %+v images are missing: %v", at, again.ImagesMissing)
				}
				if i == 0 && (!slices.Equal(got, want) || !reflect.DeepEqual(drawnAgain, placements)) {
					t.Error("the images of the earlier render were not drawn again")
				}
			}
		})
	}
}

// TestImagesThatCannotBeDrawn: a damaged image and one in a format the decoder
// does not read end up as their labels, and no later render finds them missing.
func TestImagesThatCannotBeDrawn(t *testing.T) {
	useImageTerminal(t, map[string]string{"TERM": "xterm-kitty"})
	style := lipgloss.NewStyle()
	inline := []InlineImage{{CID: "damaged", Data: blankPNG(t, 200, 100)[:60]}, {CID: "webp", Data: mustBase64(t, onePixelWebP)}}
	body := `<img src="cid:damaged" alt="one"><img src="cid:webp" alt="two"><img src="cid:absent" alt="three">`
	render := func(drawn *RenderedBody) *RenderedBody {
		t.Helper()
		rendered, err := RenderBody(body, BodyMIMETypeHTML, inline, style, style, style, RenderOptions{Drawn: drawn})
		if err != nil {
			t.Fatal(err)
		}
		return rendered
	}
	waiting := render(&RenderedBody{})
	if !waiting.ImagesMissing || len(waiting.images) != 1 {
		t.Errorf("images missing: %v, room for %d; want it for the damaged one", waiting.ImagesMissing, len(waiting.images))
	}
	drawn := render(nil)
	for _, rendered := range []*RenderedBody{drawn, render(drawn)} {
		if rendered.ImagesMissing || rendered.HasImages() {
			t.Errorf("images missing: %v, room left: %v", rendered.ImagesMissing, rendered.HasImages())
		}
		for _, label := range []string{"[Image: one, cid:damaged]", "[Image: two, cid:webp]", "[Image: three, cid:absent]"} {
			if text := ansi.Strip(rendered.Text); !strings.Contains(text, label) {
				t.Errorf("no label %q in\n%s", label, text)
			}
		}
	}
}
