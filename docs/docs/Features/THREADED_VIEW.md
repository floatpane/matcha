---
title: Threaded View
sidebar_position: 13
---

# Threaded Conversation View

Matcha can group an email and its replies into one conversation. An inbox with 200 emails might then be a list of 30 conversations, which is a lot easier to look through.

## Enabling threaded view

To turn it on everywhere, go to Settings → General and switch on Threaded Conversation View, or add this to `~/.config/matcha/config.json`:

```json
{
  "enable_threaded": true
}
```

To change it for one folder only, press `T` in that folder. Matcha remembers this for next time. The key is called `inbox.toggle_threaded` in `keybinds.json`, if you want a different one.

## Using threaded view

A conversation takes up one row. It starts with `▸` and ends with the number of emails in it, such as `▸ Lunch plans (3)`. Emails without replies look the way they always do.

Press `enter` to open the conversation and see its emails, each marked with `↳`. Press `enter` on an email to read it, or on the `▴ Close thread (3)` row to close the conversation again. `j` and `k` move through all of it.

Deleting, archiving, selecting and the other actions work as usual. On a closed conversation they apply to the *first email*, not to all of them. To delete or archive one of the replies, open the conversation first.

## Per-folder overrides

A folder where you've pressed `T` keeps its own setting. All the others follow the one in Settings, also when you change it later. You can't remove a folder's own setting, but you can press `T` again so that it matches the rest.

These choices are stored in `folder_cache.json`, under `threaded_folders`.

## How threading works

Emails say which email they answer, in headers called `In-Reply-To` and `References`. Matcha uses these to put conversations together, with the same method as mutt and other classic mail programs (it's known as the JWZ algorithm). If the headers are missing, it compares the subjects and ignores prefixes such as `Re:` and `Fwd:`, including the ones used in other languages.

This happens on your computer, so it doesn't depend on your mail server. New emails join their conversation as they come in.
