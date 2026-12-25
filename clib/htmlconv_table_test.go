//go:build cgo

package clib

import "testing"

func TestDataTableImagesFollowTheTable(t *testing.T) {
	els, _ := HTMLToElements(`<table><tr><th>Item</th><th>Price</th></tr>` +
		`<tr><td>R1</td><td>$1</td></tr>` +
		`<tr><td><img src="https://x/b.png" alt="Blue">R2</td><td>$2</td></tr></table><p>after</p>`)
	if len(els) < 2 || els[0].Type != HElemTable || els[1].Type != HElemImage {
		t.Fatalf("want table then image, got %+v", els)
	}
	if want := "Item\tPrice\nR1\t$1\n[Blue] R2\t$2"; els[0].Text != want {
		t.Errorf("table text = %q, want %q", els[0].Text, want)
	}
	if els[0].Attr1 != "1" {
		t.Errorf("header rows = %s, want 1", els[0].Attr1)
	}
	if els[1].Attr1 != "https://x/b.png" {
		t.Errorf("image src = %q", els[1].Attr1)
	}
}

func TestDataTableHeaderRows(t *testing.T) {
	els, _ := HTMLToElements(`<table><thead><tr><th>A</th></tr><tr><th>B</th></tr></thead>` +
		`<tbody><tr><td>1</td></tr><tr><td>2</td></tr></tbody></table>`)
	if len(els) != 1 || els[0].Attr1 != "2" {
		t.Fatalf("want 2 header rows, got %+v", els)
	}
}
