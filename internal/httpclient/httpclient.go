// Package httpclient centralizes HTTP timeout defaults so the rest of the
// codebase doesn't sprinkle magic numbers across packages.
package httpclient

import (
	"fmt"
	"net/http"
	"time"
)

// Named timeouts. Each constant documents the call site it covers so
// future contributors don't have to grep for callers.
const (
	// PluginCallTimeout bounds Lua-driven plugin HTTP calls (plugin/http.go).
	PluginCallTimeout = 10 * time.Second
	// RegistryFetchTimeout bounds plugin registry / plugin file fetches (plugins/embed.go).
	RegistryFetchTimeout = 10 * time.Second
	// RemoteImageTimeout bounds how long a remote image download
	// (view/remote_images.go) may go without progress: waiting for the
	// response headers, or between reads of the body. Downloads that keep
	// going are not cut off, so several sharing a slow link still finish.
	RemoteImageTimeout = 5 * time.Second
	// InstallTimeout bounds CLI install downloads (cli/install.go).
	InstallTimeout = 30 * time.Second
	// UpdateCheckTimeout bounds version checks and asset downloads from main (main.go).
	UpdateCheckTimeout = 30 * time.Second
	// SMTPDialTimeout bounds SMTP TCP + TLS handshake and plain TCP dial
	// used by sender/sender.go.
	SMTPDialTimeout = 30 * time.Second
	// SMTPSessionTimeout bounds a whole SMTP conversation (EHLO through QUIT)
	// after dialing in sender/sender.go, plus a second per 16 KiB of message
	// so large attachments still upload on slow links; a server that stalls
	// cannot hang a send forever.
	SMTPSessionTimeout = 5 * time.Minute
	// MailActionTimeout bounds a mail action (delete, archive, move, mark
	// read), including the wait for the actions of the account before it. It
	// ends before the app gives up on the daemon's reply (5 minutes), so that
	// an action reported as failed is not carried out later.
	MailActionTimeout = 4*time.Minute + 30*time.Second
	// IMAPSearchTimeout bounds server-side IMAP search queries from main (main.go).
	IMAPSearchTimeout = 60 * time.Second
	// WKDLookupTimeout bounds Web Key Directory lookups for PGP public keys (pgp/wkd.go).
	WKDLookupTimeout = 10 * time.Second
)

// New returns an http.Client preconfigured with the given timeout.
func New(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout}
}

// NewWithRedirectCap returns an http.Client with the given timeout and a
// hard cap on the number of redirects it will follow before giving up.
// Used by the main update / asset download client to avoid infinite chains.
func NewWithRedirectCap(timeout time.Duration, maxRedirects int) *http.Client {
	return &http.Client{
		Timeout: timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return fmt.Errorf("stopped after %d redirects", maxRedirects)
			}
			return nil
		},
	}
}
