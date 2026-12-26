---
title: Spellcheck
sidebar_position: 15
---

# Spellcheck

While you write an email, Matcha underlines words it doesn't know with red dots. If the cursor is at the end of such a word, a small box offers up to five words you may have meant.

English works without any setup. Matcha downloads the dictionary the first time you open the composer.

## Keybindings

Use `ctrl+n` and `ctrl+p` to move through the suggestions, `tab` to accept one and `esc` to close the box. You can change these keys in `~/.config/matcha/keybinds.json`. If you'd rather use the arrow keys and `enter`, as in VS Code, use this:

```json
{
  "composer": {
    "spell_next":    "down",
    "spell_prev":    "up",
    "spell_accept":  "enter",
    "spell_dismiss": "esc"
  }
}
```

This doesn't get in the way of writing. The keys only belong to the suggestions while the box is open, and it closes as soon as the cursor leaves the word.

## Dictionaries

You can install more dictionaries with [`matcha dict`](./CLI.md#matcha-dict):

```bash
matcha dict add en-GB    # British English
matcha dict add de       # German
matcha dict list
matcha dict remove de
```

They come from the [wooorm/dictionaries](https://github.com/wooorm/dictionaries) project, and the language codes are the names of [its directories](https://github.com/wooorm/dictionaries/tree/main/dictionaries). Matcha stores them in `~/.config/matcha/dicts/`.

For now, Matcha only uses one dictionary at a time and can't switch between them. If the English one is installed, it uses that one.

### Unknown scripts are skipped

If a word has letters that don't appear anywhere in the dictionary, Matcha leaves it alone. With only the English dictionary, Russian text isn't underlined, and neither are French words with accents.

## Disabling

You can turn off the suggestions or the whole spellcheck in Settings → General. In `config.json`, the settings are:

```json
{
  "disable_spellcheck": true,
  "disable_spell_suggestions": true
}
```

The first one turns off everything, including the download. The second only hides the box and keeps the underlines. Both are `false` unless you change them.

## Terminal support

The red dots show up in kitty, Ghostty, WezTerm, foot, iTerm2 and recent versions of xterm. Other terminals show a normal underline.
