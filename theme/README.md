# theme

The `theme` package defines the color palette system for Matcha's terminal UI. It provides built-in themes and supports user-created custom themes.

## Architecture

Each theme is a set of named colors (accent, danger, warning, link, etc.) used consistently across all UI components. The package:

- Defines 9 built-in themes: Matcha, Native, Rose, Lavender, Ocean, Peach, Catppuccin Mocha, Dracula, and Gruvbox
- Supports custom themes loaded from `~/.config/matcha/themes/*.json`
- Maintains a global `ActiveTheme` variable that all UI components reference
- Uses Lip Gloss color values for terminal-compatible color rendering

## Optional colors

Three keys of a custom theme are optional. When they are missing, empty or not a valid color, the UI derives them from the theme and the terminal background, so existing themes keep working unchanged:

| Key            | Used for                                      | Derived from                                     |
| -------------- | --------------------------------------------- | ------------------------------------------------ |
| `border`       | Idle panel borders                            | Blend of the terminal background and `secondary` |
| `selection_bg` | Background of the selected row                | Blend of the terminal background and `accent`    |
| `hover_bg`     | Background of the row under the mouse pointer | Blend of the terminal background and `dim_text`  |

When the terminal does not report its background color, dark terminals fall back to ANSI 238 (border) and 236 (hover), light terminals to 250 and 254, and the selection uses a darkened (or lightened) accent.
