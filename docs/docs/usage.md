---
title: Usage
sidebar_position: 3
---

# Usage

## First Launch

The first time you start Matcha, it asks for an email account. Have your address and password ready. Gmail and iCloud don't accept your normal password here, so follow the [Gmail](/setup-guides/gmail) or [iCloud](/setup-guides/icloud) guide first. [Outlook](/setup-guides/outlook) has a guide as well. For any other provider, choose `custom` and enter its mail servers.

## Keyboard Shortcuts

These are the default keys. You can [change most of them](/Features/Keybinds). The bar at the bottom of each screen shows the ones you're most likely to need there, and `ctrl+k` opens a searchable list of commands.

### Main Menu

Move with the arrow keys or `j` and `k`, and press `enter` to open an entry. You can also press the number next to it. `ctrl+c` quits.

### Inbox View

```
up/down, j/k       move through the emails
left/right, h/l    switch between accounts
enter              open the email
/                  search
f                  filter the list
r                  refresh
d                  delete
a                  archive
v                  select several emails
[ and ]            move between the list and the preview
esc                back to the main menu
```

The brackets only do something when [split view](/Features/SPLIT_VIEW) is on.

#### Search

`/` searches the folder you're in, on the mail server. It finds emails that contain all of your words, whether they're in the subject, the sender, the recipients or the text. Put words in quotes to find them as a phrase.

To look in one place only, put its name in front: `from:alice`, `to:bob`, `subject:invoice` or `body:"rent is due"`. You can also search by date and size. `since:2026-01-31` finds mail that arrived on that day or later, `before:2026-01-31` finds mail from before it, and `larger:1048576` finds emails bigger than that many bytes.

All of these can be combined:

```
from:alice subject:"quarterly report" budget
```

On the All Accounts tab, Matcha searches every account that has the folder and tells you which ones couldn't be searched. POP3 accounts have no search.

#### Visual Mode (Multi-Select)

To do something with several emails at once, press `v`. The email you're on is selected, and moving up or down extends the selection, much like visual mode in Vim. Then press `d` to delete the selected emails, `a` to archive them, or `m` to move them to a folder. `v` or `esc` leaves visual mode.

Selected emails are highlighted and have a check mark, and the top border of the list shows how many there are. All of them have to belong to the same account. Visual mode isn't available while you're searching or filtering.

### Email View

```
up/down, j/k       scroll
r                  reply
d                  delete
a                  archive
i                  show or hide images
tab                go to the attachments
esc                back to the inbox
```

`esc` also works while an email is still loading.

### Attachment View (when focused)

Move through the attachments with the arrow keys or `j` and `k`. `enter` downloads one and opens it. `tab` or `esc` takes you back to the text.

### Composer

`tab` and `shift+tab` move between the fields. What `enter` does depends on where you are: on From it lets you pick another account, on `+ Attach` it opens the file picker, and on Send it sends the email.

While you type in the To field, Matcha suggests contacts. Move through them with the arrow keys.

`esc` leaves the composer and saves a draft. It asks first, and `y` confirms.

## CLI Commands

Some things work straight from the shell, without opening the interface. The [CLI page](./Features/CLI.md) covers the commands in full. These are the ones you're most likely to need.

### Send Email

```bash
matcha send --to user@example.com --subject "Hello" --body "Hi there"
```

You can use this in scripts, or let an [AI agent](./Features/AI_AGENTS.md) use it.

### Update

```bash
matcha update
```

This looks for a newer version and installs it the same way you installed Matcha, for example through Homebrew or Snap.

### Gmail OAuth2

If your Gmail account signs in through the browser, these commands manage its access:

```bash
matcha gmail auth <email>     # sign in
matcha gmail token <email>    # print a fresh access token
matcha gmail revoke <email>   # revoke the stored tokens
```
