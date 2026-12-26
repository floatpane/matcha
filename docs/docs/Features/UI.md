# User Interface

This page goes through Matcha screen by screen. You don't have to read it to use Matcha, but it's a good place to look if you wonder what a symbol means or whether something can be clicked.

Most screens work the same way. Lists and emails are in panels with a title at the top, `▌` marks the selected row, and the panel that has the focus has a colored border. The bar at the bottom shows the most important keys. If the terminal is small, Matcha leaves out the logo, some columns and the borders, so there's more room for your mail.

The colors come from your [theme](/Features/Themes), and normal text has the color you've set in your terminal. If a color would be hard to read on your background, Matcha adjusts it.

Matcha uses icons from Nerd Fonts. If you see empty boxes in their place, set your terminal to a Nerd Font.

## Screens

### Main Menu

At the top is the logo, with your name and address below it, or the number of accounts if you have several. If there's something you should know, such as a new version or a [conflict between your keys](/Features/Keybinds#conflict-warning), it's shown next.

Below that is the menu: View Inbox, Compose Email, Drafts, Plugin Marketplace and Settings. Drafts is only there if you have any. Press the number at the end of a row to open it, or use the arrow keys and `enter`.

### Inbox

Every email has a row with the sender, the subject and the date. Unread emails are bold and have a `●`. On the All Accounts tab, you also see which account an email belongs to.

If there isn't much room, dates get shorter, so "8 hours ago" becomes `8h`, and older emails only show the day and month. After that, the date and the account make way for the subject. If you'd rather always have full dates, turn on Settings → General → Detailed Dates.

The top border of the list has the name of the folder and the number of emails. It also shows how many are unread, whether a filter is on and how many emails you've [selected](/usage#visual-mode-multi-select). The bottom border tells you where you are, for example `12/250`.

If you have several accounts, they're in tabs above the list, with their unread counts if there's room. The folders are on the left, unless the terminal is very narrow. All Accounts shows the folders of all your accounts and adds up the unread emails.

In [threaded view](/Features/THREADED_VIEW), a conversation is a single row such as `▸ Lunch plans (3)`, and `enter` opens it. In [split view](/Features/SPLIT_VIEW), emails open beside the list or below it.

### Email Reader

The subject, the sender, the recipients and the date are at the top. After the date you can see whether the email was signed or encrypted with [S/MIME](/Features/SMIME) or [PGP](/Features/PGP), whether it's a git patch, and how many attachments it has.

If the email is a [calendar invite](/Features/CALENDAR), the event comes next, with the keys to answer it. Then comes the text, with a scrollbar if it's longer than the screen. Emails without any text, such as a scan sent as a PDF, say `(no text)`.

The attachments are below the text. Press `tab` to get there and `enter` to download one.

If the terminal is very low, the top, the attachments and the help bar shrink to one line each, and the invite is hidden if that isn't enough.

### Composer

At the top it says whether you're writing a new message, a reply or a forward, and which address you're sending from. Then come the fields for the sender, the recipients and the subject. If an address isn't valid, its field turns red and tells you what's wrong.

Cc and Bcc are hidden at first. You can bring them up from the command palette or by clicking `Cc · Bcc` at the end of the To row. If you have several accounts, there's a `⇄ switch` on the From row that you can click to choose another one.

The rest is for your text. Your signature is folded into one line below it. Go there or click it if you want to change it for this email.

The next row has your attachments, the `+ Attach` button and, if you've set up [PGP](/Features/PGP) or [S/MIME](/Features/SMIME), the switches for signing and encrypting. `✓` means on and `○` means off. The Send button is at the very bottom, next to the help bar.

Matcha shows a tip for the field you're in. When you know your way around, you can turn on Settings → General → Hide Contextual Tips.

When you reply, you can have the original email next to your text. Turn on Settings → General → Show Original on Reply. If Split Pane Orientation is set to Vertical, the original is below your reply. `ctrl+]` moves between the two.

### Settings and Lists

The categories are on the left: General, Accounts, Theme, Mailing Lists, App Encryption, Plugins and Contacts. On the right you see what's in the selected one. Press `enter` or the right arrow to go there. In General, a tip below the list explains the selected option. When you select your signature there, or an account with its own signature in Accounts, you also see what it looks like in an email.

The drafts, the marketplace and the file pickers look much the same. When Matcha asks you something, such as "Delete this draft?", you can answer with `y` or `n` or use the buttons.

### Forms and Prompts

When you add an account, the first field is the protocol: `imap`, `jmap`, `pop3` or `maildir`. Change it with the left and right arrows, and the fields below change with it. The forms for contacts, mailing lists and signatures work in the same way.

If you use [app encryption](/Features/Encryption), Matcha asks for your password before it shows anything.

The first time you start Matcha with an account, a short guide shows you around in a demo inbox and asks whether you want to use the mouse. On macOS and Linux it also offers to make Matcha the program that opens `mailto:` links, and on macOS it offers a helper for the menu bar.

### Command Palette

`ctrl+k` opens a list of everything you can do on the current screen. Type to search it, press `enter` to run a command or `esc` to close it. There's more about it under [keybinds](/Features/Keybinds#command-palette).

### Notifications

Errors, confirmations and messages from plugins appear in the top right corner and go away after a few seconds. Press `x` to close one sooner.

After you send, delete, archive or move an email, you can press `u` to undo it while the notification is there. You can [set how long that is](/Configuration#timing-and-storage). Neither key does this while you're typing in a text field, and you can [change both](/Features/Keybinds).

If the mail server doesn't answer when you delete, archive or move an email, Matcha takes the email off the list and tries again later. It tries three times, when it next fetches the folder, and once more when you quit. Until then, `u` brings the email back. If all of that fails, or if the server says no, the email returns to the list and a notification tells you why.

When you quit, Matcha first finishes what it's doing. If you can't wait, press `ctrl+c` again. An email that hasn't been sent by then stays in your drafts. If you close the terminal window instead, Matcha saves what you're writing as a draft and takes up to five seconds to finish the rest.

## Mouse Support

You can use Matcha with a mouse as well. This is off unless you turn it on, and all the keys keep working.

### Turning It On

The guide you see on the first start asks about it. Later, you can change it in Settings → General → Mouse Support, and it works right away.

You can also add `"mouse_enabled": true` to your [config](/Configuration) and restart Matcha. If you use app encryption, Matcha skips the guide, so turn it on in Settings.

### What You Can Do

Anything that can be clicked lights up when you point at it. In lists, a click selects a row and a double-click opens it. The main menu, the folders, the tabs and the categories in Settings only need a single click.

The hints in the help bar can be clicked too, and do the same as their key. If a hint has two keys, as in `esc/tab: back to email body`, you get the first one. Some hints only describe how to move around, such as `↑/↓: navigate`, or are just a note. Those don't light up.

The wheel scrolls whatever is under the pointer, even if the focus is somewhere else. In the inbox, the selected email stays selected until it's off the screen, and more emails load when you get to the end. In menus and most other lists, the wheel moves the selection.

You can click a scrollbar to jump to a place or drag its handle. To close the command palette, the search or a dialog, click somewhere next to it.

### Screen by Screen

Most of it works as you'd expect. These are the things you may not find on your own.

In the inbox, if you're selecting several emails, a click extends the selection up to that row. Scrolling over the folders doesn't open any of them.

When you search, click a result to go to the list of results with that email selected.

In an email, click an attachment to select it and double-click to download it. A click anywhere else takes you back to the text. The split preview and the original next to a reply work the same way.

In the composer, click in the text to put the cursor there. To remove an attachment, point at it and click the `✕`. Suggestions for contacts, spelling and emoji can be clicked as well.

In Settings, one click is enough to flip a switch or pick an option.

When you move an email, click the folder once to select it and again to confirm.

A click on a notification never reaches what's underneath, so you can't hit something by accident.

### Pointer Shapes

In some terminals, the pointer turns into a hand over things you can click and into a text cursor over text fields. This needs a feature called OSC 22. If your terminal doesn't have it, the pointer stays the way it is.

### Selecting text

With mouse support on, dragging no longer selects text in your terminal, because Matcha gets the clicks. In many terminals you can still do it while holding `shift`. If that doesn't work, look for the right key in your terminal's documentation. When you only want to copy an email, `y` is quicker.
