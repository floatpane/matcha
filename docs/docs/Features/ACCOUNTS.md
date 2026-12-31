# Account Management

You can use as many email accounts in Matcha as you like. Each one gets its own tab above the inbox, and the All Accounts tab shows them together. Switch between tabs with the left and right arrows or `h` and `l`. To add, edit or remove an account, go to Settings → Accounts.

In the account form, `tab` and `shift+tab` move between the fields, and `enter` on the last one saves the account. `esc` leaves without saving, but asks first if you've changed something. Your password is never shown there. When you edit an account, the empty field says whether one is saved, and leaving it empty keeps it.

## Supported Email Providers

Matcha works with any provider that supports IMAP and SMTP, and also with JMAP, POP3 and local Maildir folders.

### Built-in Presets

For Gmail, iCloud and Outlook, Matcha already knows the servers, so you only pick the provider. These are the ones it uses for the first two:

```
Gmail     imap.gmail.com:993      smtp.gmail.com:587
iCloud    imap.mail.me.com:993    smtp.mail.me.com:587
```

For everything else, choose `custom` and enter the servers yourself. Your provider's help pages will have them.

POP3 and Maildir can only receive mail, so those accounts send through the SMTP server you enter for them. If you only want to read a Maildir, leave the SMTP fields empty. JMAP accounts send through their JMAP server, unless you set an `smtp_server` for them in the [config](/Configuration).

### Using Gmail or iCloud

Neither of them lets you log in with your normal password. For iCloud you need an app-specific password, which is a separate password just for Matcha. Gmail can use one of those as well, but signing in through the browser is the better choice there. The guides for [Gmail](/setup-guides/gmail) and [iCloud](/setup-guides/icloud) show you how, and there's one for [Outlook](/setup-guides/outlook) too.

## Where your password is kept

Your password stays on your computer, in the system's keyring. If you'd rather use a password manager, see [password command](/Features/PassCmd).
