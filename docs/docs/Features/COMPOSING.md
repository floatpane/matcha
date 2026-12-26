# Composing Emails

![composer](../assets/features/compose_email.png) ![Empty Composer](../assets/features/compose_empty.png)

Choose Compose Email in the main menu to write a new email, or press `r` in an email to answer it. If you have several accounts, press `enter` on the From field to pick the one you want to send from.

## Recipients

Separate addresses with commas or semicolons. Names are fine too, so you can paste something like this:

```
Doe, Jane <jane@example.com>; bob@example.com
```

As you type, Matcha suggests people from your [contacts](/Features/CONTACTS).

## Writing the text

You write in Markdown. Matcha sends the email both as HTML and as plain text, so it's readable in any mail program. Your line breaks stay where you put them.

HTML tags work as well. Anything else in angle brackets, such as `<your-name>`, is sent as you typed it.

If you'd rather write in your own editor, press `ctrl+e`. Matcha also has a [spellcheck](/Features/Spellcheck).

## Images and attachments

To put a picture in the text, write `![description](path/to/image.png)`. If Matcha can't read the file, it doesn't send the email, so you won't send one with a missing picture by accident.

To attach a file, move to `+ Attach` under the text and press `enter`. That opens a file picker.

## Replies

Replies carry the information that mail programs need to keep a conversation together, so yours show up in the right place for everyone.

## Drafts

Matcha saves what you write as a [draft](/Features/DRAFTS) while you're writing it. If you change your mind after sending, you have a few seconds to press `u` and [stop the email](/Configuration#timing-and-storage).
