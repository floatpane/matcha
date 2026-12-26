---
title: Split View
sidebar_position: 12
---

# Split View

With split view on, an email opens next to your inbox instead of covering it, so you can read one after another without losing your place in the list.

## Enabling Split View

Go to Settings → General and turn on Split Pane View. From the inbox, `esc` takes you to the main menu, where you'll find Settings.

If you prefer the config file, add this to `~/.config/matcha/config.json`:

```json
"enable_split_pane": true
```

The email appears on the right. If your terminal is tall rather than wide, set Split Pane Orientation to Vertical in the same place, and it appears below the list.

## Using Split View

Press `enter` on an email to open it in the preview. The focus tells you which side your keys go to, and that side has a highlighted border.

### Keybindings

`]` moves the focus to the preview and `[` moves it back to the list. `j` and `k` scroll the email or move through the list, depending on where the focus is. `esc` closes the preview.

The subject is in the top border of the preview. If the email is longer than the pane, there's a scrollbar on the right.
