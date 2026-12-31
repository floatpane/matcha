package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"
	calendar "github.com/floatpane/go-icalendar"
	"github.com/floatpane/matcha/backend"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/daemonrpc"
	"github.com/floatpane/matcha/fetcher"
)

// NotifyMsg is returned as a tea.Cmd by sub-components to request
// an error notification overlay in the main model.
type NotifyMsg struct {
	Message string
}

type InfoNotifyMsg struct {
	Message  string
	Duration float64
}

type MailboxKind string

const (
	MailboxInbox   MailboxKind = "inbox"
	MailboxSent    MailboxKind = "sent"
	MailboxTrash   MailboxKind = "trash"
	MailboxArchive MailboxKind = "archive"
)

type ViewEmailMsg struct {
	Index     int
	UID       uint32
	AccountID string
	Mailbox   MailboxKind
	Email     *fetcher.Email
	// Folder is the folder the email was in when this was issued. UIDs are
	// only unique per folder, so it must not be resolved later.
	Folder string
}

type SendEmailMsg struct {
	To              string
	Cc              string // Cc recipient(s)
	Bcc             string // Bcc recipient(s)
	Subject         string
	Body            string
	AttachmentPaths []string
	InReplyTo       string
	References      []string
	AccountID       string                   // ID of the account to send from
	FromOverride    string                   // Custom From address (used when account is catch-all)
	QuotedText      string                   // Hidden quoted text appended when sending
	Forwarded       *config.ForwardedMessage // Original message appended to a forward
	Signature       string                   // Signature to append to email body
	SignSMIME       bool                     // Whether to sign the email using S/MIME
	EncryptSMIME    bool                     // Whether to encrypt the email using S/MIME
	SignPGP         bool                     // Whether to sign the email using PGP
	EncryptPGP      bool                     // Whether to encrypt the email using PGP
	DraftID         string                   // Draft of this email, deleted once it is sent
}

type EmailQueuedMsg struct {
	JobID        string
	DelaySeconds int
}

type EmailDelayExpiredMsg struct {
	JobID string
}

type UndoSendMsg struct {
	JobID string
}

// ActionGracePeriodExpiredMsg is fired when the undo grace period for a delete/archive/move expires.
type ActionGracePeriodExpiredMsg struct {
	JobID string
}

type Credentials struct {
	Provider     string
	Name         string
	Host         string // Host (this was the previous "Email Address" field in the UI)
	FetchEmail   string // Single email address to fetch messages for. If empty, code should default this to Host when creating the account.
	SendAsEmail  string // Optional From header email. If empty, sending falls back to FetchEmail, then Host.
	CatchAll     bool   // Every address on the account's domain is the user's.
	Password     string
	IMAPServer   string
	IMAPPort     int
	SMTPServer   string
	SMTPPort     int
	SMTPUsername string // Optional SMTP login. If empty, sending authenticates as Host.
	SMTPPassword string // Optional SMTP password. If empty, a stored one is kept, else Password is used.
	Insecure     bool
	AuthMethod   string // "password" or "oauth2"
	Protocol     string // "imap" (default), "jmap", or "pop3"
	JMAPEndpoint string // JMAP session URL
	POP3Server   string // POP3 server hostname
	POP3Port     int    // POP3 server port
	MaildirPath  string // Local Maildir root
}

// StartOAuth2Msg is sent when the user requests OAuth2 authorization for a Gmail account.
type StartOAuth2Msg struct {
	Email string
}

// OAuth2ProgressMsg carries one line of progress output (such as the
// authorization URL) from a running OAuth2 flow.
type OAuth2ProgressMsg struct {
	Line string
}

// OAuth2CompleteMsg is sent when OAuth2 authorization completes.
type OAuth2CompleteMsg struct {
	Email string
	Err   error
}

type ChooseServiceMsg struct {
	Service string
}

type EmailResultMsg struct {
	Err      error
	Warning  string
	InDrafts bool // Whether the email is kept in Drafts
}

// ApplyPatchMsg requests applying the currently viewed patch to a local repo.
type ApplyPatchMsg struct {
	RawEmail  string
	Subject   string
	From      string
	AccountID string
}

// PatchStagedMsg signals that a patch has been applied to disk and changes
// staged via git add, and a commit should now be created (which may require
// handing the terminal to pinentry for GPG signing).
type PatchStagedMsg struct {
	Subject       string
	From          string
	CommitMsg     string
	Files         []string
	NothingStaged bool
	Err           error
	// StagedPaths are the paths the patch touched (including the old side of
	// renames). When set, the commit is limited to them so unrelated changes
	// the user had staged are not swept into the patch commit.
	StagedPaths []string
}

// PatchApplyResultMsg signals the result of a patch apply operation.
type PatchApplyResultMsg struct {
	Subject  string
	Files    []string
	Err      error
	DryRun   bool
	Warnings []string
}

// GoToSendPatchMsg signals navigation to the patch-send flow.
type GoToSendPatchMsg struct{}

// SendPatchMsg requests sending a patch email generated from a local repo.
type SendPatchMsg struct {
	To           string
	Cc           string
	Subject      string
	RepoDir      string
	CommitRange  string
	AccountID    string
	FromOverride string
	Version      int
}

// PatchGeneratedMsg signals that a patch was generated and is ready to send.
type PatchGeneratedMsg struct {
	SendPatchMsg
	RawPatch []byte
	Err      error
}

type ClearStatusMsg struct{}

type EmailsFetchedMsg struct {
	Emails    []fetcher.Email
	AccountID string
	Mailbox   MailboxKind
}

type UpdatePreviewMsg struct {
	UID       uint32
	AccountID string
	Folder    string // see ViewEmailMsg.Folder
}

// ToggleSplitOrientationMsg requests switching the split pane orientation
// between horizontal and vertical while a split preview is open.
type ToggleSplitOrientationMsg struct{}

// OpenFullscreenFromSplitMsg requests closing the split preview and opening
// the currently previewed email in a full-screen EmailView.
type OpenFullscreenFromSplitMsg struct{}

// OpenSplitFromFullscreenMsg requests switching from a full-screen EmailView
// back to the split-pane layout with the same email shown in the preview.
type OpenSplitFromFullscreenMsg struct{}

type PreviewBodyFetchedMsg struct {
	UID          uint32
	AccountID    string
	Body         string
	BodyMIMEType string
	Attachments  []fetcher.Attachment
	Err          error
	// Folder is the folder the body was fetched from. UIDs are only unique
	// per folder, so cache writes and staleness checks must key on it rather
	// than on whatever folder is current when the result arrives.
	Folder string
	Cached bool // the body comes from the body cache
}

type FetchErr error

// FolderEmailsPageFailedMsg identifies the folder whose pagination request failed.
type FolderEmailsPageFailedMsg struct {
	FolderName string
	Err        error
}

type SearchRequestedMsg struct {
	Query      backend.SearchQuery
	Mailbox    MailboxKind
	FolderName string
	AccountID  string
}

type SearchResultsMsg struct {
	Query  backend.SearchQuery
	Emails []fetcher.Email
	Err    error // names the accounts that are missing from Emails
}

type ApplySearchResultsMsg struct {
	Query  backend.SearchQuery
	Emails []fetcher.Email
}

type GoToInboxMsg struct{}

type GoToSentInboxMsg struct{}

type GoToSendMsg struct {
	To      string
	Subject string
	Body    string
}

type GoToSettingsMsg struct{}

type GoToTrashArchiveMsg struct{}

type GoToSignatureEditorMsg struct {
	AccountID string
}

type FetchMoreEmailsMsg struct {
	Offset    uint32
	AccountID string
	Mailbox   MailboxKind
	Limit     uint32
}

type FetchingMoreEmailsMsg struct {
	FolderName string
}

type EmailsAppendedMsg struct {
	Emails    []fetcher.Email
	AccountID string
	Mailbox   MailboxKind
}

type ReplyToEmailMsg struct {
	Email fetcher.Email
	// Whether Email was encrypted, so that what repeats its text is as well.
	EncryptSMIME, EncryptPGP bool
}

type ReplyAllEmailMsg struct {
	Email fetcher.Email
	// See ReplyToEmailMsg.
	EncryptSMIME, EncryptPGP bool
}

type ForwardEmailMsg struct {
	Email     fetcher.Email
	AccountID string
	Mailbox   MailboxKind
	Folder    string // see ViewEmailMsg.Folder
	// See ReplyToEmailMsg.
	EncryptSMIME, EncryptPGP bool
}

// ForwardReadyMsg opens a composer with the original message attached.
type ForwardReadyMsg struct {
	Subject   string
	AccountID string
	Forwarded config.ForwardedMessage
	// See ReplyToEmailMsg.
	EncryptSMIME, EncryptPGP bool
	// Failed lists attachments that could not be loaded; they stay in
	// Forwarded.Attachments with Err set so the user can remove them.
	Failed []string
}

type SetComposerCursorToStartMsg struct{}

type GoToFilePickerMsg struct{}

type FileSelectedMsg struct {
	Paths []string
}

// WKDKeyFoundMsg is sent when a WKD lookup successfully finds a PGP key.
type WKDKeyFoundMsg struct {
	Email    string
	Verified bool // true if re-verification succeeded
}

// WKDConfirmDownloadMsg requests user confirmation before downloading a key via WKD.
type WKDConfirmDownloadMsg struct {
	Recipients []string // recipients missing local keys
}

type CancelFilePickerMsg struct{}

type DeleteEmailMsg struct {
	UID       uint32
	AccountID string
	Mailbox   MailboxKind
	Folder    string // see ViewEmailMsg.Folder
}

type ArchiveEmailMsg struct {
	UID       uint32
	AccountID string
	Mailbox   MailboxKind
	Folder    string // see ViewEmailMsg.Folder
}

type EmailActionDoneMsg struct {
	UID       uint32
	AccountID string
	Mailbox   MailboxKind
	Err       error
}

// Batch operation messages
type BatchDeleteEmailsMsg struct {
	UIDs      []uint32
	AccountID string
	Mailbox   MailboxKind
	Folder    string // see ViewEmailMsg.Folder
}

type BatchArchiveEmailsMsg struct {
	UIDs      []uint32
	AccountID string
	Mailbox   MailboxKind
	Folder    string // see ViewEmailMsg.Folder
}

type BatchMoveEmailsMsg struct {
	UIDs         []uint32
	AccountID    string
	SourceFolder string
	DestFolder   string
}

type BatchEmailActionDoneMsg struct {
	JobID        string // the PendingAction the call ran for
	Count        int
	SuccessCount int
	FailureCount int
	Action       string // "delete", "archive", or "move"
	Mailbox      MailboxKind
	Err          error
}

type GoToChoiceMenuMsg struct{}

type DownloadAttachmentMsg struct {
	Index     int
	Filename  string
	PartID    string
	Data      []byte
	AccountID string
	Encoding  string
	Mailbox   MailboxKind
	// UID and Folder identify the email the attachment belongs to. When set
	// they take precedence over Index/Mailbox, which can go stale (the store
	// is re-sorted on refresh) or name the wrong mailbox for custom folders.
	UID    uint32
	Folder string
}

type AttachmentDownloadedMsg struct {
	Path string
	Err  error
}

// ExportEmailMsg requests exporting the current email to a file.
// Format is "html", "markdown", "text", or "eml".
type ExportEmailMsg struct {
	Email    fetcher.Email
	Account  string
	Folder   string
	Mailbox  MailboxKind
	Format   string // "html", "markdown", "text", or "eml"
	SavePath string // empty means show a file picker first
}

// EmailExportedMsg signals that an email export completed.
type EmailExportedMsg struct {
	Path string
	Err  error
}

// OpenEmailInBrowserMsg requests saving the raw email to a temp file
// and opening it in the system browser.
type OpenEmailInBrowserMsg struct {
	Email   fetcher.Email
	Account string
	Folder  string
}

// EmailOpenedInBrowserMsg signals that the email was opened in a browser.
type EmailOpenedInBrowserMsg struct {
	Err error
}

// OpenPaletteMsg asks the top-level model to reopen the command palette with
// a new set of commands, enabling multi-step palette flows.
type OpenPaletteMsg struct {
	Commands []PaletteCommand
}

// GoToSaveFilePickerMsg signals navigation to the save file picker for
// email export.
type GoToSaveFilePickerMsg struct {
	Email         fetcher.Email
	Account       string
	Folder        string
	Mailbox       MailboxKind
	Format        string
	SuggestedName string
}

type RestoreViewMsg struct{}

type BackToInboxMsg struct{}

type BackToMailboxMsg struct {
	Mailbox MailboxKind
}

// --- Draft Messages ---

// DiscardDraftMsg signals that a draft should be cached.
type DiscardDraftMsg struct {
	ComposerState *Composer
}

type EmailBodyFetchedMsg struct {
	UID          uint32
	Body         string
	BodyMIMEType string
	Attachments  []fetcher.Attachment
	Err          error
	AccountID    string
	Mailbox      MailboxKind
	// Folder is the folder the body was fetched from (see PreviewBodyFetchedMsg).
	Folder string
	Cached bool // the body comes from the body cache
}

// --- Multi-Account Messages ---

// GoToAddAccountMsg signals navigation to the add account screen.
type GoToAddAccountMsg struct{}

// GoToAddMailingListMsg signals navigation to the add mailing list screen.
type GoToAddMailingListMsg struct{}

// GoToEditAccountMsg signals navigation to edit an existing account.
type GoToEditAccountMsg struct {
	AccountID    string
	Provider     string
	Name         string
	Email        string
	FetchEmail   string
	SendAsEmail  string
	CatchAll     bool
	IMAPServer   string
	IMAPPort     int
	SMTPServer   string
	SMTPPort     int
	SMTPUsername string
	Insecure     bool
	Protocol     string
	JMAPEndpoint string
	POP3Server   string
	POP3Port     int
	MaildirPath  string
	// AuthMethod is the account's authentication method ("password",
	// "oauth2", …); editing must keep it, or OAuth accounts lose access.
	AuthMethod string
	// HasPassword and HasSMTPPassword tell whether the account has them
	// stored. The passwords themselves never reach the form.
	HasPassword     bool
	HasSMTPPassword bool
}

// GoToEditMailingListMsg signals navigation to edit an existing mailing list.
type GoToEditMailingListMsg struct {
	Index     int
	Name      string
	Addresses string
}

// SaveMailingListMsg signals that a new or edited mailing list should be saved.
type SaveMailingListMsg struct {
	Name      string
	Addresses string
	EditIndex int // -1 means new, >= 0 means editing existing
}

// GoToAddContactMsg signals navigation to the add contact screen.
type GoToAddContactMsg struct{}

// GoToEditContactMsg signals navigation to edit an existing contact.
type GoToEditContactMsg struct {
	OriginalEmail string
	Name          string
	Email         string
}

// SaveContactMsg signals that a new or edited contact should be saved.
type SaveContactMsg struct {
	Name          string
	Email         string
	OriginalEmail string // empty = new contact
	IsEdit        bool
}

// AddAccountMsg signals that a new account should be added.
type AddAccountMsg struct {
	Credentials Credentials
}

// AccountAddedMsg signals that an account was successfully added.
type AccountAddedMsg struct {
	AccountID string
	Err       error
}

// DeleteAccountMsg signals that an account should be deleted.
type DeleteAccountMsg struct {
	AccountID string
}

// AccountDeletedMsg signals that an account was successfully deleted.
type AccountDeletedMsg struct {
	AccountID string
	Err       error
}

// SwitchAccountMsg signals switching to view a specific account's inbox.
type SwitchAccountMsg struct {
	AccountID string // Empty string means "ALL" accounts
}

// AllEmailsFetchedMsg signals that emails from all accounts have been fetched.
type AllEmailsFetchedMsg struct {
	EmailsByAccount map[string][]fetcher.Email
	Mailbox         MailboxKind
}

// SwitchFromAccountMsg signals changing the "From" account in composer.
type SwitchFromAccountMsg struct {
	AccountID string
}

// GoToAccountListMsg signals navigation to the account list in settings.
type GoToAccountListMsg struct{}

// --- Draft Messages (persisted) ---

// SaveDraftMsg signals that the current draft should be saved to disk.
type SaveDraftMsg struct {
	Draft config.Draft
}

// DraftSavedMsg signals that a draft was saved successfully.
type DraftSavedMsg struct {
	DraftID string
	Err     error
}

// LoadDraftsMsg signals a request to load all saved drafts.
type LoadDraftsMsg struct{}

// DraftsLoadedMsg signals that drafts were loaded from disk.
type DraftsLoadedMsg struct {
	Drafts []config.Draft
}

// OpenDraftMsg signals that a specific draft should be opened in the composer.
type OpenDraftMsg struct {
	Draft config.Draft
}

// DeleteDraftMsg signals that a draft should be deleted.
type DeleteSavedDraftMsg struct {
	DraftID string
}

// DraftDeletedMsg signals that a draft was deleted.
type DraftDeletedMsg struct {
	DraftID string
	Err     error
}

// GoToDraftsMsg signals navigation to the drafts list.
type GoToDraftsMsg struct{}

// --- Cache Messages ---

// CachedEmailsLoadedMsg signals that cached emails were loaded from disk.
type CachedEmailsLoadedMsg struct {
	Cache *config.EmailCache
}

// RefreshingEmailsMsg signals that a background refresh is in progress.
type RefreshingEmailsMsg struct {
	Mailbox MailboxKind
}

// EmailsRefreshedMsg signals that fresh emails have been fetched in the background.
type EmailsRefreshedMsg struct {
	EmailsByAccount map[string][]fetcher.Email
	Mailbox         MailboxKind
	// Errors holds per-account fetch failures; failed accounts are absent
	// from EmailsByAccount.
	Errors map[string]error
}

// RequestRefreshMsg signals a request to refresh emails from the server.
type RequestRefreshMsg struct {
	Mailbox    MailboxKind
	Counts     map[string]int
	FolderName string
}

// --- Folder Messages ---

// FoldersFetchedMsg signals that IMAP folders have been fetched for all accounts.
//
// Errors holds per-account fetch failures (e.g. broken IMAP login, network
// unreachable). Accounts that succeeded appear in FoldersByAccount; accounts
// that failed appear in Errors. The two are disjoint by construction. This
// lets the TUI surface a non-fatal warning instead of silently dropping the
// affected account's folder list.
type FoldersFetchedMsg struct {
	FoldersByAccount map[string][]fetcher.Folder // accountID -> folders
	MergedFolders    []fetcher.Folder            // unique folders across all accounts
	Errors           map[string]error            // accountID -> fetch error, if any
	Asked            time.Time                   // when the fetch began
}

// SwitchFolderMsg signals switching to a different IMAP folder.
type SwitchFolderMsg struct {
	FolderName     string
	PreviousFolder string
	AccountID      string
}

// JumpToFolderMsg signals opening the jump-to-folder picker from command palette.
type JumpToFolderMsg struct{}

// InboxKeyMsg presses Key on the mail list, even while the split preview has
// focus: the command palette's inbox commands are meant for the list, and the
// preview binds the same keys to other actions (r refreshes the list but
// replies in the preview).
type InboxKeyMsg struct {
	Key tea.KeyPressMsg
}

// FolderEmailsFetchedMsg signals that emails from a folder have been fetched.
type FolderEmailsFetchedMsg struct {
	Emails     []fetcher.Email
	FolderName string
	// AccountID is set if only this account was synced, by the daemon. Emails
	// say nothing about the others then.
	AccountID string
	// Errors holds per-account fetch failures (offline, auth error, ...).
	// Failed accounts contribute no emails, so callers must keep their
	// previously known emails and must not persist or prune caches for them.
	Errors map[string]error
}

// FolderEmailsAppendedMsg signals that more emails from a folder have been fetched (pagination).
type FolderEmailsAppendedMsg struct {
	Emails     []fetcher.Email
	AccountID  string
	FolderName string
}

// MoveEmailMsg signals a request to show the move-to-folder picker.
type MoveEmailMsg struct {
	UID          uint32
	AccountID    string
	SourceFolder string
}

// MoveEmailToFolderMsg signals that an email should be moved to a folder.
type MoveEmailToFolderMsg struct {
	UID          uint32
	AccountID    string
	SourceFolder string
	DestFolder   string
}

// MarkEmailAsReadMsg signals that an email should be marked as read on the server.
type MarkEmailAsReadMsg struct {
	UID        uint32
	AccountID  string
	FolderName string
}

// EmailMarkedReadMsg signals that an email was marked as read.
type EmailMarkedReadMsg struct {
	UID       uint32
	AccountID string
	Err       error
}

// EmailMarkedUnreadMsg signals that an email was marked as unread.
type EmailMarkedUnreadMsg struct {
	UID       uint32
	AccountID string
	Err       error
}

// FetchFolderMoreEmailsMsg signals a request to fetch more emails from a folder (pagination).
type FetchFolderMoreEmailsMsg struct {
	Offset     uint32
	AccountID  string
	FolderName string
	Limit      uint32
}

// --- External Editor Messages ---

// OpenEditorMsg signals that the composer body should be opened in $EDITOR.
type OpenEditorMsg struct{}

// EditorFinishedMsg signals that the external editor has closed.
type EditorFinishedMsg struct {
	Body string
	Err  error
}

// --- IDLE Messages ---

// IdleNewMailMsg signals that IMAP IDLE detected new mail for an account/folder.
type IdleNewMailMsg struct {
	AccountID  string
	FolderName string
}

// --- Daemon Messages ---

// DaemonEventMsg wraps an event pushed from the daemon process.
type DaemonEventMsg struct {
	Event *daemonrpc.Event
}

// --- Plugin Messages ---

// PluginNotifyMsg signals that a plugin wants to show a non-blocking
// toast notification overlaid on the current view.
type PluginNotifyMsg struct {
	Message  string
	Title    string
	Duration float64 // Duration in seconds (default 2)
	Kind     string  // "info", "warning", or "error" (default "info")
	Closable bool    // If true, user can dismiss with a key press
}

// PluginKeyBinding describes a plugin-registered keyboard shortcut for display in the help bar.
type PluginKeyBinding struct {
	Key         string
	Description string
}

// PluginPromptSubmitMsg signals that the user submitted a plugin prompt input.
type PluginPromptSubmitMsg struct {
	Value string
}

// PluginPromptCancelMsg signals that the user cancelled a plugin prompt input.
type PluginPromptCancelMsg struct{}

// GoToMarketplaceMsg signals navigation to the plugin marketplace.
type GoToMarketplaceMsg struct{}

// PasswordVerifiedMsg signals that the encryption password was verified (or failed).
type PasswordVerifiedMsg struct {
	Key []byte // The derived encryption key (nil on failure)
	Err error  // Non-nil if verification failed
}

// SecureModeEnabledMsg signals that encryption was enabled from settings.
type SecureModeEnabledMsg struct {
	Err error
}

// SecureModeDisabledMsg signals that encryption was disabled from settings.
type SecureModeDisabledMsg struct {
	Err error
}

// SendRSVPMsg signals that user wants to send RSVP to calendar invite
type SendRSVPMsg struct {
	OriginalICS []byte
	Event       *calendar.Event
	Response    string // "ACCEPTED", "DECLINED", "TENTATIVE"
	AccountID   string
	InReplyTo   string
	References  []string
}

// RSVPResultMsg signals that RSVP was sent (or failed)
type LanguageChangedMsg struct{}

// ConfigSavedMsg signals the config was written to disk and downstream
// consumers (notably the daemon) should reload it.
type ConfigSavedMsg struct{}

type RSVPResultMsg struct {
	Err       error
	Response  string // "ACCEPTED", "DECLINED", "TENTATIVE"
	Organizer string // organizer email for Google Calendar note
}

// GoToSetupGuideMsg signals that the first-run setup guide should be shown.
type GoToSetupGuideMsg struct{}

// SetupGuideDoneMsg signals that the user completed (or dismissed) the setup guide.
type SetupGuideDoneMsg struct{}

// MouseSupportChosenMsg is dispatched when the user turns mouse support on
// or off: by answering the setup guide's mouse step, or with the Mouse
// Support option of Settings → General. The root saves the choice.
type MouseSupportChosenMsg struct {
	Enabled bool
}
