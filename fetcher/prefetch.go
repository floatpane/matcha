package fetcher

import (
	"errors"
	"fmt"
	"strings"

	"github.com/emersion/go-imap/v2"
	"github.com/floatpane/matcha/config"
)

// maxPrefetchSize is how many bytes an email may take to show if it is to be
// downloaded before it is opened. The connection can be a metered or a slow
// one, on which the email the user opens meanwhile has to come through as well.
const maxPrefetchSize = 256 << 10

// ErrNotPrefetched is what PrefetchEmailBody returns for an email that has to
// wait until it is opened.
var ErrNotPrefetched = errors.New("email is only downloaded when it is opened")

// PrefetchEmailBody is FetchFolderEmailBody for an email that nobody has opened
// yet. It leaves out large ones, and signed and encrypted ones: decrypting can
// ask for a PIN or a touch of the key, and looking up the key of a signer tells
// their domain that the email was read.
func PrefetchEmailBody(account *config.Account, folder string, uid uint32) (body, mimeType string, atts []Attachment, err error) {
	if hasBackendProvider(account) {
		return "", "", nil, ErrNotPrefetched
	}
	defer func() {
		if r := recover(); r != nil {
			body, err = "", fmt.Errorf("could not parse message %d: %v", uid, r)
		}
	}()
	return fetchEmailBodyFromMailbox(account, folder, uid, true)
}

// canPrefetch decides by the structure of an email, before any part of it is
// downloaded.
func canPrefetch(structure imap.BodyStructure) bool {
	ok, size := true, uint64(0)
	structure.Walk(func(_ []int, part imap.BodyStructure) bool {
		mimeType := part.MediaType()
		if mimeType == "multipart/signed" || mimeType == "multipart/encrypted" ||
			strings.Contains(mimeType, "pgp") || strings.Contains(mimeType, "pkcs7") {
			ok = false
		}
		single, isSingle := part.(*imap.BodyStructureSinglePart)
		if !isSingle {
			return ok
		}
		if hasCryptoFileName(single.Params) ||
			single.Disposition() != nil && hasCryptoFileName(single.Disposition().Params) ||
			mimeType == "application/octet-stream" && single.Filename() == "" {
			ok = false
		}
		// Other parts are attachments, which opening an email does not download.
		switch strings.ToLower(single.Type) {
		case "text", "image", "message":
			size += uint64(single.Size)
		}
		return ok
	})
	return ok && size <= maxPrefetchSize
}

func hasCryptoFileName(params map[string]string) bool {
	for _, value := range params {
		value = strings.ToLower(value)
		if strings.Contains(value, ".asc") || strings.Contains(value, ".p7") {
			return true
		}
	}
	return false
}
