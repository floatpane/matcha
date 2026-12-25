// Package charset turns the text of a mail into UTF-8, whatever charset it is
// written in.
package charset

import (
	"io"
	"mime"
	"net/mail"
	"strings"
	"unicode/utf8"

	"github.com/emersion/go-message"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/htmlindex"
	"golang.org/x/text/encoding/ianaindex"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/traditionalchinese"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
)

// go-message would also convert text attachments, which have to be saved as
// they were sent, and fails on a charset it does not know. With a reader that
// changes nothing it does neither, and its text still has to go through Decode.
func init() {
	message.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
}

// WordDecoder decodes the encoded words of a header with Decode.
var WordDecoder = &mime.WordDecoder{CharsetReader: func(name string, r io.Reader) (io.Reader, error) {
	text, err := io.ReadAll(r)
	return strings.NewReader(Decode(text, name)), err
}}

// Decode converts text in the named charset to UTF-8. Text in an unknown
// charset, in us-ascii or without a charset is read as UTF-8 if it is valid
// UTF-8, else as windows-1252.
func Decode(text []byte, name string) string {
	enc := lookup(name)
	if enc == nil {
		if utf8.Valid(text) {
			return string(text)
		}
		enc = charmap.Windows1252
	}
	// The HTML index reads utf-16 as little-endian; a byte order mark knows better.
	decoded, _, err := transform.Bytes(unicode.BOMOverride(enc.NewDecoder()), text)
	if err != nil {
		return string(text)
	}
	return string(decoded)
}

// lookup returns the encoding of a charset, or nil if it is us-ascii or
// unknown. The HTML index comes first: it knows the names and mislabelings
// found in real mail, such as iso-8859-1 for windows-1252.
func lookup(name string) encoding.Encoding {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "us-ascii", "ascii", "ansi_x3.4-1968":
		return nil
	// In neither index, but sent by mail software such as Python's email package.
	case "cp932":
		return japanese.ShiftJIS
	case "cp949", "uhc":
		return korean.EUCKR
	case "cp950":
		return traditionalchinese.Big5
	}
	// The HTML index maps charsets it considers unsafe to Replacement, which
	// drops the whole text.
	if enc, err := htmlindex.Get(name); err == nil && enc != encoding.Replacement {
		return enc
	}
	enc, _ := ianaindex.IANA.Encoding(name)
	return enc
}

// DecodeHeader decodes a header value such as a subject.
func DecodeHeader(value string) string {
	decoded, err := WordDecoder.DecodeHeader(Decode([]byte(value), ""))
	if err != nil {
		return value
	}
	return decoded
}

// ParseAddressList parses a header value such as a list of recipients.
func ParseAddressList(value string) ([]*mail.Address, error) {
	parser := mail.AddressParser{WordDecoder: WordDecoder}
	return parser.ParseList(Decode([]byte(value), ""))
}
