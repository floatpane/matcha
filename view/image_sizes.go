package view

import (
	"bytes"

	"github.com/floatpane/matcha/clib"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

// declaredSize is the display size, in CSS pixels, an email gives an
// image with its width and height attributes; 0 means not given.
type declaredSize struct{ w, h int }

// declaredImageSizes maps each <img> src in a sanitized body to the size
// the first image with that src declares. Senders often ship icons and
// logos far larger than they display them.
func declaredImageSizes(body []byte) map[string]declaredSize {
	if !bytes.Contains(bytes.ToLower(body), []byte("<img")) {
		return nil
	}
	z := html.NewTokenizer(bytes.NewReader(body))
	sizes := map[string]declaredSize{}
	for {
		switch z.Next() {
		case html.ErrorToken:
			return sizes
		case html.StartTagToken, html.SelfClosingTagToken:
			tok := z.Token()
			if tok.Data != "img" {
				continue
			}
			var src string
			var d declaredSize
			for _, a := range tok.Attr {
				switch a.Key {
				case "src":
					src = strings.TrimSpace(a.Val)
				case "width":
					d.w = cssPixels(a.Val)
				case "height":
					d.h = cssPixels(a.Val)
				}
			}
			if _, seen := sizes[src]; src != "" && !seen && (d.w > 0 || d.h > 0) {
				sizes[src] = d
			}
		}
	}
}

func cssPixels(v string) int {
	n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimSpace(v), "px"))
	if err != nil || n < 1 {
		return 0
	}
	return n
}

// boundsFor narrows b so an image is shown no larger than its declared
// size: the terminal's pixels stand in for CSS pixels.
func (d declaredSize) boundsFor(b ImageBounds) ImageBounds {
	b = b.resolve()
	cellW, cellH := cellPixelSize()
	if d.w > 0 {
		b.MaxCols = max(1, min(b.MaxCols, (d.w+cellW-1)/cellW))
	}
	if d.h > 0 {
		b.MaxRows = max(1, min(b.MaxRows, (d.h+cellH-1)/cellH))
	}
	return b
}

// isTrackingPixel reports whether the declared size is that of an open
// tracking pixel: an image of at most 2×2 pixels, invisible by design.
func (d declaredSize) isTrackingPixel() bool {
	small := func(v int) bool { return v > 0 && v <= 2 }
	return (small(d.w) && (d.h == 0 || small(d.h))) || (small(d.h) && d.w == 0)
}

// dropTrackingPixels removes images declared as tracking pixels, so they
// are never downloaded (which tells the sender the mail was opened) and
// never counted as images that failed to load.
func dropTrackingPixels(elements []clib.HTMLElement, sizes map[string]declaredSize) []clib.HTMLElement {
	if len(sizes) == 0 {
		return elements
	}
	kept := elements[:0:0]
	for _, e := range elements {
		if e.Type == clib.HElemImage {
			if d, ok := sizes[strings.TrimSpace(e.Attr1)]; ok && d.isTrackingPixel() {
				continue
			}
		}
		kept = append(kept, e)
	}
	return kept
}
