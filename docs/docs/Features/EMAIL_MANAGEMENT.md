# Email Management

![settings](../assets/features/settings.png)

This page is about reading mail and keeping it in order. For the keys, see [usage](/usage).

## Finding your way around

Matcha shows all the emails in a folder, so you can scroll back to the very first one. It remembers the list between starts and looks for new mail in the background. Press `r` if you want it to check right now.

To find something, filter the list with `f` or search the mail server with `/`. The search can look for words, senders, dates and sizes. See [search](/usage#search).

If you have several accounts, each has its own tab. You can also [group emails into conversations](/Features/THREADED_VIEW) or [read them next to the list](/Features/SPLIT_VIEW).

## Rich Email Viewing

Emails written in HTML are shown with their formatting, as far as a terminal allows, and plain-text emails can contain Markdown. Matcha also copes with the odder things that turn up in real mail: old character sets such as Windows-1252, GB2312 and ISO-2022-JP, encoding mistakes made by the sender, and texts that are split into pieces around pictures and files.

## Emails That Open at Once

When you open a folder, Matcha downloads the 10 newest unread emails in the background, one after the other, so they open without a wait. It does the same with mail that arrives while the folder is open, and stops when you leave the folder. This works with IMAP accounts.

These emails stay unread until you open them, and the senders can't tell that anything was downloaded. [Remote images](/Features/Images#remote-images) only load in an email you've opened.

Some emails are left out. Signed and encrypted ones ([PGP](/Features/PGP) and [S/MIME](/Features/SMIME)) wait until you open them, because reading them may mean asking for your PIN or looking up the sender's key. To save data, Matcha also skips emails with more than 256 KB of text and images, and only downloads attachments when you ask for them.

## Actions

### Replying

`r` answers an email and quotes the original as text. If you reply to an email you sent yourself, the reply goes to the people you sent it to, not back to you.

For accounts with Catch-All turned on, a reply comes from the address on your domain that the email was sent to. If your usual address is among the recipients, or if none of them is on your domain, Matcha uses your usual address.

### Deleting and archiving

`d` deletes an email and `a` archives it. On IMAP accounts, deleted mail goes to the trash. If you delete it there, *it's gone for good*.

If your server doesn't have a trash, archive or sent folder, Matcha creates one the first time it needs it. Emails that another program has marked as deleted but not removed yet are hidden.

### Attachments

Press `tab` in an email to get to the attachments and `enter` to download one. It's saved in your Downloads folder and opened. If there's already a file with that name, the new one gets a number, so nothing is overwritten.

The list also shows attached emails, pictures and calendar files that the sender didn't give a name, and files inside encrypted emails.
