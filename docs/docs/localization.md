# Localization Guide

This page is for anyone who wants to translate Matcha or fix a translation. You don't need to know Go to improve an existing one.

## Changing Language

Matcha uses the language of your system, which it reads from `LC_ALL`, `LC_MESSAGES`, `LANG` and `LANGUAGE`. If there's no translation for it, you get English.

You can pick another language in Settings → General → Language, where it changes at once. You can also set it in `~/.config/matcha/config.json` and restart Matcha:

```json
"language": "uk"
```

## File Structure

The texts are in `i18n/locales/`, one JSON file per language. `en.json` is the original that all the others are translated from. The files in `i18n/languages/` tell Matcha the name of each language, its writing direction and how it forms plurals.

## Adding a New Translation

### 1. Create Translation File

Copy the English file and name it after the code of your language. For Spanish, that would be:

```bash
cp i18n/locales/en.json i18n/locales/es.json
```

### 2. Update Language Code

Change `language` at the top of the new file to the same code:

```json
{
  "language": "es",
  "messages": {
    ...
  }
}
```

### 3. Translate All Strings

Translate the values and leave the keys as they are:

```json
"composer": {
  "title": "Redactar nuevo correo",
  "from": "De",
  "to_placeholder": "Ingrese direcciones de correo de destinatarios.",
  "send": "Enviar"
}
```

Leave placeholders such as `{count}` and `{latest}` alone as well, along with commands, file paths and names like IMAP, SMTP, PGP and S/MIME.

### 4. Handle Plural Forms

Some texts depend on a number and have several forms. English needs two:

```json
"address_count": {
  "one": "{count} address",
  "other": "{count} addresses"
}
```

Other languages need more. Ukrainian, for example, has a separate form for numbers like 2, 3 and 4:

```json
"address_count": {
  "one": "{count} адреса",
  "few": "{count} адреси",
  "other": "{count} адрес"
}
```

Arabic uses all six forms that Matcha knows:

```json
"hours_ago": {
  "zero": "منذ {count} ساعة",
  "one": "منذ ساعة واحدة",
  "two": "منذ ساعتين",
  "few": "منذ {count} ساعات",
  "many": "منذ {count} ساعة",
  "other": "منذ {count} ساعة"
}
```

Watch out for `one`. In some languages it isn't only used for the number 1: Ukrainian also uses it for 21, and French for 0. In those languages it needs the `{count}` too. The [rules for each language](#plural-rules-reference) are further down.

### 5. Register Language (Optional)

If there's no file for your language in `i18n/languages/`, add one. This is the Spanish one:

```go
package languages

import "github.com/floatpane/matcha/i18n"

func init() {
	i18n.RegisterLanguage(&i18n.Locale{
		Code:       "es",
		Name:       "Spanish",
		NativeName: "Español",
		Direction:  "ltr",
		PluralFunc: i18n.SpanishPlural,
	})
}
```

`i18n/plural_rules.go` already has plural functions for the common languages. If none of them fits yours, add one there.

### 6. Test Translation

Build Matcha with `go build`, start it with `./matcha`, and switch to your language in Settings. Then click through the screens and see how it reads.

## Editing Existing Translations

### 1. Find Translation File

Open `i18n/locales/` and look for the file with your language's code.

### 2. Locate Translation Key

The quickest way is to search the file for the text you see on the screen. The keys are grouped by where they're used: `composer` is the screen where you write, `inbox` the inbox, `choice` the main menu, and `settings`, `settings_general` and `settings_accounts` are parts of Settings. Words that appear all over the place, like "Yes" and "Cancel", are in `common`.

In the code and in this guide, a key is written with dots, so `composer.title` means `title` inside `composer`.

### 3. Update Translation

Change the text and leave the key alone:

```json
"composer": {
  "title": "Escribir nuevo correo"
}
```

### 4. Rebuild and Test

```bash
go build
./matcha
```

## Translation Guidelines

Translate everything people see in the interface: labels, buttons, menus, tips, status messages and errors. Don't translate log and debug messages, commands such as `matcha update`, environment variables, file paths or other technical names.

### Placeholder Variables

Matcha replaces the words in curly brackets when it shows the text. You can move them around in the sentence, but don't translate, rename or remove them. This is right:

```json
"update_available": "Mise à jour disponible: {latest} (installé: {current})"
```

This isn't, because Matcha doesn't know `{derniere}` or `{actuel}`:

```json
"update_available": "Mise à jour disponible: {derniere} (installé: {actuel})"
```

### Context-Aware Translation

The same English word can need different translations, depending on where it appears. `send` is a button, so it's a command. `sent` is a message that tells you something has happened:

```json
"send": "Enviar"
"sent": "Enviado correctamente"
```

If you aren't sure where a text is used, search the code for its key.

## Plural Rules Reference

English, Spanish and German use `one` for 1 and `other` for everything else, including 0.

French and Portuguese use `one` for 0 and 1, and `other` from 2 on.

Russian and Ukrainian use `one` for 1, 21, 31 and so on (but not 11), `few` for 2 to 4, 22 to 24 and so on (but not 12 to 14), and `many` for the rest. If you leave out `many`, Matcha uses `other`.

Polish is the same, except that `one` is only used for 1.

Arabic uses `zero` for 0, `one` for 1 and `two` for 2. After that the last two digits count: `few` for 3 to 10, `many` for 11 to 99, and `other` for what's left, such as 100.

Japanese and Chinese only have `other`.

Unicode has [the rules for all languages](https://cldr.unicode.org/index/cldr-spec/plural-rules).

## Testing Checklist

Before you send in a translation, go through all the screens and look for English text that's left over. Try counts like 0, 1, 2, 5 and 21, since that's where plurals tend to go wrong. Check that the numbers and names appear where the placeholders were, that special characters look right, and that the longer texts aren't cut off, especially in the help bar. If your language is written from right to left, check that it's shown that way.

## Contributing Translations

Fork the repository, make your changes in `i18n/locales/`, and open a pull request. Please add a few screenshots of the translated screens and mention which plural forms you tried.

## Dynamic Language Switching

If you work on the code: when someone picks a language in Settings, Matcha saves it, calls `i18n.GetManager().SetLanguage()` and sends a `LanguageChangedMsg`. The app then rebuilds the current screen with the new texts, so no restart is needed. The first half is in `tui/settings_general.go` and the second in `app/app.go`.

## Troubleshooting

### Translation Not Showing

Check that the code in your config matches the name of the file, so `"language": "uk"` for `uk.json`, and that the file is valid JSON. The translations are built into the program, so you also have to run `go build` again after every change.

### Missing Translations

If a text isn't translated, Matcha shows the English one. If there's no English one either, you see the key itself, such as `composer.title`. That usually means there's a typo in it.

### Plural Forms Not Working

Look in `i18n/plural_rules.go` to see which forms your language uses, and check that the JSON has all of them. If the forms are fine, the code may be using `t()` where it needs `tn()`, which is the one that knows about plurals.
