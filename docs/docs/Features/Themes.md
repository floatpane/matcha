# Themes

Matcha supports color themes to personalize the look of your terminal email client. Choose from built-in themes or create your own.

## Changing the Theme

Go to **Settings > Theme** to browse available themes. A live preview panel on the right shows how each theme looks as you navigate the list. Press `enter` to apply the selected theme.

Your selection is saved to `config.json` and persists across sessions.

![Theme Settings](../assets/features/theme_settings.png)

## Built-in Themes

| Theme                | Description                                                             |
| -------------------- | ----------------------------------------------------------------------- |
| **Matcha**           | The default green theme                                                 |
| **Native**           | Follows the system accent color on macOS                                |
| **Rose**             | Soft pink and rose accents                                              |
| **Lavender**         | Purple and violet tones                                                 |
| **Ocean**            | Cool blue palette                                                       |
| **Peach**            | Warm orange and peach tones                                             |
| **Catppuccin Mocha** | Based on the popular [Catppuccin](https://catppuccin.com/) color scheme |
| **Dracula**          | Based on the popular [Dracula](https://draculatheme.com/) color scheme  |

## Custom Themes

You can create your own themes by adding JSON files to `~/.config/matcha/themes/`. Each `.json` file in that directory will appear in the theme picker.

### Example Custom Theme

Create a file like `~/.config/matcha/themes/my-theme.json`:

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

### Color Properties

| Property      | Used For                                                |
| ------------- | ------------------------------------------------------- |
| `accent`      | Focused borders, the `▌` marker, unread dots, switches that are on, focused buttons |
| `accent_dark` | The main menu logo's color fade into `accent`, labels of code blocks in emails, and a few other places |
| `accent_text` | Text on `accent_dark` backgrounds, and the cursor in text fields outside the composer |
| `secondary`   | Hints, tips, separators and other faint text; quotes and rules in emails; unfocused borders, mixed with the background, unless you set `border` |
| `subtle_text` | Punctuation in code and patches shown in emails         |
| `muted_text`  | Read mail, labels and other secondary text              |
| `dim_text`    | Placeholders and the text of unfocused fields, outside the composer |
| `danger`      | Errors, invalid fields and delete confirmations         |
| `warning`     | Warnings and the notices on the main menu               |
| `tip`         | Only the theme preview in **Settings** → **Theme** (tips use the faint text color from `secondary`) |
| `link`        | Links in email content                                  |
| `directory`   | Folders in the file picker                              |
| `contrast`    | Text on accent-colored backgrounds, such as a focused button |

Colors can be specified as hex values (`#BD93F9`) or ANSI 256-color codes (`42`).

When `secondary` and `muted_text` would be hard to read on your terminal's background, such as on a light terminal, Matcha uses grays that suit the background instead.

### Optional Colors

These keys can be left out. When they are missing, empty or not a valid color, Matcha derives them from your theme and the terminal's background color:

| Property       | Used For                                   |
| -------------- | ------------------------------------------ |
| `border`       | Borders of panels that are not focused     |
| `selection_bg` | Background of the selected row             |
| `hover_bg`     | Background of the row under the mouse      |

```json
{
  "name": "My Theme",
  "accent": "#BD93F9",
  "border": "#44475A",
  "selection_bg": "#44475A",
  "hover_bg": "#343746"
}
```
