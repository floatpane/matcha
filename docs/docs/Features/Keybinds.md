# Keybinds

Matcha lets you remap every keyboard shortcut. Bindings live in plain JSON at `~/.config/matcha/keybinds.json` and are written automatically the first time you launch the app.

## File location

```
~/.config/matcha/keybinds.json
```

Plain text, not encrypted. Edit with any text editor. Restart matcha to apply changes.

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

## Command palette

Press `command_palette` (`ctrl+k` by default) on almost any screen, the composer
included, to bring up a searchable command palette — the same idea as Zed or
VS Code. Start typing to fuzzy-filter, `↑`/`↓` to move, `enter` to run,
`esc` to dismiss. The palette opens in the middle of the screen, and the screen
behind it is dimmed until it closes.

The palette lists the global navigation commands (Compose, Inbox, Drafts,
Marketplace, Settings, Main menu, Quit) plus the actions for whatever view you
opened it from (reply/forward/delete/archive in an email; refresh/search/filter/
toggle threaded/toggle unread-only/delete/archive in the inbox). Each of these view actions replays
its keybinding, so it always matches whatever you've configured — and you can
rely on the palette for less-common actions instead of memorizing every key.

In the inbox or a folder, press `U` to show only unread messages in the current
account tab. Press it again to show all messages. Matcha loads additional pages
when the first page does not contain enough unread messages to fill the view.

When viewing an email, the palette also includes:

- **Open link…** (`o`) — lists the email's web links, each with its full address;
  type to filter, `enter` opens the chosen one in the system's browser. Also
  offered for the email in the split preview.
- **Load remote images** — fetches remote content for the current message only.
- **Export as…** — opens a second palette to choose the format, then exports the
  email with full headers and metadata. Opens a system save dialog on macOS, or
  a TUI file browser on other platforms. The format choices are:
  - **Export as HTML** — a self-contained HTML file.
  - **Export as Markdown** — a Markdown file.
  - **Export as plain text** — only the readable body as a `.txt` file, without
    headers. An HTML-only email is converted to text.
  - **Export as EML** — the original RFC822 message verbatim as an `.eml` file,
    with all headers and body content unchanged.
- **Open in browser** — saves the original email as HTML to a temporary file and
  opens it in the system's default browser.

The palette doesn't open in the account form, the contact, mailing list and
signature editors, the password prompt and the file pickers, or while you search
or filter the inbox.

Because the palette covers them, the inbox's help bar stays intentionally short —
it shows only moving, opening, filtering, folder, pane and account switching,
going back, a `commands` hint for the palette, and any inbox keys your
[plugins](/Features/Plugins) add. Every other action (visual mode, threaded
toggle, delete, archive, refresh, search, move to folder, …) is one `ctrl+k`
away. The keys themselves still work even when they're not printed on the bar.

## Areas

| Area       | Where it applies                                         |
| ---------- | -------------------------------------------------------- |
| `global`   | Quit, cancel, vertical navigation, command palette, closing [notifications](/Features/UI#notifications) — everywhere |
| `inbox`    | Email list view (visual select, delete, archive, tabs)   |
| `email`    | Single-email view (reply, forward, RSVP, attachments)    |
| `composer` | New email / reply / forward editor. Its `undo_send` key also works on other screens: it undoes a send, delete, archive or move while the notification offers it |
| `folder`   | Folder sidebar + split-pane preview                      |
| `drafts`   | Draft list                                               |

The same key can appear in different areas without conflict — `d` is delete in both `inbox` and `email`, that's intentional. Conflicts only matter within one area. Keys in `global` work on every screen, though, so don't give them to an action in another area.

When the original email is shown next to a reply (`show_original_on_reply`), the
composer keeps every printable key — including `[` and `]` — so typing can never
trigger an action on the original message. Press `ctrl+]` (or click a pane) to
move focus between the reply and the original. In the original you can only
scroll, show or load images, and download attachments: click an attachment
first, then use `↑`/`↓` and `enter`. Press `esc` to go back to the reply.

## Key syntax

Standard [bubbletea](https://charm.land/bubbletea) key strings:

| Form              | Examples                          |
| ----------------- | --------------------------------- |
| Single character  | `a`, `1`, `?`                     |
| Shifted letter    | `R` (or `shift+r`)                |
| Modifier + key    | `ctrl+c`, `ctrl+e`, `shift+tab`   |
| Named key         | `enter`, `esc`, `tab`, `space`    |
| Arrow             | `up`, `down`, `left`, `right`     |

## Help bars show your keys

Every bottom help bar is rendered from the active `keybinds.json`, so a remapped binding shows up in the help text after the next restart. Remap `email.reply` to `q` and the email view prints `q: reply` instead of `r: reply`.

Arrow keys stay printed next to remapped navigation (`↑/↓/p/n`) because they always work, and translated help strings are built from the same bindings, so non-English users see their own keys too.

Two places still document the built-in keys, because those handlers don't read config yet: the settings panes and the modal pickers (file picker, login, password prompt).

## Mouse

With [mouse support](/Features/UI#mouse-support) turned on, a key hint in a help bar can be clicked when it lights up under the pointer. The click presses that hint's key, so it follows your `keybinds.json` just like the keyboard. Clicks, the wheel and scrollbar drags themselves can't be remapped; `keybinds.json` only covers keys.

## Conflict warning

If two actions inside the same area share a key, matcha shows a warning on the main menu, between the logo and the menu:

```
⚠ keybind conflict in inbox: key "d" used for both "delete" and "archive"
```

The warning stays until you fix the binding. Until then, the shared key runs only one of the two actions.

## What stays hardcoded

A few keys are never read from config — they exist as universal fallbacks:

- Arrow keys (`up`, `down`, `left`, `right`) — always navigate
- `y` / `n` on confirmation prompts
- `enter` inside modal pickers (file picker, account picker, move-to-folder)

This means even an empty or broken `keybinds.json` still leaves the app navigable.

## Reset to defaults

Delete the file:

```bash
rm ~/.config/matcha/keybinds.json
```

Next launch writes a fresh default file.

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
