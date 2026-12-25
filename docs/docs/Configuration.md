---
title: Configuration
sidebar_position: 5
---

# Configuration

Configuration is stored in `~/.config/matcha/config.json`.

If Matcha cannot read this file, for example because of a typo, it prints the error and exits with status 1 instead of starting. Your file is left as it is: correct it and start Matcha again.

## Example Configuration

> Passwords have been removed since [v0.19.0](https://github.com/floatpane/matcha/releases/tag/v0.19.0)

```json
{
  "accounts": [
    {
      "id": "unique-id-1",
      "name": "John Doe",
      "email": "john@gmail.com",
      "service_provider": "gmail",
      "fetch_email": "john@gmail.com",
      "send_as_email": "john@alias.example",
      "smime_cert": "/home/jane/.certs/jane_smime_cert.pem",
      "smime_key": "/home/jane/.certs/jane_smime_private.pem"
    },
    {
      "id": "unique-id-2",
      "name": "Work Email",
      "email": "john@company.com",
      "service_provider": "custom",
      "fetch_email": "john@company.com",
      "imap_server": "imap.company.com",
      "imap_port": 993,
      "smtp_server": "smtp.company.com",
      "smtp_port": 587,
      "smtp_username": "jdoe"
    }
  ],
  "mailing_lists": [
    {
      "name": "Team",
      "addresses": ["alice@example.com", "bob@example.com"]
    }
  ],
  "theme": "Matcha",
  "enable_split_pane": true,
  "enable_detailed_dates": true,
  "date_format": "DD/MM/YYYY HH:MM",
  "disable_images": true,
  "auto_load_remote_images": false,
  "hide_tips": true,
  "disable_spellcheck": false,
  "disable_spell_suggestions": false,
  "show_cc_bcc_by_default": true,
  "mouse_enabled": true,
  "suggest_contacts_from_all_accounts": false,
  "body_cache_threshold_mb": 100,
  "undo_delay_seconds": 5,
  "auto_fetch_minutes": 5
}
```

`fetch_email` is your address, which can differ from the login in `email`. An account shows all mail in its mailbox, also mail sent to a mailing list, to an alias or to you in Bcc. If you add several addresses of one mailbox, for example `me@icloud.com, me@mac.com`, you get an account for each: every one shows the mail sent to its own address, and the first one also shows the mail sent to none of them.

`catch_all` (default `false`) is for a domain where every address is yours: replies come from the address an email was sent to, and the From field can be edited. An account with `catch_all` always shows all mail in its mailbox.

`send_as_email` is optional. When set, Matcha uses it for the outgoing `From` header while continuing to authenticate with the account's login address.

`smtp_username` is optional. When set, Matcha uses it instead of `email` when authenticating with the SMTP server. Set this when your mail provider uses different credentials for IMAP and SMTP — for example, a full email address for IMAP but a short username for SMTP. The corresponding SMTP password is stored separately in the OS keyring under the key `<email>:smtp-password`; if no SMTP-specific password is stored, the main account password is used as a fallback.

Both can also be set without editing the config: in **Settings → Accounts**, add or edit an account with the `custom` provider (or the POP3 protocol) and fill in the **SMTP Username** and **SMTP Password** fields. Leaving SMTP Username blank clears it; leaving SMTP Password blank keeps the one already stored.

`enable_split_pane` enables a side-by-side view where the email list and the selected email are shown on the same screen.

`enable_detailed_dates` shows absolute inbox dates using your configured `date_format` instead of relative labels like "2 hours ago".

`silent_notifications` (default `false`) shows desktop notifications without a sound. On macOS, Matcha otherwise plays the default notification sound; on Linux, it asks your notification server to suppress the sound, which most servers honor. The macOS menu bar helper (`matcha helper`) posts its own notifications and does not read this setting. Toggle via Settings → General → Silent Notifications.

`auto_load_remote_images` (default `false`) loads an email's remote images as soon as it opens, without you pressing `I`. Read [Remote Images](/Features/Images#remote-images) before you turn it on. Toggle via Settings → General → Load Remote Images.

`disable_notifications` (default `false`) turns off the desktop notifications for new mail, both from the app and from the [daemon](/Features/DAEMON), and for emails the daemon could not send. Mail still syncs and the inbox keeps updating; you just don't get an OS notification. Useful on a machine where mail banners are noise. Toggle via Settings → General → Disable Notifications.

`disable_spellcheck` (default `false`) turns off the composer spellcheck entirely — no underline highlights, no dictionary download, no popup. Toggle via Settings → General → Spellcheck.

`disable_spell_suggestions` (default `false`) keeps the misspelled-word underline but suppresses the inline suggestion popup. Useful if you want a quiet check without an autocomplete-style overlay. Toggle via Settings → General → Spell Suggestions.

`show_cc_bcc_by_default` (default `false`) controls whether CC and BCC fields are visible when composing new emails. When set to `false`, the fields are hidden by default but can be toggled on/off via the command palette (`ctrl+k` → "Toggle CC/BCC fields"; not offered while the original email is shown beside a reply) or, with mouse support on, shown by clicking the `Cc · Bcc` link at the end of the To row. Toggle via Settings → General → Show CC/BCC by Default.

`mouse_enabled` (default `false`) turns on [mouse support](/Features/UI#mouse-support): clicks, hover highlights, wheel scrolling and draggable scrollbars. The first-run setup guide asks about it and saves your answer here. Toggle via Settings → General → Mouse Support. That change takes effect at once. A change in this file takes effect the next time you start Matcha. With [app encryption](/Features/Encryption) on, Matcha skips the setup guide, so turn it on in Settings.

`suggest_contacts_from_all_accounts` (default `false`) controls which contacts the composer suggests. When `false`, only contacts used with the sending account are suggested, so work and personal accounts stay separate. When `true`, contacts from all accounts are suggested. Contacts used with the sending account still come first. Toggle via Settings → General → Suggest Contacts from All Accounts.

`body_cache_threshold_mb` sets the maximum size (in megabytes) for the local email body cache, which holds the emails you opened and those that are [ready to open](/Features/EMAIL_MANAGEMENT#emails-that-open-at-once). When this limit is reached, least recently accessed cached emails are evicted across all folders to make room for new ones. Defaults to `100` MB if not specified.

`undo_delay_seconds` sets the delay (in seconds) before a sent email is actually delivered, giving you a chance to cancel mistakes. During this window, a notification titled "Message sent" offers `u: undo`. Pressing the configured undo key (or clicking the hint) cancels the send. After the delay expires, the email is transmitted and cannot be undone. Deleting, archiving and moving emails wait the same time and can be undone the same way. Defaults to `5` seconds if not specified or set to `0` or less.

`auto_fetch_minutes` sets how often Matcha fetches mail on its own while you are not using it: the open folder, the inbox and the unread counts next to the folders. It starts once you have not pressed a key or used the mouse for 30 seconds, so the list does not change while you work with it. New mail in your inbox still shows up right away; this also catches up on other folders, on mail you read or deleted on another device, and on accounts whose server cannot announce new mail. Defaults to `5`; a negative value such as `-1` turns it off. Set it via Settings → General → Fetch Mail When Idle.

## Data Locations

Configuration and persistent data are stored in `~/.config/matcha/`. On Linux and other Unix systems, if `XDG_CONFIG_HOME` is set to an absolute path, they are stored in `$XDG_CONFIG_HOME/matcha/` instead; an existing `~/.config/matcha/` keeps being used until `$XDG_CONFIG_HOME/matcha/` exists. macOS and Windows always use `~/.config/matcha/`.

| File | Description |
|------|-------------|
| `config.json` | Account settings, preferences |
| `keybinds.json` | Custom keyboard shortcuts (see [Keybinds](/Features/Keybinds)) |
| `signatures/` | Email signatures |
| `pgp/` | PGP keys |
| `plugins/` | Installed Lua plugins |
| `themes/` | Custom theme JSON files |
| `dicts/` | Hunspell spellcheck dictionaries (see [Spellcheck](/Features/Spellcheck)) |
| `secure.meta` | Encryption metadata (only when encryption is enabled) |

Cache data is stored in `~/.cache/matcha/`:

| File | Description |
|------|-------------|
| `email_cache.json` | Email metadata cache |
| `contacts.json` | Contact autocomplete data |
| `drafts.json` | Saved email drafts |
| `folder_cache.json` | Folder listings per account |
| `folder_emails/` | Per-folder email list cache |
| `email_bodies/` | Cached email body content |
| `locks/` | Empty files that keep the app and the daemon from overwriting each other's changes |

Cache files are automatically refreshed from the server on each app launch and manual refresh. If an email is removed from the server, its cache entry is cleaned up on the next refresh.

## Passwords

Matcha stores account passwords in the OS keyring, not in `config.json`. If you write a `password` or `smtp_password` into the file yourself, Matcha moves it to the keyring the next time it starts.

If there is no keyring, or it is locked, Matcha tells you that it could not store a password you entered, and you have to enter it again later. A password that is already in `config.json` stays there until the keyring takes it. [Encryption](/Features/Encryption) can also only be turned off while the keyring works.

Without a keyring, use a [password command](/Features/PassCmd) or turn on [encryption](/Features/Encryption).

## Encryption

All data files can optionally be encrypted with a password. See [Encryption](/Features/Encryption) for details.

When encryption is enabled, account passwords are stored inside the encrypted `config.json` instead of the OS keyring.

## Password Command

Instead of storing a password in the OS keyring, you can set `pass_cmd` on an account to have matcha fetch the password from an external command (e.g. `pass`, `gopass`, or an age script). See [Password Command](/Features/PassCmd) for details.
