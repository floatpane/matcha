# Themes

## Changing the Theme

Go to Settings → Theme. As you move through the list, the preview on the right shows what each theme looks like. Press `enter` to use one.

![Theme Settings](../assets/features/theme_settings.png)

## Built-in Themes

Matcha, the default, is green. Rose is pink, Lavender is purple, Ocean is blue, and Peach is a warm orange. Catppuccin Mocha, Dracula and Gruvbox follow the well-known [Catppuccin](https://catppuccin.com/), [Dracula](https://draculatheme.com/) and [Gruvbox](https://github.com/morhetz/gruvbox) (dark) color schemes. Native uses the accent color of your system on macOS.

## Custom Themes

To make your own theme, put a JSON file in `~/.config/matcha/themes/`. It then appears in the list with the others.

### Example Custom Theme

This could be `~/.config/matcha/themes/my-theme.json`:

```json
{
  "name": "My Theme",
  "accent": "#BD93F9",
  "accent_dark": "#6272A4",
  "accent_text": "#F8F8F2",
  "secondary": "#6272A4",
  "subtle_text": "#6272A4",
  "muted_text": "#6272A4",
  "dim_text": "#F8F8F2",
  "danger": "#FF5555",
  "warning": "#FFB86C",
  "tip": "#F1FA8C",
  "link": "#8BE9FD",
  "directory": "#BD93F9",
  "contrast": "#282A36"
}
```

Colors are either hex values such as `#BD93F9` or ANSI color numbers such as `42`.

### Color Properties

`accent` is the color you'll see the most. It's used for the border of whatever has the focus, the marker next to the selected row, the dots on unread emails, switches that are on, and focused buttons. `contrast` is the text on top of it, for example on a focused button.

`accent_dark` is where the fade in the main menu's logo begins. It's also behind the labels of code blocks, and in a few other places. `accent_text` is the text on top of it, and the cursor in text fields outside the composer.

`secondary` is for things that should stay in the background, such as hints, tips and separators, and for quotes and lines in emails. Borders without the focus use it too, mixed with your background color, unless you set `border`.

`muted_text` is for emails you've read, labels and other less important text. `dim_text` is for placeholders and for fields without the focus, outside the composer. `subtle_text` is for punctuation in code and patches.

`danger` is for errors, invalid fields and questions about deleting something. `warning` is for warnings and the notices on the main menu. `link` is for links in emails, and `directory` for folders in the file picker.

`tip` only appears in the preview in Settings → Theme. The tips themselves use `secondary`.

If `secondary` and `muted_text` would be hard to read on your terminal's background, Matcha uses grays that work better. This mostly happens with light terminals.

### Optional Colors

You can leave out these three, and Matcha works them out from your theme and your terminal's background. It does the same if a value isn't a valid color. `border` is for panels without the focus, `selection_bg` for the background of the selected row, and `hover_bg` for the row under the mouse.

```json
{
  "name": "My Theme",
  "accent": "#BD93F9",
  "border": "#44475A",
  "selection_bg": "#44475A",
  "hover_bg": "#343746"
}
```
