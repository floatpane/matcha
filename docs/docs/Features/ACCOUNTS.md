# Account Management

Matcha allows you to configure and manage multiple email accounts seamlessly.

## Key Features

- **👤 Multiple Accounts**: Configure and manage multiple email accounts.
- **🔄 Easy Switching**: Switch between accounts with keyboard shortcuts or tabs.
- **✉️ Provider Presets**: Built-in support for Gmail and iCloud.
- **⚙️ Account Settings**: Add, remove, or edit account details.
- **🔐 Secure Storage**: Credentials are stored locally.

## Supported Email Providers

Matcha works with any email provider that supports IMAP and SMTP.

### Built-in Presets

| Provider | IMAP Server | SMTP Server | Notes |
|----------|-------------|-------------|-------|
| **Gmail** | imap.gmail.com:993 | smtp.gmail.com:587 | Requires app-specific password |
| **iCloud** | imap.mail.me.com:993 | smtp.mail.me.com:587 | Requires app-specific password |
| **Custom** | Your server | Your server | Configure any IMAP/SMTP provider |

POP3 accounts send through the SMTP server you enter for them. JMAP accounts send through their JMAP server, or through SMTP if you set `smtp_server` for them in the [config](/Configuration).

### Using Gmail or iCloud

For Gmail and iCloud, you'll need to generate an **app-specific password**:

- **Gmail**: [Create an App Password](https://support.google.com/accounts/answer/185833)
- **iCloud**: [Generate an app-specific password](https://support.apple.com/en-us/HT204397)
