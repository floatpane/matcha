# Keybinds

You can change Matcha's keyboard shortcuts. They're in a file that Matcha creates the first time it starts.

## File location

```
~/.config/matcha/keybinds.json
```

Edit it with any text editor and restart Matcha. The file is never encrypted, even if you use [encryption](/Features/Encryption).

## Default bindings

```json
{
  "global": {
    "quit": "ctrl+c",
    "cancel": "esc",
    "nav_up": "k",
    "nav_down": "j",
    "command_palette": "ctrl+k",
    "dismiss_notification": "x"
  },
  "inbox": {
    "visual_mode": "v",
    "toggle_threaded": "T",
    "toggle_unread_only": "U",
    "delete": "d",
    "archive": "a",
    "refresh": "r",
    "search": "/",
    "filter": "f",
    "open": "enter",
    "next_tab": "l",
    "prev_tab": "h"
  },
  "email": {
    "reply": "r",
    "reply_all": "R",
    "forward": "f",
    "delete": "d",
    "archive": "a",
    "toggle_images": "i",
    "load_remote_images": "I",
    "open_link": "o",
    "rsvp_accept": "1",
    "rsvp_decline": "2",
    "rsvp_tentative": "3",
    "focus_attachments": "tab",
    "apply_patch": "p",
    "send_patch": "P",
    "yank_body": "y",
    "yank_headers": "Y"
  },
  "composer": {
    "external_editor": "ctrl+e",
    "next_field": "tab",
    "prev_field": "shift+tab",
    "delete": "d",
    "spell_next": "ctrl+n",
    "spell_prev": "ctrl+p",
    "spell_accept": "tab",
    "spell_dismiss": "esc",
    "undo_send": "u"
  },
  "folder": {
    "next_folder": "tab",
    "prev_folder": "shift+tab",
    "move": "m",
    "focus_preview": "]",
    "focus_inbox": "["
  },
  "drafts": {
    "open": "enter",
    "delete": "d"
  }
}
```

## Areas

The bindings are grouped by where they work. `inbox` is the list of emails, `email` is an email you're reading, and `composer` is where you write. `folder` is for the sidebar and the split preview, and `drafts` for the list of drafts.

Keys in `global` work on every screen, so don't use them for anything else. Between the other areas there's no conflict: `d` deletes in the inbox and in an email, and that's on purpose.

One key doesn't stay in its area. `undo_send` is listed under `composer`, but it works on other screens too, for as long as a notification offers to undo something.

## Key syntax

Write letters, numbers and symbols as they are: `a`, `1`, `?`. For a capital letter, write `R` or `shift+r`. Combinations look like `ctrl+c` or `shift+tab`, and other keys go by their names: `enter`, `esc`, `tab`, `space`, `up`, `down`, `left`, `right`.

## Command palette

`ctrl+k` opens a list of commands on almost any screen. Type a few letters to narrow it down, move with the arrow keys, press `enter` to run a command or `esc` to close the list. If you've used Zed or VS Code, you'll know how this works.

It always has the commands to get around: Compose, Inbox, Drafts, Marketplace, Settings, Main menu and Quit. The rest depends on where you are. This means you don't have to remember the keys you rarely use. The help bar in the inbox only shows the most common ones for the same reason, plus any that your [plugins](/Features/Plugins) add.

Most commands do the same as their key, including keys you've changed. One example is `U` in the inbox, which shows only the unread messages of the current tab until you press it again. If there aren't enough of them to fill the screen, Matcha loads more.

The palette has a few more commands when you're reading an email:

"Open link…" (`o`) lists the links in the email with their full addresses, and `enter` opens one in your browser. This also works in the split preview.

"Load remote images" does what `I` does, for this email only. See [remote images](/Features/Images#remote-images).

"Export as…" saves the email as a file. HTML and Markdown include the headers. Plain text only has the text itself. EML is the original message, exactly as it was sent. On macOS you choose the place in the usual save dialog, elsewhere in Matcha's own file browser.

"Open in browser" saves the email as a temporary HTML file and opens it.

The palette doesn't open while you're searching or filtering, at the password prompt, in file pickers, or while you edit an account, a contact, a mailing list or a signature.

## Replying next to the original

If Matcha shows the original email beside your reply (`show_original_on_reply`), all the keys that type something go to the reply, including `[` and `]`. That way you can't delete the original by accident while you're writing.

To get to the original, press `ctrl+]` or click it. You can scroll there, show its images and download its attachments, but nothing else. For an attachment, click one first, then use the up and down arrows and `enter`. `esc` takes you back to the reply.

## Help bars show your keys

The help bars show the keys you've set. If you change `email.reply` to `q`, the bar says `q: reply`. The arrow keys are always listed, because they always work.

There are two exceptions. Settings and the smaller dialogs, such as the file picker, the login and the password prompt, don't read your config yet, so they keep the original keys.

## Mouse

With [mouse support](/Features/UI#mouse-support) on, you can click the hints in a help bar. That does the same as pressing the key, so it follows your settings too. What the mouse itself does can't be changed.

## Conflict warning

If you use a key twice in the same area, you'll see a warning on the main menu:

```
⚠ keybind conflict in inbox: key "d" used for both "delete" and "archive"
```

Only one of the two actions works until you fix it.

## What stays hardcoded

Some keys always work, so that you can still get around if something is wrong with your file. These are the arrow keys, `y` and `n` when Matcha asks you to confirm something, and `enter` in dialogs such as the file picker, the account picker and the list of folders to move an email to.

## Reset to defaults

Delete the file, and Matcha writes a new one the next time it starts:

```bash
rm ~/.config/matcha/keybinds.json
```

## Example: Emacs-style nav

```json
{
  "global": {
    "quit": "ctrl+x",
    "cancel": "esc",
    "nav_up": "ctrl+p",
    "nav_down": "ctrl+n"
  }
}
```

## Example: Single-key actions

```json
{
  "inbox": {
    "delete": "D",
    "archive": "e",
    "refresh": "g",
    "open": "enter",
    "visual_mode": "V",
    "next_tab": "n",
    "prev_tab": "p"
  }
}
```
