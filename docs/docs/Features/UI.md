# User Interface

Matcha features a modern terminal interface built for efficiency and aesthetics. Most screens are built from the same parts: rounded panels with a title in the top border, lists where `▌` marks the selected row, and a help bar of key hints along the bottom of the screen.

Colors come from your [theme](/Features/Themes), and primary text keeps your terminal's own text color. Theme colors that wouldn't read on your terminal's background, such as pale grays on a light terminal, are adjusted to suit it. When the theme leaves out the optional `border`, `selection_bg` and `hover_bg` colors, Matcha works them out from the theme and the background (see [Optional Colors](/Features/Themes#optional-colors)).

## Key Features

- **🎨 Beautiful TUI**: Clean, modern, customizable terminal interface built with Bubble Tea, with a consistent look across screens.
- **⌨️ Vim-like Keybindings**: Efficient keyboard navigation (`j/k`, `h/l`, etc.) that you can remap in [`keybinds.json`](/Features/Keybinds).
- **🖱️ Mouse Support**: Optional clicks, hover highlights, wheel scrolling and draggable scrollbars. See [Mouse Support](#mouse-support).
- **📱 Responsive Design**: Adapts to your terminal window size. On small terminals the logo, extra columns and panel borders make room for the content.
- **🎯 Focus Management**: The focused pane has an accent-colored border, and `▌` marks the selected row.
- **📑 Tabbed Interface**: With several accounts, tabs above the inbox switch between **All Accounts** and each account.
- **🎭 Styled Elements**: Unread mail is bold, read mail is muted, and warnings and errors stand out in their own colors.
- **💬 Contextual Help**: The help bar along the bottom of each screen shows the main keys that work there. With [mouse support](#mouse-support) on, you can click most of them.

## Screens

::: tip
The icons in Matcha's menus, lists, composer, help bars and notifications come from Nerd Fonts. Use a Nerd Font in your terminal to see them.
:::

### Main Menu

The main menu shows, from the top:

- The Matcha logo, with your account's name and address (or how many accounts you have) under it.
- Notices, such as a [keybind conflict](/Features/Keybinds#conflict-warning) or a new version with the `matcha update` command that installs it.
- A card titled "What would you like to do?" with **View Inbox**, **Compose Email**, **Drafts** (only when you have saved drafts), **Plugin Marketplace** and **Settings**. Each entry shows its number at the right edge: press the number to open it, or move with `↑/↓` and press `enter`.

### Inbox

Each email takes one row: sender, subject and date, plus the account on the **All Accounts** tab. When the list is narrow, dates get shorter: `8h` instead of `8 hours ago`, and older emails show just the day and month in your date format, such as `15/11`, plus the year for emails from earlier years. With **Settings** → **General** → **Detailed Dates** on, dates stay in full. The date and account columns make way for the subject when space runs out.

- **Marks**: unread emails are bold and marked `●`, and emails picked in [visual mode](/usage#visual-mode-multi-select) are marked `✓`.
- **Borders**: the list's top border shows the folder name and, on the right, the number of emails and, when they apply, the unread count, the active filter, `threaded` and how many emails are picked. The bottom border shows your position, such as `12/250`.
- **Tabs**: with several accounts, tabs above the list switch between accounts and, when there is room, show their unread counts.
- **Folders**: unless the terminal is very narrow, a sidebar on the left lists the account's folders with their unread counts. With several accounts, **All Accounts** lists the folders of all of them and adds up their counts.
- **Threads**: in [threaded view](/Features/THREADED_VIEW), a conversation with more than one email takes one row that starts with `▸` and ends with its number of emails, such as `▸ Lunch plans (3)`. Press `enter` on it to show its emails, each marked `↳`, under a `▴ Close thread (3)` row. Single emails look as usual.
- **Preview**: with [split view](/Features/SPLIT_VIEW), the email you open appears in a preview pane beside the list, or below it when **Settings** → **General** → **Split Pane Orientation** is **Vertical**. The pane shows the email's subject in its top border. The help bar's `switch pane` key moves the focus between the list and the preview.

### Email Reader

The email reader shows, from the top:

- **Header**: the subject, the sender and the recipients, then the date and how long ago it was. Badges after the date show the [S/MIME](/Features/SMIME) or [PGP](/Features/PGP) status (such as `✅ PGP verified` or `⚠ PGP unverified`), a git patch (`📮 patch`) and the number of attachments (`📎 2`).
- **Calendar invite**: a [calendar invite](/Features/CALENDAR) appears as a card with the event's details and the keys that answer it.
- **Body**: the message itself, with a scrollbar at the right edge when it is longer than the screen. An email without any text, such as a scan sent as a PDF, says `(no text)`.
- **Attachments**: press `tab` to move into the list and `enter` to download one.
- **Help bar**: the keys for this email, such as `r: reply` and `d: delete`, on up to two rows.

On short terminals the help bar, the header and the attachment list shrink to one line each, and the invite card is hidden if needed, to leave the body a few rows.

### Composer

The composer is a bordered card that fills the screen above its help bar, at most 110 columns wide and centered on wider terminals. On terminals narrower than 60 columns or shorter than 14 rows it fills the screen without a border.

- **Title**: says what you are writing (**Reply**, **Forward** or **New message**), with the address you send from at the top right.
- **Fields**: From, To, Cc, Bcc and Subject come first, with their labels on the left. A field with an invalid address shows its label in the `danger` color and the error under it.
- **Links**: while Cc and Bcc are hidden, a `Cc · Bcc` link at the end of the To row shows them when you click it. With several accounts, a `⇄ switch` link on the From row opens the account picker when you click it.
- **Body**: fills the rest of the card. Your signature is folded into one line under it and opens into a small editor when you focus or click it.
- **Attachments row**: under the signature, a row lists your attachments (name and size), a `+ Attach` button that opens the file picker, and the **Sign** and **Encrypt** toggles for [PGP](/Features/PGP) and [S/MIME](/Features/SMIME) when they are available, marked `✓` when on and `○` when off.
- **Send**: the help bar and the **Send** button share the row under the card.
- **Tips**: the tip for the focused field is in the card's bottom border unless **Settings** → **General** → **Hide Contextual Tips** is on.
- **Dialogs**: questions, such as whether to exit and save the draft, open as small dialogs over the dimmed form.

With **Settings** → **General** → **Show Original on Reply** on, a reply shows the email you are answering in a pane beside it, with the email's subject in the top border (**Original message** when it has none). The reply's card fills its side, and the original's pane ends on the same row as the card. When **Split Pane Orientation** is **Vertical**, the original goes under the reply instead. Press `ctrl+]` to move between the two.

### Settings and Lists

Settings has two panels: the categories on the left (**General**, **Accounts**, **Theme**, **Mailing Lists**, **App Encryption**, **Plugins** and **Contacts**) and a preview of the selected page on the right.

- Press `enter` or `→` to step into the page.
- On/off options are switches (`● ON` / `○ OFF`). On the **General** page, the tip for the selected option appears under the list unless tips are hidden.
- Drafts, the Plugin Marketplace and the file pickers share this look: a titled panel, `▌` on the selected entry, and your position in the bottom border.
- Questions such as "Delete this draft?" open a small panel with **Yes** and **No** buttons, and `y` and `n` answer them too.

### Forms and Prompts

Adding or editing an account opens a card with labeled fields:

- Under a short description, the first field picks the protocol: a button for each of `imap`, `jmap`, `pop3` and `maildir`, or a compact `‹ imap ›` control on narrow terminals.
- While that field is focused, `←/→` changes the protocol, and the fields below change to match.
- When there is room, a tip for the focused field appears at the bottom of the card, below a divider, unless tips are hidden.

The contact, mailing list and signature editors use the same kind of card. With [app encryption](/Features/Encryption) on, Matcha starts with a password prompt under its logo.

The first time you start Matcha with an account set up, a setup guide:

- introduces Matcha's features,
- on macOS offers the menu bar helper, and on macOS and Linux the `mailto:` redirect,
- walks you through a demo inbox,
- asks whether to turn on [mouse support](#mouse-support).

The dots under the guide's card show your progress: `●` is the current step, `◉` a step you finished and `○` a step still to come.

### Command Palette

Press `ctrl+k` to open the [command palette](/Features/Keybinds#command-palette) in the middle of the screen. The screen behind it is dimmed while it is open. Type to filter the commands, press `enter` to run one, or `esc` to close the palette.

### Notifications

Errors, confirmations and plugin messages appear as small boxes in the top-right corner, stacked when there are several. They stay on top of everything, the command palette included, and go away by themselves after a few seconds.

- Most of them show an `x: close` hint: press `x` or click the hint to close one sooner.
- After you send, delete, archive or move email, a notice such as **Message sent** offers `u: undo` for a few seconds (see `undo_delay_seconds` in [Configuration](/Configuration)). Press `u` or click the hint to undo.
- If the mail server does not answer when an email is to be deleted, archived or moved, a notice says that Matcha will do it later. The email stays off the list, and Matcha tries again when it next fetches the folder, three times in all, and once more when you quit. Press `u` to put the email back instead. If the last try fails too, or if the server refuses, the email comes back and a notice gives the reason.
- When you quit, Matcha first finishes the removals and the emails that are on their way. Press `ctrl+c` again to quit at once: an email that was not sent stays in your drafts. If you close the terminal window, Matcha saves the email you are writing in your drafts and finishes the rest for up to five seconds.

The two keys are `global.dismiss_notification` and `composer.undo_send` in [`keybinds.json`](/Features/Keybinds). They do nothing while you type in a text field.

## Mouse Support

Mouse support is off until you turn it on. With it on, you can click, scroll and drag in Matcha, and every key works as before.

### Turning It On

- **Setup guide**: the first time you start Matcha with an account set up, the setup guide asks. Press `y` to enable the mouse or `n` to stay keyboard only. With [app encryption](/Features/Encryption) on, Matcha skips the setup guide, so use **Settings** instead.
- **Settings**: open **Settings** → **General** and switch **Mouse Support** on. The change takes effect immediately and is saved. With app encryption on, the saved setting applies each time you unlock Matcha.
- **Configuration file**: add `"mouse_enabled": true` to `~/.config/matcha/config.json` (see [Configuration](/Configuration)). Changes to the file apply the next time you start Matcha.

### What You Can Do

- **Hover**: rows, tabs, folders, buttons, links and key hints light up under the pointer. Rows use the theme's `hover_bg` color. Hovering never changes the selection, except in the command palette, where the highlight follows the pointer. Pressing a key hides the highlight until you move the mouse again.
- **Click key hints**: a hint that lights up under the pointer can be clicked, and the click does exactly what pressing its key does, including keys you remapped. A hint that names two keys for the same action, such as `esc/tab: back to email body`, presses the first one. These hints never light up and can't be clicked:
  - hints for moving around, such as `↑/↓: navigate`, `←/→: accounts` and the composer's `tab/shift+tab: navigate`,
  - the main menu's `1-5: jump`, since a click can't tell which number you mean,
  - plain notes, such as the composer's `Markdown/HTML`.
- **Click and double-click**: in lists, such as the inbox, drafts, the marketplace, the file pickers and the lists in Settings, a click selects an entry and a double-click does what `enter` does. On the main menu, the Settings categories, the folder sidebar and the account tabs, a single click is enough.
- **Wheel**: the wheel scrolls the pane under the pointer, even when another pane has the focus. In the inbox it scrolls the list and keeps the selected email unless it would leave the screen, and it loads more emails when you reach the end. The folder sidebar and the search results scroll without changing anything. In menus and other lists the wheel moves the selection.
- **Scrollbars**: lists and panes that hold more than fits, such as the inbox, the preview, the composer's body and the command palette, show a scrollbar in their right border. The full-screen email reader shows it at the right edge of the screen. Click the scrollbar to jump there, or drag its handle (the heavy `┃`), which turns the accent color under the pointer.
- **Buttons and dialogs**: **Send**, **Yes**/**No** and other buttons can be clicked. A click outside the command palette, the search box, the move or jump folder lists, or one of the composer's dialogs closes it like `esc`.

### Screen by Screen

| Screen | With the mouse |
| ------ | -------------- |
| Main menu | Click an entry to open it. The wheel moves the selection. |
| Inbox | Click an email to select it and double-click to open it. Click a tab to switch accounts. In visual mode, a click moves the end of the selection. |
| Folder sidebar | Click a folder to open it. The wheel scrolls the folders without switching. |
| Split view | Click the list or the preview to focus it. In the preview, attachments, key hints and the scrollbar work as in the email reader. |
| Search | Click a result to show the results with that email selected. The wheel scrolls the results. |
| Email reader | Click an attachment to select it and double-click it to download it. Click elsewhere to go back to the body. The wheel scrolls the message. |
| Composer | Click a field to focus it, or click in the body to place the cursor. Click `Cc · Bcc`, `⇄ switch`, `+ Attach`, **Send**, the signature line, or a **Sign** or **Encrypt** toggle. Point at an attachment and click its `✕` to remove it. Click a contact, spelling or emoji suggestion to accept it. |
| Reply with the original | With **Show Original on Reply** on, click the reply or the original email to focus it. The original's attachments and scrollbar work as in the email reader. The wheel scrolls the side under the pointer. |
| Settings | Click a category or its preview to open it. Click a list entry to select it and double-click to activate it. A single click flips a switch or picks an option. The wheel over the categories moves between them. |
| Command palette | Point at a command and click to run it. The wheel moves the selection. |
| Move or jump to folder | Click a folder to select it, then click it again to confirm. The wheel moves the selection. |
| Forms | Click a field to focus it and a protocol to pick it. In the contact editor, click a suggestion to accept it. |
| Notifications | Click `x: close` to close one or `u: undo` to undo. A click on a notification never reaches what is under it. |

### Pointer Shapes

Some terminals let applications change the mouse pointer (the OSC 22 escape sequence). In those, the pointer becomes a hand over most things you can click and a text cursor over the composer's text fields. Other terminals ignore the request and keep their usual pointer. Matcha restores the default pointer when it quits.

::: tip Selecting text
With mouse support on, Matcha receives your clicks and drags, so the terminal's own text selection doesn't start. Many terminals still let you select text while you hold `Shift`. Some use another key, so check your terminal's documentation, or turn mouse support off in **Settings** → **General**.
:::
