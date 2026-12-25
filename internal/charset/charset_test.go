package charset

import "testing"

func TestDecode(t *testing.T) {
	for _, tt := range []struct{ charset, text, want string }{
		{"utf-8", "café", "café"},
		{"utf8", "café", "café"},
		{"iso-8859-1", "It\x92s 20 \x80", "It’s 20 €"},
		{"cp1252", "It\x92s 20 \x80", "It’s 20 €"},
		{"windows-1251", "\xcf\xf0\xe8\xe2\xe5\xf2", "Привет"},
		{"KOI8-R", "\xf0\xd2\xc9\xd7\xc5\xd4", "Привет"},
		{"gb2312", "\xc4\xe3\xba\xc3", "你好"},
		{"cp936", "\xc4\xe3\xba\xc3", "你好"},
		{"hz-gb-2312", "~{Dc:C~}", "你好"},
		{"big5", "\xa4\xa4\xa4\xe5", "中文"},
		{"ks_c_5601-1987", "\xbe\xc8\xb3\xe7", "안녕"},
		{"iso-2022-jp", "\x1b$B$3$s$K$A$O\x1b(B", "こんにちは"},
		{"x-sjis", "\x82\xb1\x82\xf1", "こん"},
		{"cp932", "\x82\xb1\x82\xf1", "こん"},
		{"cp949", "\xbe\xc8\xb3\xe7", "안녕"},
		{"cp950", "\xa4\xa4\xa4\xe5", "中文"},
		{"utf-16", "h\x00i\x00", "hi"},
		{"utf-16", "\xfe\xff\x00h\x00i", "hi"},

		{"", "café", "café"},
		{"", "caf\xe9", "café"},
		{"us-ascii", "‘café’", "‘café’"},
		{"us-ascii", "caf\xe9", "café"},
		{"ANSI_X3.4-1968", "‘café’", "‘café’"},
		{"x-unknown", "‘café’", "‘café’"},
		{"x-unknown", "caf\xe9", "café"},
		{"iso-2022-kr", "plain text", "plain text"},

		// One broken character must not garble the others.
		{"utf-8", "café caf\xc3", "café caf\ufffd"},
	} {
		if got := Decode([]byte(tt.text), tt.charset); got != tt.want {
			t.Errorf("Decode(%q, %q) = %q, want %q", tt.text, tt.charset, got, tt.want)
		}
	}
}

func TestDecodeHeader(t *testing.T) {
	for value, want := range map[string]string{
		"plain":                             "plain",
		"café":                              "café",
		"caf\xe9":                           "café",
		"=?utf-8?Q?caf=C3=A9?=":             "café",
		"=?utf8?Q?caf=C3=A9?=":              "café",
		"=?cp1252?Q?It=92s?=":               "It’s",
		"Re: =?gb2312?B?xOO6ww==?=":         "Re: 你好",
		"=?ks_c_5601-1987?B?vsiz5w==?= now": "안녕 now",
		"=?x-unknown?Q?caf=E9?=":            "café",
		"=?x-unknown?Q?caf=C3=A9?=":         "café",
	} {
		if got := DecodeHeader(value); got != want {
			t.Errorf("DecodeHeader(%q) = %q, want %q", value, got, want)
		}
	}
}

func TestParseAddressList(t *testing.T) {
	for value, want := range map[string]string{
		"=?gb2312?B?xOO6ww==?= <a@example.com>":  "你好",
		"=?x-unknown?Q?caf=E9?= <a@example.com>": "café",
		"\"Caf\xe9\" <a@example.com>":            "Café",
		"a@example.com":                          "",
	} {
		addrs, err := ParseAddressList(value + ", b@example.com")
		if err != nil || len(addrs) != 2 || addrs[0].Name != want || addrs[0].Address != "a@example.com" {
			t.Errorf("ParseAddressList(%q) = %v, %v; want %s <a@example.com>", value, addrs, err, want)
		}
	}
}
