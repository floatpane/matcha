package view

import "testing"

func TestSixelWithRaster(t *testing.T) {
	cases := map[string]string{
		"\x1bPq#0;2;0;0;0-\x1b\\":         "\x1bP7;1;0q\"1;1;40;20#0;2;0;0;0-\x1b\\",
		"\x1bPq\"1;1;40;20#0-\x1b\\":      "\x1bP7;1;0q\"1;1;40;20#0-\x1b\\",
		"\x1bP0;1;0q\"1;1;40;20#0-\x1b\\": "\x1bP0;1;0q\"1;1;40;20#0-\x1b\\",
	}
	for in, want := range cases {
		if got := sixelWithRaster(in, 40, 20); got != want {
			t.Errorf("sixelWithRaster(%q) = %q, want %q", in, got, want)
		}
	}
}
