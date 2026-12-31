---
title: Configuration
sidebar_position: 5
---

# Configuration

Matcha keeps its settings in `~/.config/matcha/config.json`. You can change most of them in Settings, so you rarely need to open the file. If you do, `matcha config` opens it in your editor.

If Matcha can't read the file, for example because of a typo, it prints the error and exits with status 1. It doesn't change the file, so you can fix the mistake and start again.

## Example Configuration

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
      "smime_cert": "/home/john/.certs/john_smime_cert.pem",
      "smime_key": "/home/john/.certs/john_smime_private.pem"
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

There are no passwords in here. Matcha has kept them [elsewhere](#passwords) since [v0.19.0](https://github.com/floatpane/matcha/releases/tag/v0.19.0).

## Account settings

`email` is the name you log in with, and `fetch_email` is your address. They're often the same. An account shows everything in its mailbox, including mail that was sent to a mailing list, to an alias or to you in Bcc.

If one mailbox has several addresses, you can enter all of them, as in `me@icloud.com, me@mac.com`. You then get an account for each. Every account shows the mail sent to its own address, and the first one also shows whatever was sent to none of them.

Turn on `catch_all` if you own a domain and every address on it is yours. Replies then come from the address an email was sent to, and you can edit the From field. A catch-all account always shows all the mail in its mailbox. It's off by default.

`send_as_email` puts a different address in the From header of the mail you send. Matcha still logs in with the account's usual name.

`smtp_username` is for providers that want a different login for sending, such as a full address for IMAP but a short username for SMTP. Its password is stored in your system's keyring as `<email>:smtp-password`. If there isn't one, Matcha uses the account's main password.

You can set the SMTP login in Settings → Accounts too, for accounts that use the `custom` provider, POP3 or Maildir. Clearing the username there removes it, but leaving the password empty keeps the one you already have.

## Reading and writing

`enable_split_pane` shows the email you open next to the list instead of on its own screen. See [split view](/Features/SPLIT_VIEW).

`enable_detailed_dates` shows full dates in the inbox, written the way `date_format` says, instead of "2 hours ago".

`auto_load_remote_images` loads pictures from the internet as soon as you open an email, without you pressing `I`. It's off by default, because senders can use those pictures to see when you read their mail. Please read about [remote images](/Features/Images#remote-images) before you turn it on. In Settings it's under General → Load Remote Images.

`show_cc_bcc_by_default` shows the Cc and Bcc fields in every new email. They're hidden by default. You can still bring them up when you need them, by choosing "Toggle CC/BCC fields" in the command palette (`ctrl+k`) or, with the mouse, by clicking `Cc · Bcc` at the end of the To row. The palette doesn't offer it while the original email is shown beside a reply.

`suggest_contacts_from_all_accounts` lets the composer suggest contacts from all of your accounts. By default it only suggests contacts used with the account you're sending from, which keeps work and private contacts apart. Even when this is on, contacts from the sending account come first.

`disable_spellcheck` turns off [spellcheck](/Features/Spellcheck) completely, so nothing is underlined and no dictionary is downloaded. If you only want to get rid of the suggestions, use `disable_spell_suggestions`. Misspelled words stay underlined. Both are `false` by default.

`mouse_enabled` turns on [mouse support](/Features/UI#mouse-support). It's off by default, and the setup guide asks about it when you first start Matcha. If you change it in Settings, it applies at once. If you change it in the file, restart Matcha. The setup guide is skipped when [encryption](/Features/Encryption) is on, so use Settings in that case.

## Notifications

`disable_notifications` turns off desktop notifications, both for new mail and for emails the [daemon](/Features/DAEMON) couldn't send. Your mail still syncs as usual.

`silent_notifications` keeps the notifications but without the sound. On Linux, Matcha asks your notification server to stay quiet, and most of them do. The macOS menu bar helper (`matcha helper`) sends its own notifications and ignores this setting.

Both are off by default, and you'll find them in Settings → General.

## Timing and storage

`undo_delay_seconds` is how long Matcha waits before it really sends an email. The default is 5 seconds. During that time a "Message sent" notice offers `u: undo`, and pressing `u` or clicking the hint stops the email. Once it's gone, it can't be called back. Deleting, archiving and moving mail wait just as long and can be undone the same way. A value of `0` or less gives you the default.

`auto_fetch_minutes` is how often Matcha checks for mail while you're not using it. The default is 5 minutes, and a negative number such as `-1` turns it off. It updates the folder you have open, the inbox and the unread counts, but only once you haven't touched the keyboard or mouse for 30 seconds, so the list won't move while you're working in it. New mail in your inbox shows up right away without this. The extra check is there for other folders, for mail you read or deleted on another device, and for servers that can't announce new mail. In Settings it's called Fetch Mail When Idle.

`body_cache_threshold_mb` limits how much disk space Matcha uses to keep emails you've opened and those it has [downloaded ahead of time](/Features/EMAIL_MANAGEMENT#emails-that-open-at-once). The default is 100 MB. When it's full, the emails you haven't looked at for the longest time go first.

## Data Locations

Your settings and the files that go with them are in `~/.config/matcha/`:

```
config.json      accounts and settings
keybinds.json    your keyboard shortcuts
signatures/      email signatures
pgp/             PGP keys
plugins/         installed plugins
themes/          your own themes
dicts/           spellcheck dictionaries
secure.meta      only there while encryption is on
```

On Linux and other Unix systems, Matcha uses `$XDG_CONFIG_HOME/matcha/` instead if that variable is set to an absolute path. If you already have a `~/.config/matcha/`, it keeps using that until the new directory exists. macOS and Windows always use `~/.config/matcha/`.

The cache is in `~/.cache/matcha/`:

```
email_cache.json     the email list
email_bodies/        the text of emails
folder_cache.json    the folders of each account
folder_emails/       the emails in each folder
contacts.json        contacts for autocomplete
drafts.json          your drafts
locks/               stops the app and the daemon from overwriting each other
```

Matcha updates its copies of your mail whenever it starts and whenever you refresh. Emails that are gone from the server disappear from here as well. Think twice before you delete the whole directory, though: *your drafts are in there too*.

## Passwords

Passwords are stored in your system's keyring. If you write a `password` or `smtp_password` into `config.json` yourself, Matcha moves it to the keyring the next time it starts.

If the keyring is missing or locked, Matcha tells you that it couldn't store the password, and you'll have to enter it again later. A password that's already in `config.json` stays there until the keyring accepts it.

On a computer without a keyring, use a [password command](/Features/PassCmd) or turn on [encryption](/Features/Encryption).

## Encryption

You can protect your data with a password of your own. Your account passwords are then stored in the encrypted `config.json` and not in the keyring. You need a working keyring to turn encryption off again. The [encryption page](/Features/Encryption) has the details.

## Password Command

If you use a password manager such as `pass`, Matcha can ask it for your password. Set `pass_cmd` on the account, as described in [password command](/Features/PassCmd).
