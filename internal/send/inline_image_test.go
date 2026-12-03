package send

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Inline images from Markdown are raw bytes. The sender encodes them once;
// storing them base64-encoded first produced a double-encoded attachment.
func TestExtractInlineImagesStoresRawBytes(t *testing.T) {
	raw := []byte{0x89, 'P', 'N', 'G', 0, 1, 2, 3}
	img := filepath.Join(t.TempDir(), "pic.png")
	if err := os.WriteFile(img, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	body, images := ExtractInlineImages("![pic](" + img + ")")
	if !strings.Contains(body, "cid:") || len(images) != 1 {
		t.Fatalf("body %q images %#v", body, images)
	}
	for cid, got := range images {
		if string(got) != string(raw) {
			t.Fatalf("image %q stored encoded: %s", cid, base64.StdEncoding.EncodeToString(got))
		}
	}
}
