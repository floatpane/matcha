package config

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/floatpane/matcha/internal/address"
	"github.com/zalando/go-keyring"
)

const keyringServiceName = "matcha-email-client"

const (
	ProviderGmail  = "gmail"
	ProviderICloud = "icloud"
	ProviderCustom = "custom"
)

// Date format presets use human-readable tokens. Supported tokens:
//
//	YYYY (4-digit year), YY (2-digit year)
//	MM   (month, or minutes when following an hour token + colon)
//	mm   (minutes, explicit)
//	DD   (day)
//	HH   (24-hour), hh (12-hour, zero-padded)
//	SS, ss (seconds)
//	AM, PM (meridiem marker)
const (
	DateFormatISO = "YYYY-MM-DD HH:MM"
	DateFormatUS  = "MM/DD/YYYY hh:MM AM"
	DateFormatEU  = "DD/MM/YYYY HH:MM"
)

// Split pane orientation values for Config.SplitPaneOrientation.
const (
	SplitPaneHorizontal = "horizontal"
	SplitPaneVertical   = "vertical"
)

// MouseEnabled is set at startup from the loaded Config and controls whether
// TUI views request mouse event capture. nil = user has not been asked yet.
var MouseEnabled *bool

var cacheFiles = []string{
	"email_cache.json",
	"contacts.json",
	"drafts.json",
	"folder_cache.json",
}

var cacheDirectories = []string{
	"folder_emails",
	"email_bodies",
	"folder_sync",
}

type SessionCache struct {
	once  sync.Once
	cache tls.ClientSessionCache
}

// Account stores the configuration for a single email account.
type Account struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Email           string `json:"email"`
	Password        string `json:"-"`                // "-" prevents the password from being saved to config.json
	ServiceProvider string `json:"service_provider"` // "gmail", "outlook", "icloud", or "custom"
	// FetchEmail is the single email address for which messages should be fetched.
	// If empty, it will default to `Email` when accounts are added.
	FetchEmail string `json:"fetch_email,omitempty"`
	// SendAsEmail controls the visible From header on outgoing mail.
	// If empty, it defaults to FetchEmail, then Email.
	SendAsEmail string `json:"send_as_email,omitempty"`
	// CatchAll takes every address on the account's domains for the user's:
	// replies come from the one an email was sent to. It also shows the mail
	// of the other accounts in SharesMailbox.
	CatchAll bool `json:"catch_all,omitempty"`

	// SharesMailbox holds the fetch addresses, joined by commas, of the other
	// accounts with the same login, which list their mail themselves. The
	// first of these accounts has ListsRest: it lists what is for none of
	// them. linkMailboxes sets both.
	SharesMailbox string `json:"-"`
	ListsRest     bool   `json:"-"`

	SC *SessionCache `json:"-"` // "-" prevents the SessionCache from being saved to config.json

	// Custom server settings (used when ServiceProvider is "custom")
	IMAPServer string `json:"imap_server,omitempty"`
	IMAPPort   int    `json:"imap_port,omitempty"`
	SMTPServer string `json:"smtp_server,omitempty"`
	SMTPPort   int    `json:"smtp_port,omitempty"`
	Insecure   bool   `json:"insecure,omitempty"`

	// Optional SMTP-specific credentials. When set, these override Email/Password for SMTP auth only.
	// Useful when the SMTP login differs from the IMAP login (e.g. short username vs full email).
	SMTPUsername string `json:"smtp_username,omitempty"`
	SMTPPassword string `json:"-"` // stored in keyring, not JSON

	// S/MIME settings
	SMIMECert          string `json:"smime_cert,omitempty"`            // Path to the public certificate PEM
	SMIMEKey           string `json:"smime_key,omitempty"`             // Path to the private key PEM
	SMIMESignByDefault bool   `json:"smime_sign_by_default,omitempty"` // Whether to enable S/MIME signing by default

	// PGP settings
	PGPPublicKey     string `json:"pgp_public_key,omitempty"`      // Path to public key (.asc or .gpg)
	PGPPrivateKey    string `json:"pgp_private_key,omitempty"`     // Path to private key (.asc or .gpg)
	PGPKeySource     string `json:"pgp_key_source,omitempty"`      // "file" (default) or "yubikey" for hardware key
	PGPPIN           string `json:"-"`                             // YubiKey PIN (stored in keyring, not JSON)
	PGPSignByDefault bool   `json:"pgp_sign_by_default,omitempty"` // Auto-sign outgoing emails

	// OAuth2 settings
	AuthMethod string `json:"auth_method,omitempty"` // "password" (default) or "oauth2"
	// PassCmd is a shell command whose stdout is used as the password (e.g. "pass show email/user").
	// When set, the keyring is bypassed and the command is evaluated by LoadPasswords.
	PassCmd string `json:"pass_cmd,omitempty"`
	// PasswordsPending is set until LoadPasswords has looked up Password,
	// SMTPPassword and PGPPIN: an empty one does not mean that there is none.
	PasswordsPending bool `json:"-"`

	// Multi-protocol settings
	Protocol     string `json:"protocol,omitempty"`      // "imap" (default), "jmap", or "pop3"
	JMAPEndpoint string `json:"jmap_endpoint,omitempty"` // JMAP session URL (for protocol=jmap)
	POP3Server   string `json:"pop3_server,omitempty"`   // POP3 server hostname (for protocol=pop3)
	POP3Port     int    `json:"pop3_port,omitempty"`     // POP3 server port (for protocol=pop3)
	MaildirPath  string `json:"maildir_path,omitempty"`  // Local Maildir root (for protocol=maildir)

	// Per-account signature (overrides global signature)
	Signature string `json:"signature,omitempty"`
}

// MailingList represents a named group of email addresses.
type MailingList struct {
	Name      string   `json:"name"`
	Addresses []string `json:"addresses"`
}

// Config stores the user's email configuration with multiple accounts.
type Config struct {
	Accounts                []Account     `json:"accounts"`
	DisableImages           bool          `json:"disable_images,omitempty"`
	AutoLoadRemoteImages    bool          `json:"auto_load_remote_images,omitempty"` // Load remote images without asking (senders can see reads)
	HideTips                bool          `json:"hide_tips,omitempty"`
	DisableNotifications    bool          `json:"disable_notifications,omitempty"`
	SilentNotifications     bool          `json:"silent_notifications,omitempty"` // Show notifications without a sound
	DisableDaemon           bool          `json:"disable_daemon,omitempty"`
	EnableSplitPane         bool          `json:"enable_split_pane,omitempty"`
	SplitPaneOrientation    string        `json:"split_pane_orientation,omitempty"`
	EnableThreaded          bool          `json:"enable_threaded,omitempty"`
	EnableDetailedDates     bool          `json:"enable_detailed_dates,omitempty"`
	DisableSpellcheck       bool          `json:"disable_spellcheck,omitempty"`
	DisableSpellSuggestions bool          `json:"disable_spell_suggestions,omitempty"`
	Theme                   string        `json:"theme,omitempty"`
	MailingLists            []MailingList `json:"mailing_lists,omitempty"`
	DateFormat              string        `json:"date_format,omitempty"`
	Language                string        `json:"language,omitempty"` // Language code (e.g., "en", "es", "de")
	BodyCacheThresholdMB    int           `json:"body_cache_threshold_mb,omitempty"`
	UndoDelaySeconds        int           `json:"undo_delay_seconds,omitempty"`
	// AutoFetchMinutes is how often mail is fetched while the user is idle.
	// 0 means the default and a negative value never; see GetAutoFetchInterval.
	AutoFetchMinutes int `json:"auto_fetch_minutes,omitempty"`
	// PluginSettings stores user-configurable values for installed plugins,
	// keyed by plugin name then setting key. Values are JSON-native types
	// (bool, float64, string) matching the plugin's declared schema.
	PluginSettings map[string]map[string]any `json:"plugin_settings,omitempty"`

	HasSeenSetupGuide bool `json:"has_seen_setup_guide,omitempty"`
	// MouseEnabled controls whether mouse events are captured. nil means "not asked yet".
	MouseEnabled        *bool `json:"mouse_enabled,omitempty"`
	ShowOriginalOnReply bool  `json:"show_original_on_reply,omitempty"`
	ShowCcBccByDefault  bool  `json:"show_cc_bcc_by_default,omitempty"`
	// SuggestContactsFromAllAccounts offers contacts used with any account in the
	// composer, not only those used with the sending account. Off by default to
	// keep accounts (for example work and personal) separate.
	SuggestContactsFromAllAccounts bool `json:"suggest_contacts_from_all_accounts,omitempty"`

	// onDisk is what the file said about this config when it was last read or
	// written, to tell the changes made here from those made in the file.
	onDisk []byte
}

// GetSplitPaneOrientation returns the configured split pane orientation,
// defaulting to horizontal when unset or invalid.
func (c *Config) GetSplitPaneOrientation() string {
	if c.SplitPaneOrientation == SplitPaneVertical {
		return SplitPaneVertical
	}
	return SplitPaneHorizontal
}

// GetBodyCacheThreshold returns the email body cache threshold in bytes.
// It defaults to 100MB if unset or zero.
func (c *Config) GetBodyCacheThreshold() int {
	if c.BodyCacheThresholdMB <= 0 {
		return 100 * 1024 * 1024
	}
	return c.BodyCacheThresholdMB * 1024 * 1024
}

func (c *Config) GetUndoDelaySeconds() int {
	if c.UndoDelaySeconds <= 0 {
		return 5
	}
	return c.UndoDelaySeconds
}

// GetAutoFetchInterval returns how often mail is fetched while the user is
// idle: every 5 minutes unless set, and 0 when it is turned off.
func (c *Config) GetAutoFetchInterval() time.Duration {
	if c.AutoFetchMinutes == 0 {
		return 5 * time.Minute
	}
	return max(0, time.Duration(c.AutoFetchMinutes)*time.Minute)
}

// GetDateFormat returns the Go time reference layout translated from the
// user's configured human-readable format. Defaults to EU when unset.
func (c *Config) GetDateFormat() string {
	f := c.DateFormat
	if f == "" {
		f = DateFormatEU
	}
	return translateDateFormat(f)
}

// translateDateFormat converts a human-readable format string (e.g.
// "DD/MM/YYYY HH:MM") into a Go reference-time layout usable by
// time.Format. MM is disambiguated by context: when it directly follows
// an hour token plus ":", it maps to minutes; otherwise to month.
func translateDateFormat(f string) string {
	var b strings.Builder
	i := 0
	for i < len(f) {
		rest := f[i:]
		switch {
		case strings.HasPrefix(rest, "YYYY"):
			b.WriteString("2006")
			i += 4
		case strings.HasPrefix(rest, "YY"):
			b.WriteString("06")
			i += 2
		case strings.HasPrefix(rest, "DD"):
			b.WriteString("02")
			i += 2
		case strings.HasPrefix(rest, "HH"):
			b.WriteString("15")
			i += 2
		case strings.HasPrefix(rest, "hh"):
			b.WriteString("03")
			i += 2
		case strings.HasPrefix(rest, "mm"):
			b.WriteString("04")
			i += 2
		case strings.HasPrefix(rest, "SS"), strings.HasPrefix(rest, "ss"):
			b.WriteString("05")
			i += 2
		case strings.HasPrefix(rest, "MM"):
			cur := b.String()
			if strings.HasSuffix(cur, "15:") || strings.HasSuffix(cur, "03:") {
				b.WriteString("04")
			} else {
				b.WriteString("01")
			}
			i += 2
		case strings.HasPrefix(rest, "AM"), strings.HasPrefix(rest, "PM"):
			b.WriteString("PM")
			i += 2
		default:
			b.WriteByte(f[i])
			i++
		}
	}
	return b.String()
}

// GetIMAPServer returns the IMAP server address for the account.
func (a *Account) GetIMAPServer() string {
	switch a.ServiceProvider {
	case ProviderGmail:
		return "imap.gmail.com"
	case "outlook":
		return "outlook.office365.com"
	case ProviderICloud:
		return "imap.mail.me.com"
	case ProviderCustom:
		return a.IMAPServer
	default:
		return ""
	}
}

// GetIMAPPort returns the IMAP port for the account.
func (a *Account) GetIMAPPort() int {
	switch a.ServiceProvider {
	case ProviderGmail, "outlook", "icloud":
		return 993
	case ProviderCustom:
		if a.IMAPPort != 0 {
			return a.IMAPPort
		}
		return 993 // Default IMAP SSL port
	default:
		return 993
	}
}

// GetSMTPServer returns the SMTP server address for the account.
func (a *Account) GetSMTPServer() string {
	switch a.ServiceProvider {
	case ProviderGmail:
		return "smtp.gmail.com"
	case "outlook":
		return "smtp.office365.com"
	case ProviderICloud:
		return "smtp.mail.me.com"
	default: // custom, or no provider at all as for POP3 accounts
		return a.SMTPServer
	}
}

func (a *Account) GetClientSessionCache() tls.ClientSessionCache {
	a.SC.once.Do(func() {
		a.SC.cache = tls.NewLRUClientSessionCache(64)
	})

	return a.SC.cache
}

// GetSMTPPort returns the SMTP port for the account.
func (a *Account) GetSMTPPort() int {
	switch a.ServiceProvider {
	case ProviderGmail, "outlook", "icloud":
		return 587
	default:
		if a.SMTPPort != 0 {
			return a.SMTPPort
		}
		return 587 // Default SMTP TLS port
	}
}

// GetSMTPUsername returns the SMTP login username, falling back to Email when not set.
func (a *Account) GetSMTPUsername() string {
	if a.SMTPUsername != "" {
		return a.SMTPUsername
	}
	return a.Email
}

// GetSMTPPassword returns the SMTP password, falling back to Password when not set.
func (a *Account) GetSMTPPassword() string {
	if a.SMTPPassword != "" {
		return a.SMTPPassword
	}
	return a.Password
}

// IsIMAP reports whether the account uses IMAP, the default protocol.
func (a *Account) IsIMAP() bool {
	return a.Protocol == "" || a.Protocol == "imap"
}

// GetFetchEmail returns the configured fetch identity, falling back to Email.
func (a *Account) GetFetchEmail() string {
	if a.FetchEmail != "" {
		return a.FetchEmail
	}
	return a.Email
}

// GetSendAsEmail returns the visible sender address for outgoing mail.
func (a *Account) GetSendAsEmail() string {
	if a.SendAsEmail != "" {
		return a.SendAsEmail
	}
	return a.GetFetchEmail()
}

// FormatFromHeader returns the display-ready From header value.
func (a *Account) FormatFromHeader() string {
	sendAs := a.GetSendAsEmail()
	if strings.Contains(sendAs, "<") && strings.Contains(sendAs, ">") {
		return address.Quote(sendAs)
	}
	if a.Name != "" && sendAs != "" {
		return address.Quote(fmt.Sprintf("%s <%s>", a.Name, sendAs))
	}
	return sendAs
}

// GetPOP3Server returns the POP3 server address for the account.
func (a *Account) GetPOP3Server() string {
	if a.POP3Server != "" {
		return a.POP3Server
	}
	return ""
}

// GetPOP3Port returns the POP3 port for the account.
func (a *Account) GetPOP3Port() int {
	if a.POP3Port != 0 {
		return a.POP3Port
	}
	return 995 // Default POP3 SSL port
}

// ResolvePassword returns the account password, re-resolving it on demand when
// the value cached at config-load time is empty.
//
// Resolution at load time can fail for reasons that are temporary or
// process-specific: a pass_cmd whose gpg-agent is not reachable yet (common for
// the auto-started daemon, which has no controlling terminal), or a Secret
// Service keyring that was not up when Matcha launched. Without a retry, a
// single failed lookup leaves Password empty for the whole process lifetime and
// every login fails with a server-side error such as Gmail's
// "NO Empty username or password".
//
// Returns "" for OAuth2 accounts (they authenticate via XOAUTH2) and when no
// source yields a password.
func (a *Account) ResolvePassword() string {
	if a == nil {
		return ""
	}
	if a.Password != "" {
		return a.Password
	}
	if a.IsOAuth2() {
		return ""
	}

	if a.PassCmd != "" {
		pwd, err := resolvePassCmd(a.PassCmd)
		if err != nil {
			log.Printf("matcha: pass_cmd for %s failed: %v", a.Email, err)
			return ""
		}
		return pwd
	}

	pwd, err := keyring.Get(keyringServiceName, a.Email)
	if err != nil {
		log.Printf("matcha: keyring lookup for %s failed: %v", a.Email, err)
		return ""
	}
	return pwd
}

// GetConfigDir returns the path to the configuration directory (exported).
func GetConfigDir() (string, error) {
	return configDir()
}

// configDir returns the path to the configuration directory (internal).
// On Linux and other Unix systems an absolute XDG_CONFIG_HOME is honoured
// ($XDG_CONFIG_HOME/matcha); otherwise, and always on macOS and Windows, it
// is ~/.config/matcha. An existing ~/.config/matcha is kept while
// $XDG_CONFIG_HOME/matcha does not exist, so current setups are not orphaned.
func configDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	legacy := filepath.Join(home, ".config", "matcha")
	xdg := os.Getenv("XDG_CONFIG_HOME")
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" || !filepath.IsAbs(xdg) {
		return legacy, nil
	}
	dir := filepath.Join(xdg, "matcha")
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		if _, err := os.Stat(legacy); err == nil {
			return legacy, nil
		}
	}
	return dir, nil
}

// GetCacheDir returns the path to the cache directory (exported).
func GetCacheDir() (string, error) {
	return cacheDir()
}

// cacheDir returns the path to the cache directory (internal).
func cacheDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".cache", "matcha"), nil
}

func migrate(src, dst string) error {
	if _, err := os.Stat(src); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if _, err := os.Stat(dst); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	return os.Rename(src, dst)
}

// MigrateCacheFiles moves cache files from ~/.config/matcha/ to ~/.cache/matcha/ if needed.
// This is a one-time migration for existing installations.
func MigrateCacheFiles() error {
	src, err := configDir()
	if err != nil {
		return err
	}
	dst, err := cacheDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dst, 0700); err != nil {
		return err
	}

	for _, f := range cacheFiles {
		if err := migrate(filepath.Join(src, f), filepath.Join(dst, f)); err != nil {
			return err
		}
	}

	for _, f := range cacheDirectories {
		if err := migrate(filepath.Join(src, f), filepath.Join(dst, f)); err != nil {
			return err
		}
	}

	// Files named after a folder have other names now. This is the only old
	// name that surely stood for one folder. Its list is kept: without it, all
	// mail in the inbox would count as new.
	for _, d := range []string{"folder_emails", "folder_sync"} {
		if err := migrate(filepath.Join(dst, d, "INBOX.json"), filepath.Join(dst, d, cacheFileName("INBOX")+".json")); err != nil {
			return err
		}
	}

	return nil
}

// RemoveOldCacheFiles removes the files of folders and email bodies that
// earlier versions cached under other names (see MigrateCacheFiles).
func RemoveOldCacheFiles() {
	cache, err := cacheDir()
	if err != nil {
		return
	}
	for _, d := range cacheDirectories {
		entries, _ := os.ReadDir(filepath.Join(cache, d))
		for _, entry := range entries {
			name := entry.Name()
			// A name that starts with a dot is of a file being written.
			if entry.IsDir() || strings.HasPrefix(name, ".") || len(name) == len(cacheFileName("")+".json") {
				continue
			}
			if err := removeIfExists(filepath.Join(cache, d, name)); err != nil {
				log.Printf("config: could not remove old cache file: %v", err)
			}
		}
	}
}

// configFile returns the full path to the configuration file.
func configFile() (string, error) {
	dir, err := configDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.json"), nil
}

// secureDiskAccount includes the Password field in JSON when secure mode is active.
type secureDiskAccount struct {
	ID                 string `json:"id"`
	Name               string `json:"name"`
	Email              string `json:"email"`
	Password           string `json:"password,omitempty"`
	ServiceProvider    string `json:"service_provider"`
	FetchEmail         string `json:"fetch_email,omitempty"`
	SendAsEmail        string `json:"send_as_email,omitempty"`
	IMAPServer         string `json:"imap_server,omitempty"`
	IMAPPort           int    `json:"imap_port,omitempty"`
	SMTPServer         string `json:"smtp_server,omitempty"`
	SMTPPort           int    `json:"smtp_port,omitempty"`
	Insecure           bool   `json:"insecure,omitempty"`
	SMTPUsername       string `json:"smtp_username,omitempty"`
	SMTPPassword       string `json:"smtp_password,omitempty"`
	SMIMECert          string `json:"smime_cert,omitempty"`
	SMIMEKey           string `json:"smime_key,omitempty"`
	SMIMESignByDefault bool   `json:"smime_sign_by_default,omitempty"`
	PGPPublicKey       string `json:"pgp_public_key,omitempty"`
	PGPPrivateKey      string `json:"pgp_private_key,omitempty"`
	PGPKeySource       string `json:"pgp_key_source,omitempty"`
	PGPPIN             string `json:"pgp_pin,omitempty"`
	PGPSignByDefault   bool   `json:"pgp_sign_by_default,omitempty"`
	AuthMethod         string `json:"auth_method,omitempty"`
	PassCmd            string `json:"pass_cmd,omitempty"`
	Protocol           string `json:"protocol,omitempty"`
	JMAPEndpoint       string `json:"jmap_endpoint,omitempty"`
	POP3Server         string `json:"pop3_server,omitempty"`
	POP3Port           int    `json:"pop3_port,omitempty"`
	MaildirPath        string `json:"maildir_path,omitempty"`
	CatchAll           bool   `json:"catch_all,omitempty"`
	Signature          string `json:"signature,omitempty"`
}

type secureDiskConfig struct {
	Accounts                       []secureDiskAccount       `json:"accounts"`
	DisableImages                  bool                      `json:"disable_images,omitempty"`
	AutoLoadRemoteImages           bool                      `json:"auto_load_remote_images,omitempty"`
	HideTips                       bool                      `json:"hide_tips,omitempty"`
	DisableNotifications           bool                      `json:"disable_notifications,omitempty"`
	SilentNotifications            bool                      `json:"silent_notifications,omitempty"`
	DisableDaemon                  bool                      `json:"disable_daemon,omitempty"`
	EnableSplitPane                bool                      `json:"enable_split_pane,omitempty"`
	SplitPaneOrientation           string                    `json:"split_pane_orientation,omitempty"`
	EnableThreaded                 bool                      `json:"enable_threaded,omitempty"`
	EnableDetailedDates            bool                      `json:"enable_detailed_dates,omitempty"`
	DisableSpellcheck              bool                      `json:"disable_spellcheck,omitempty"`
	DisableSpellSuggestions        bool                      `json:"disable_spell_suggestions,omitempty"`
	Theme                          string                    `json:"theme,omitempty"`
	MailingLists                   []MailingList             `json:"mailing_lists,omitempty"`
	DateFormat                     string                    `json:"date_format,omitempty"`
	Language                       string                    `json:"language,omitempty"`
	BodyCacheThresholdMB           int                       `json:"body_cache_threshold_mb,omitempty"`
	UndoDelaySeconds               int                       `json:"undo_delay_seconds,omitempty"`
	AutoFetchMinutes               int                       `json:"auto_fetch_minutes,omitempty"`
	PluginSettings                 map[string]map[string]any `json:"plugin_settings,omitempty"`
	HasSeenSetupGuide              bool                      `json:"has_seen_setup_guide,omitempty"`
	MouseEnabled                   *bool                     `json:"mouse_enabled,omitempty"`
	ShowOriginalOnReply            bool                      `json:"show_original_on_reply,omitempty"`
	ShowCcBccByDefault             bool                      `json:"show_cc_bcc_by_default,omitempty"`
	SuggestContactsFromAllAccounts bool                      `json:"suggest_contacts_from_all_accounts,omitempty"`
}

// ErrKeyring is returned when the OS keyring did not take a password.
// SaveConfig has saved everything else then.
var ErrKeyring = errors.New("the OS keyring did not take the passwords")

// storeSecrets saves the passwords and PGP PINs of accounts to the OS keyring.
// A failure (no keyring backend, locked keyring, etc.) would lose them on
// restart, so it has to reach the user. See #616.
func storeSecrets(accounts []Account) error {
	var refused []string
	var firstErr error
	set := func(email, suffix, secret string) {
		err := keyring.Set(keyringServiceName, email+suffix, secret)
		if err == nil {
			return
		}
		log.Printf("matcha: failed to store %s in keyring: %v", email+suffix, err)
		if firstErr == nil {
			firstErr = err
		}
		if !slices.Contains(refused, email) {
			refused = append(refused, email)
		}
	}
	for _, acc := range accounts {
		if acc.Password != "" && acc.PassCmd == "" {
			set(acc.Email, "", acc.Password)
		}
		if acc.SMTPPassword != "" && acc.PassCmd == "" {
			set(acc.Email, ":smtp-password", acc.SMTPPassword)
		}
		if acc.PGPPIN != "" && acc.PGPKeySource == "yubikey" {
			set(acc.Email, ":pgp-pin", acc.PGPPIN)
		}
	}
	if firstErr != nil {
		return fmt.Errorf("%w of %s: %w", ErrKeyring, strings.Join(refused, ", "), firstErr)
	}
	return nil
}

// onlyPlainPasswords returns accounts without their passwords, except those
// the config file at path has in plain text (from an old version, or written
// by hand). found reports whether there are any.
func onlyPlainPasswords(path string, accounts []Account) (kept []Account, found bool) {
	var onDisk secureDiskConfig
	if data, err := os.ReadFile(path); err != nil || json.Unmarshal(data, &onDisk) != nil {
		return nil, false
	}
	kept = slices.Clone(accounts)
	for i := range kept {
		kept[i].Password, kept[i].SMTPPassword, kept[i].PGPPIN = "", "", ""
		for _, old := range onDisk.Accounts {
			if old.Email != accounts[i].Email {
				continue
			}
			if old.Password != "" {
				kept[i].Password = accounts[i].Password
				found = true
			}
			if old.SMTPPassword != "" {
				kept[i].SMTPPassword = accounts[i].SMTPPassword
				found = true
			}
		}
	}
	return kept, found
}

// SaveConfig saves the given configuration to the config file and passwords to
// the keyring. When the keyring does not take them, it returns ErrKeyring, and
// passwords the file already has in plain text stay there.
func SaveConfig(config *Config) error {
	secureMode := GetSessionKey() != nil

	path, err := configFile()
	if err != nil {
		return err
	}
	if secureMode {
		// With encryption on, passwords are looked for in this file only.
		for i := range config.Accounts {
			config.Accounts[i].LoadPasswords()
		}
	}
	accounts, passwordsInFile := config.Accounts, secureMode
	var secretErr error
	if !secureMode {
		if secretErr = storeSecrets(accounts); secretErr != nil {
			accounts, passwordsInFile = onlyPlainPasswords(path, accounts)
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	config.linkMailboxes() // an account may have been added or edited

	data, err := encodeConfig(config, accounts, passwordsInFile)
	if err != nil {
		return err
	}
	if err := writeConfig(path, config, data); err != nil {
		return err
	}
	return secretErr
}

// writeConfig writes data, the encoded config, over what config was read from.
// Changes made to the file by another Matcha or by hand since then are kept.
func writeConfig(path string, config *Config, data []byte) error {
	defer lockFile(path)()
	merged := data
	// While encryption is being turned on or off, the file is not in the form
	// that is expected: it cannot be read, or it is not text.
	if theirs, err := SecureReadFile(path); err == nil && utf8.Valid(theirs) && config.onDisk != nil {
		if merged, err = mergeConfig(config.onDisk, data, theirs); err != nil {
			return fmt.Errorf("%s has an error, please correct it first: %w", path, err)
		}
	}
	if err := SecureWriteFile(path, merged, 0600); err != nil {
		return err
	}
	config.onDisk = data
	return nil
}

// encodeConfig returns config as it is written to the file, with accounts for
// its accounts, and with their passwords if withPasswords is set.
func encodeConfig(config *Config, accounts []Account, withPasswords bool) ([]byte, error) {
	if withPasswords {
		// In secure mode, include passwords in the JSON (they'll be encrypted
		// on disk). Otherwise accounts has only those the file has already.
		sdc := secureDiskConfig{
			DisableImages:                  config.DisableImages,
			AutoLoadRemoteImages:           config.AutoLoadRemoteImages,
			HideTips:                       config.HideTips,
			DisableNotifications:           config.DisableNotifications,
			SilentNotifications:            config.SilentNotifications,
			DisableDaemon:                  config.DisableDaemon,
			EnableSplitPane:                config.EnableSplitPane,
			SplitPaneOrientation:           config.SplitPaneOrientation,
			EnableThreaded:                 config.EnableThreaded,
			EnableDetailedDates:            config.EnableDetailedDates,
			DisableSpellcheck:              config.DisableSpellcheck,
			DisableSpellSuggestions:        config.DisableSpellSuggestions,
			Theme:                          config.Theme,
			MailingLists:                   config.MailingLists,
			DateFormat:                     config.DateFormat,
			Language:                       config.Language,
			BodyCacheThresholdMB:           config.BodyCacheThresholdMB,
			UndoDelaySeconds:               config.UndoDelaySeconds,
			AutoFetchMinutes:               config.AutoFetchMinutes,
			PluginSettings:                 config.PluginSettings,
			HasSeenSetupGuide:              config.HasSeenSetupGuide,
			MouseEnabled:                   config.MouseEnabled,
			ShowOriginalOnReply:            config.ShowOriginalOnReply,
			ShowCcBccByDefault:             config.ShowCcBccByDefault,
			SuggestContactsFromAllAccounts: config.SuggestContactsFromAllAccounts,
		}
		for _, acc := range accounts {
			var securePassword string
			if acc.PassCmd == "" {
				securePassword = acc.Password
			}
			sdc.Accounts = append(sdc.Accounts, secureDiskAccount{
				ID:                 acc.ID,
				Name:               acc.Name,
				Email:              acc.Email,
				Password:           securePassword,
				ServiceProvider:    acc.ServiceProvider,
				FetchEmail:         acc.FetchEmail,
				SendAsEmail:        acc.SendAsEmail,
				IMAPServer:         acc.IMAPServer,
				IMAPPort:           acc.IMAPPort,
				SMTPServer:         acc.SMTPServer,
				SMTPPort:           acc.SMTPPort,
				Insecure:           acc.Insecure,
				SMTPUsername:       acc.SMTPUsername,
				SMTPPassword:       acc.SMTPPassword,
				SMIMECert:          acc.SMIMECert,
				SMIMEKey:           acc.SMIMEKey,
				SMIMESignByDefault: acc.SMIMESignByDefault,
				PGPPublicKey:       acc.PGPPublicKey,
				PGPPrivateKey:      acc.PGPPrivateKey,
				PGPKeySource:       acc.PGPKeySource,
				PGPPIN:             acc.PGPPIN,
				PGPSignByDefault:   acc.PGPSignByDefault,
				AuthMethod:         acc.AuthMethod,
				PassCmd:            acc.PassCmd,
				Protocol:           acc.Protocol,
				JMAPEndpoint:       acc.JMAPEndpoint,
				POP3Server:         acc.POP3Server,
				POP3Port:           acc.POP3Port,
				MaildirPath:        acc.MaildirPath,
				CatchAll:           acc.CatchAll,
				Signature:          acc.Signature,
			})
		}
		return json.MarshalIndent(sdc, "", "  ")
	}
	return json.MarshalIndent(config, "", "  ")
}

// LoadConfig loads the configuration from the config file and passwords from the keyring.
// It automatically migrates plain-text passwords to the OS keyring if they exist.
func LoadConfig() (*Config, error) {
	config, err := LoadConfigWithoutPasswords()
	if err != nil {
		return nil, err
	}
	for i := range config.Accounts {
		config.Accounts[i].LoadPasswords()
	}
	return config, nil
}

// LoadConfigWithoutPasswords is LoadConfig for commands that need no password,
// or only those of one account, which LoadPasswords looks up. Each lookup can
// take a second or ask the user for a passphrase.
func LoadConfigWithoutPasswords() (*Config, error) {
	path, err := configFile()
	if err != nil {
		return nil, err
	}

	if dir, err := configDir(); err == nil {
		if err := LoadKeybindsFromDir(dir); err != nil {
			log.Printf("matcha: keybinds load error (using defaults): %v", err)
		}
	}
	data, err := SecureReadFile(path)
	if err != nil {
		return nil, err
	}
	return parseConfig(path, data, GetSessionKey() != nil)
}

// parseConfig decodes the config file at path. In secure mode data holds the
// passwords; otherwise they come from the keyring.
func parseConfig(path string, data []byte, secureMode bool) (*Config, error) {
	var config Config
	var needsMigration bool

	type rawAccount struct {
		ID                 string `json:"id"`
		Name               string `json:"name"`
		Email              string `json:"email"`
		Password           string `json:"password,omitempty"`
		ServiceProvider    string `json:"service_provider"`
		FetchEmail         string `json:"fetch_email,omitempty"`
		SendAsEmail        string `json:"send_as_email,omitempty"`
		IMAPServer         string `json:"imap_server,omitempty"`
		IMAPPort           int    `json:"imap_port,omitempty"`
		SMTPServer         string `json:"smtp_server,omitempty"`
		SMTPPort           int    `json:"smtp_port,omitempty"`
		Insecure           bool   `json:"insecure,omitempty"`
		SMTPUsername       string `json:"smtp_username,omitempty"`
		SMTPPassword       string `json:"smtp_password,omitempty"`
		SMIMECert          string `json:"smime_cert,omitempty"`
		SMIMEKey           string `json:"smime_key,omitempty"`
		SMIMESignByDefault bool   `json:"smime_sign_by_default,omitempty"`
		PGPPublicKey       string `json:"pgp_public_key,omitempty"`
		PGPPrivateKey      string `json:"pgp_private_key,omitempty"`
		PGPKeySource       string `json:"pgp_key_source,omitempty"`
		PGPPIN             string `json:"pgp_pin,omitempty"`
		PGPSignByDefault   bool   `json:"pgp_sign_by_default,omitempty"`
		AuthMethod         string `json:"auth_method,omitempty"`
		PassCmd            string `json:"pass_cmd,omitempty"`
		Protocol           string `json:"protocol,omitempty"`
		JMAPEndpoint       string `json:"jmap_endpoint,omitempty"`
		POP3Server         string `json:"pop3_server,omitempty"`
		POP3Port           int    `json:"pop3_port,omitempty"`
		MaildirPath        string `json:"maildir_path,omitempty"`
		CatchAll           bool   `json:"catch_all,omitempty"`
		Signature          string `json:"signature,omitempty"`
	}
	type diskConfig struct {
		Accounts                       []rawAccount              `json:"accounts"`
		DisableImages                  bool                      `json:"disable_images,omitempty"`
		AutoLoadRemoteImages           bool                      `json:"auto_load_remote_images,omitempty"`
		HideTips                       bool                      `json:"hide_tips,omitempty"`
		DisableNotifications           bool                      `json:"disable_notifications,omitempty"`
		SilentNotifications            bool                      `json:"silent_notifications,omitempty"`
		DisableDaemon                  bool                      `json:"disable_daemon,omitempty"`
		EnableSplitPane                bool                      `json:"enable_split_pane,omitempty"`
		SplitPaneOrientation           string                    `json:"split_pane_orientation,omitempty"`
		EnableThreaded                 bool                      `json:"enable_threaded,omitempty"`
		EnableDetailedDates            bool                      `json:"enable_detailed_dates,omitempty"`
		DisableSpellcheck              bool                      `json:"disable_spellcheck,omitempty"`
		DisableSpellSuggestions        bool                      `json:"disable_spell_suggestions,omitempty"`
		Theme                          string                    `json:"theme,omitempty"`
		MailingLists                   []MailingList             `json:"mailing_lists,omitempty"`
		DateFormat                     string                    `json:"date_format,omitempty"`
		Language                       string                    `json:"language,omitempty"`
		BodyCacheThresholdMB           int                       `json:"body_cache_threshold_mb,omitempty"`
		UndoDelaySeconds               int                       `json:"undo_delay_seconds,omitempty"`
		AutoFetchMinutes               int                       `json:"auto_fetch_minutes,omitempty"`
		PluginSettings                 map[string]map[string]any `json:"plugin_settings,omitempty"`
		HasSeenSetupGuide              bool                      `json:"has_seen_setup_guide,omitempty"`
		MouseEnabled                   *bool                     `json:"mouse_enabled,omitempty"`
		ShowOriginalOnReply            bool                      `json:"show_original_on_reply,omitempty"`
		ShowCcBccByDefault             bool                      `json:"show_cc_bcc_by_default,omitempty"`
		SuggestContactsFromAllAccounts bool                      `json:"suggest_contacts_from_all_accounts,omitempty"`
	}

	var raw diskConfig
	if err := json.Unmarshal(data, &raw); err != nil {
		var legacyConfig legacyConfigFormat
		if legacyErr := json.Unmarshal(data, &legacyConfig); legacyErr == nil && legacyConfig.Email != "" {
			config = Config{
				Accounts: []Account{
					{
						ID:              uuid.New().String(),
						Name:            legacyConfig.Name,
						Email:           legacyConfig.Email,
						Password:        legacyConfig.Password,
						ServiceProvider: legacyConfig.ServiceProvider,
						FetchEmail:      legacyConfig.Email,
						SC:              &SessionCache{},
					},
				},
			}
			migrateConfig(&config)
			return &config, nil
		}
		var syntaxErr *json.SyntaxError
		if errors.As(err, &syntaxErr) {
			err = fmt.Errorf("line %d: %w", 1+bytes.Count(data[:syntaxErr.Offset], []byte("\n")), err)
		}
		return nil, fmt.Errorf("could not parse config file %s: %w", path, err)
	}

	config.DisableImages = raw.DisableImages
	config.AutoLoadRemoteImages = raw.AutoLoadRemoteImages
	config.HideTips = raw.HideTips
	config.DisableNotifications = raw.DisableNotifications
	config.SilentNotifications = raw.SilentNotifications
	config.DisableDaemon = raw.DisableDaemon
	config.EnableSplitPane = raw.EnableSplitPane
	config.SplitPaneOrientation = raw.SplitPaneOrientation
	config.EnableThreaded = raw.EnableThreaded
	config.EnableDetailedDates = raw.EnableDetailedDates
	config.DisableSpellcheck = raw.DisableSpellcheck
	config.DisableSpellSuggestions = raw.DisableSpellSuggestions
	config.Theme = raw.Theme
	config.MailingLists = raw.MailingLists
	config.DateFormat = raw.DateFormat
	config.Language = raw.Language
	config.BodyCacheThresholdMB = raw.BodyCacheThresholdMB
	config.UndoDelaySeconds = raw.UndoDelaySeconds
	config.AutoFetchMinutes = raw.AutoFetchMinutes
	config.PluginSettings = raw.PluginSettings
	config.HasSeenSetupGuide = raw.HasSeenSetupGuide
	config.MouseEnabled = raw.MouseEnabled
	config.ShowOriginalOnReply = raw.ShowOriginalOnReply
	config.ShowCcBccByDefault = raw.ShowCcBccByDefault
	config.SuggestContactsFromAllAccounts = raw.SuggestContactsFromAllAccounts

	for _, rawAcc := range raw.Accounts {
		acc := Account{
			ID:                 rawAcc.ID,
			Name:               rawAcc.Name,
			Email:              rawAcc.Email,
			ServiceProvider:    rawAcc.ServiceProvider,
			FetchEmail:         rawAcc.FetchEmail,
			SendAsEmail:        rawAcc.SendAsEmail,
			IMAPServer:         rawAcc.IMAPServer,
			IMAPPort:           rawAcc.IMAPPort,
			SMTPServer:         rawAcc.SMTPServer,
			SMTPPort:           rawAcc.SMTPPort,
			Insecure:           rawAcc.Insecure,
			SMTPUsername:       rawAcc.SMTPUsername,
			SMIMECert:          rawAcc.SMIMECert,
			SMIMEKey:           rawAcc.SMIMEKey,
			SMIMESignByDefault: rawAcc.SMIMESignByDefault,
			PGPPublicKey:       rawAcc.PGPPublicKey,
			PGPPrivateKey:      rawAcc.PGPPrivateKey,
			PGPKeySource:       rawAcc.PGPKeySource,
			PGPSignByDefault:   rawAcc.PGPSignByDefault,
			AuthMethod:         rawAcc.AuthMethod,
			PassCmd:            rawAcc.PassCmd,
			Protocol:           rawAcc.Protocol,
			JMAPEndpoint:       rawAcc.JMAPEndpoint,
			POP3Server:         rawAcc.POP3Server,
			POP3Port:           rawAcc.POP3Port,
			MaildirPath:        rawAcc.MaildirPath,
			CatchAll:           rawAcc.CatchAll,
			Signature:          rawAcc.Signature,
			SC:                 &SessionCache{},
			PasswordsPending:   !secureMode || rawAcc.PassCmd != "",
		}

		// Validate PGPKeySource
		if acc.PGPKeySource != "" && acc.PGPKeySource != "file" && acc.PGPKeySource != "yubikey" {
			return nil, fmt.Errorf("config file %s: account %q: invalid pgp_key_source %q (must be \"file\" or \"yubikey\")", path, acc.Name, acc.PGPKeySource)
		}

		switch {
		case rawAcc.PassCmd != "":
			// It takes the place of a password in the file.
		case secureMode:
			// In secure mode, passwords and PINs are stored in the encrypted config JSON
			acc.Password = rawAcc.Password
		case rawAcc.Password != "":
			// Found a plain-text password! Move it to the OS Keyring.
			acc.Password = rawAcc.Password
			needsMigration = true
		}

		if secureMode {
			acc.PGPPIN = rawAcc.PGPPIN
			acc.SMTPPassword = rawAcc.SMTPPassword
		} else if acc.PassCmd == "" && rawAcc.SMTPPassword != "" {
			acc.SMTPPassword = rawAcc.SMTPPassword
			needsMigration = true
		}

		config.Accounts = append(config.Accounts, acc)
	}

	config.linkMailboxes()

	onDisk, err := encodeConfig(&config, config.Accounts, secureMode || needsMigration)
	if err != nil {
		return nil, err
	}
	config.onDisk = onDisk
	if needsMigration {
		migrateConfig(&config)
	}

	return &config, nil
}

// migrateConfig moves plain-text passwords from the config file to the
// keyring. Until the keyring has all of them the file stays as it is, and the
// next load tries again.
func migrateConfig(config *Config) {
	err := storeSecrets(config.Accounts)
	if err == nil {
		err = SaveConfig(config)
	}
	if err != nil {
		log.Printf("matcha: the config file keeps its passwords: %v", err)
	}
}

// LoadPasswords looks up the passwords of an account that comes from
// LoadConfigWithoutPasswords. For any other account it does nothing.
func (a *Account) LoadPasswords() {
	if !a.PasswordsPending {
		return
	}
	a.PasswordsPending = false
	fromKeyring := func(field *string, suffix string) {
		if *field != "" {
			return // the config file had it
		}
		if secret, err := keyring.Get(keyringServiceName, a.Email+suffix); err == nil {
			*field = secret
		}
	}
	if a.PassCmd != "" {
		// Evaluate the external command and use its stdout as the password.
		pwd, err := resolvePassCmd(a.PassCmd)
		if err != nil {
			log.Printf("matcha: pass_cmd for %s failed: %v", a.Email, err)
		}
		a.Password = pwd
	} else {
		fromKeyring(&a.Password, "")
		fromKeyring(&a.SMTPPassword, ":smtp-password")
	}
	if a.PGPKeySource == "yubikey" {
		fromKeyring(&a.PGPPIN, ":pgp-pin")
	}
}

// resolvePassCmd runs cmd via the shell and returns its trimmed stdout as the password.
func resolvePassCmd(cmd string) (string, error) {
	out, err := exec.CommandContext(context.Background(), "sh", "-c", cmd).Output()
	if err != nil {
		return "", err
	}
	return strings.TrimRight(string(out), "\r\n"), nil
}

// legacyConfigFormat represents the old single-account configuration format.
type legacyConfigFormat struct {
	ServiceProvider string `json:"service_provider"`
	Email           string `json:"email"`
	Password        string `json:"password"`
	Name            string `json:"name"`
}

// linkMailboxes sets SharesMailbox and ListsRest of every account. Accounts
// share a login when they were added with several fetch addresses at once.
func (c *Config) linkMailboxes() {
	for i := range c.Accounts {
		a := &c.Accounts[i]
		var others []string
		a.ListsRest = true
		for j := range c.Accounts {
			b := &c.Accounts[j]
			if i == j || !strings.EqualFold(a.Email, b.Email) || a.GetIMAPServer() != b.GetIMAPServer() || a.GetIMAPPort() != b.GetIMAPPort() {
				continue
			}
			others = append(others, b.GetFetchEmail())
			a.ListsRest = a.ListsRest && i < j
		}
		a.SharesMailbox = strings.Join(others, ",")
	}
}

// AddAccount adds a new account to the configuration.
func (c *Config) AddAccount(account Account) {
	if account.ID == "" {
		account.ID = uuid.New().String()
	}
	// Ensure FetchEmail defaults to the login Email if not explicitly set.
	if account.FetchEmail == "" && account.Email != "" {
		account.FetchEmail = account.Email
	}
	c.Accounts = append(c.Accounts, account)
	c.linkMailboxes()
}

// RemoveAccount removes an account by its ID and deletes its password from the keyring.
func (c *Config) RemoveAccount(id string) bool {
	for i, acc := range c.Accounts {
		if acc.ID == id {
			// Another account may have the same login. SaveConfig stores its
			// passwords again, for which they have to be known.
			for j := range c.Accounts {
				c.Accounts[j].LoadPasswords()
			}
			deleteSecret(acc.Email)
			deleteSecret(acc.Email + ":smtp-password")
			deleteSecret(acc.Email + ":pgp-pin")

			c.Accounts = append(c.Accounts[:i], c.Accounts[i+1:]...)
			c.linkMailboxes()
			return true
		}
	}
	return false
}

// deleteSecret deletes an entry from the OS keyring. A missing entry is
// expected and not worth logging (keyring.Get is what we rely on elsewhere to
// detect that), but any other error means we failed to clean up a
// still-reachable secret.
func deleteSecret(key string) {
	if err := keyring.Delete(keyringServiceName, key); err != nil && !errors.Is(err, keyring.ErrNotFound) {
		log.Printf("matcha: failed to delete %s from keyring: %v", key, err)
	}
}

// GetAccountByID returns an account by its ID.
func (c *Config) GetAccountByID(id string) *Account {
	for i := range c.Accounts {
		if c.Accounts[i].ID == id {
			return &c.Accounts[i]
		}
	}
	return nil
}

// GetAccountByEmail returns an account by its email address.
func (c *Config) GetAccountByEmail(email string) *Account {
	for i := range c.Accounts {
		if c.Accounts[i].Email == email {
			return &c.Accounts[i]
		}
	}
	return nil
}

// HasAccounts returns true if there are any configured accounts.
func (c *Config) HasAccounts() bool {
	return len(c.Accounts) > 0
}

// GetAccountIDs returns the configured account IDs.
func (c *Config) GetAccountIDs() []string {
	ids := make([]string, 0, len(c.Accounts))
	for _, acc := range c.Accounts {
		if acc.ID != "" {
			ids = append(ids, acc.ID)
		}
	}
	return ids
}

// GetFirstAccount returns the first account or nil if none exist.
func (c *Config) GetFirstAccount() *Account {
	if len(c.Accounts) > 0 {
		return &c.Accounts[0]
	}
	return nil
}

// EnsurePGPDir creates the PGP keys directory if it doesn't exist.
func EnsurePGPDir() error {
	dir, err := configDir()
	if err != nil {
		return err
	}
	pgpDir := filepath.Join(dir, "pgp")
	return os.MkdirAll(pgpDir, 0700)
}
