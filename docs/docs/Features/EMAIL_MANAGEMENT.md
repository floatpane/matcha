# Email Management

![settings](../assets/features/settings.png)

Matcha provides comprehensive tools for managing your emails directly from the terminal.

## Key Features

- **📬 Inbox & Sent Mail**: View and manage emails from both inbox and sent folders.
- **📧 Multi-Account Support**: Manage multiple email accounts with an elegant tabbed interface.
- **⚡ Smart Caching**: Instant inbox display with background refresh for optimal performance.
- **🔄 Real-time Refresh**: Manually refresh your inbox at any time with a single keypress.
- **♾️ Infinite Scroll**: Automatically loads more emails as you scroll through your inbox.
- **🔍 Search & Filter**: Built-in filtering to quickly find emails by subject, sender, or content.

## Rich Email Viewing

Matcha supports rendering various email formats:

- HTML email rendering with proper formatting.
- Markdown support for plain-text emails.
- Styled headers and body text.
- Proper handling of quoted-printable encoding.

## Emails That Open at Once

When you open a folder, Matcha downloads its 10 newest unread emails in the background, one after the other, so that they open at once. It does the same with new mail that arrives while the folder is open. This works for IMAP accounts.

- The emails stay unread until you open them, and their senders notice nothing: [remote images](/Features/Images#remote-images) only load in an open email.
- Signed and encrypted emails ([PGP](/Features/PGP) and [S/MIME](/Features/SMIME)) are left out until you open them, because that can ask for your PIN or look up the sender's key.
- To save data, emails with more than 256 KB of text and images are left out as well, and attachments are only downloaded when you ask for them.
- The downloads stop when you leave the folder.

## Actions

- **💬 Reply to Emails**: Quick reply with automatic quoting of original message.
- **🗑️ Delete & Archive**: Manage your inbox by deleting or archiving messages.
- **📎 Attachment Support**:
  - Download email attachments to your Downloads folder.
  - Automatic file opening after download.
  - Smart filename handling (prevents overwrites with auto-numbering).
  - Support for various attachment encodings.
