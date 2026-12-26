---
title: CLI
sidebar_position: 10
---

# CLI Commands

Matcha has commands that work without opening the interface, so you can use them in scripts and cron jobs. If a command can't do what you asked, or doesn't know one of its arguments, it prints the reason to stderr and exits with a status other than `0`.

## Bash completion

From a Matcha checkout, run `source completions/matcha.bash` to complete commands and global flags. Try typing `matcha --deb` and pressing Tab.

To enable completion in new shells, add `source /path/to/matcha/completions/matcha.bash` to `~/.bashrc` using the absolute path to your checkout.

## matcha send

Sends an email.

```bash
matcha send --to <recipients> --subject <subject> [flags]
```

`--to` and `--subject` are required.

```
--to               recipients, separated by commas
--subject          subject
--body             text of the email, in Markdown; "-" reads it from stdin
--from             address of the account to send from (default: the first one)
--cc               Cc recipients, separated by commas
--bcc              Bcc recipients, separated by commas
--attach           file to attach; repeat it for more files
--signature        add your signature (default: true)
--sign-smime       sign with S/MIME (default: the account's setting)
--encrypt-smime    encrypt with S/MIME
--sign-pgp         sign with PGP (default: the account's setting)
```

If the text contains an image that Matcha can't read, the email isn't sent.

### Examples

A simple email:

```bash
matcha send --to alice@example.com --subject "Meeting tomorrow" --body "Can we meet at 2pm?"
```

An invoice from your work account:

```bash
matcha send --from work@company.com --to client@example.com --subject "Invoice" \
  --body "Please find the invoice attached." --attach ~/Documents/invoice.pdf
```

Two recipients and a Cc:

```bash
matcha send --to alice@example.com,bob@example.com --cc manager@example.com \
  --subject "Project update" --body "The project is on track."
```

If you include names, you can also separate the recipients with semicolons:

```bash
matcha send --to "Jane Doe <jane@example.com>; Smith, Bob <bob@example.com>" \
  --subject "Hello" --body "Hi both!"
```

A text that comes from a file:

```bash
cat ~/notes/report.md | matcha send --to team@example.com --subject "Weekly Report" --body -
```

Several attachments:

```bash
matcha send --to alice@example.com --subject "Files" --body "Here are the files." \
  --attach report.pdf --attach data.csv
```

No signature:

```bash
matcha send --to alice@example.com --subject "Quick note" --body "Thanks!" --signature=false
```

### Account Selection

`--from` can be the address you log in with or the one you receive mail at. Without it, Matcha uses the first account in your config.

### Exit Codes

`0` means the email was sent. `1` means it wasn't, because a flag is missing, there's a problem with the config, or sending failed.

## matcha apply

Applies a patch that someone sent you by email, as made by `git format-patch` or `git send-email`.

```bash
matcha apply [patch-file] [flags]
```

If you leave out the file or use `-`, the patch is read from stdin. Matcha doesn't run git for this. It reads the patch and changes the files itself.

```
--repo       directory to change (default: the current one)
--check      only say what would change
--reverse    undo the patch
--series     the file is an mbox with several patches; apply them in order
-h           show help
```

### Examples

Apply a patch you saved:

```bash
matcha apply fix.patch --repo ~/src/myproject
```

Take one straight from git:

```bash
git format-patch -1 --stdout | matcha apply --repo .
```

See what would happen first:

```bash
matcha apply --check fix.patch --repo ~/src/myproject
```

Apply a whole series:

```bash
matcha apply series.mbox --series --repo ~/src/myproject
```

Take a patch back out:

```bash
matcha apply --reverse fix.patch --repo ~/src/myproject
```

### How it behaves

A patch is applied completely or not at all. Matcha checks every part of it before it writes anything, so you never end up with half a patch. This is true for each patch, but *not for a series*: if the third of five patches doesn't fit, the first two are already in. Run a series with `--check` first if you want to be sure.

It's fine if the lines have moved since the patch was made. The code around the change has to be the same, though, and if it isn't, Matcha refuses the patch and doesn't guess.

Patches can't touch anything outside `--repo`. Matcha rejects a patch with an absolute path or with `../` in it before it changes any file. It also rejects patches to binary files, so use `git am` for those.

Matcha only edits files. It doesn't commit, move `HEAD` or touch the index, so that part is up to you.

The work is done by two of our libraries, [`go-mailpatch`](https://github.com/floatpane/go-mailpatch) and [`go-patchapply`](https://github.com/floatpane/go-patchapply), which you can use in your own programs.

### Exit Codes

`0` means the patch was applied or, with `--check`, that it would work. `1` means it couldn't be read, didn't fit, had an unsafe path, or wanted a file that isn't there or already exists.

## matcha send-patch

Sends commits as patches by email, like `git send-email`, but through the account you've already set up in Matcha.

```bash
matcha send-patch [flags]
```

Only `--to` is required.

```
--to         recipients, separated by commas
--repo       the git repository (default: the current directory)
--range      commits to send (default: HEAD~1..HEAD)
--cc         Cc recipients, separated by commas
--subject    use this subject instead of the commit's
--version    version of the series, such as 2 for [PATCH v2]
--from       address of the account to send from (default: the first one)
-h           show help
```

### Examples

Send your latest commit:

```bash
matcha send-patch --to reviewer@example.com
```

Send everything that isn't on main yet, from another directory:

```bash
matcha send-patch --to reviewer@example.com --repo ~/src/myproject \
  --range origin/main..HEAD
```

Send the second version of a series:

```bash
matcha send-patch --to list@example.org --cc maintainer@example.org \
  --version 2 --range HEAD~3..HEAD
```

Use another subject:

```bash
matcha send-patch --to reviewer@example.com --subject "Fix critical bug" \
  --range HEAD~1..HEAD
```

Send from your work account:

```bash
matcha send-patch --from work@company.com --to reviewer@example.com
```

### How it behaves

Matcha runs `git format-patch` and sends each commit as an email of its own. In a series, the later emails are replies to the first, so they stay together. `--subject` only works if you send a single commit.

Mail servers want the sender to match the account, so the emails come from your address. If someone else wrote the commit, the text starts with a `From:` line that names them. `git am` and Matcha read that line and keep the right author.

Every patch goes to the people in `--to` and `--cc`. If you don't use `--cc`, Matcha takes the `format.cc` from your git config. `Cc:` lines in commit messages are ignored.

A copy goes into your Sent folder. Gmail does that by itself, so Matcha leaves it out there.

If you want to know how it works inside, see [patch email support](../for-developers/patch-email.md).

### Exit Codes

`0` means the patch was sent. `1` means it wasn't, because a flag is missing, git failed, there's a problem with the config, or sending failed.

## matcha marketplace

Opens the [plugin marketplace](/marketplace) in the terminal.

```bash
matcha marketplace
```

Move with `j` and `k` or the arrow keys, press `enter` to install a plugin, and `q` to quit. Plugins you already have are marked `[installed]`. You can get to the same screen from the main menu.

## matcha install

Installs a plugin or a theme.

```bash
matcha install [plugin|theme] <name_or_url_or_file>
```

You can use a name from the marketplace, the address of a file or a file on your computer:

```bash
matcha install ai_rewrite
matcha install https://raw.githubusercontent.com/someone/repo/main/my_plugin.lua
matcha install ~/Downloads/custom_plugin.lua
```

Matcha can usually tell plugins from themes. If a plugin and a theme have the same name, put `plugin` or `theme` in front of it.

Plugins are saved to `~/.config/matcha/plugins/` and load the next time you start Matcha. Plugin files have to end in `.lua`, and theme files in `.json`.

## matcha contacts export

Exports your contacts as JSON or CSV.

```bash
matcha contacts export [flags]
```

```
-f             format, json or csv (default: json)
-o             file to write to (default: print to stdout)
--no-header    leave out the first row of a CSV file
-h             show help
```

### Examples

```bash
matcha contacts export                              # print as JSON
matcha contacts export -f csv                       # print as CSV
matcha contacts export -f csv -o ~/contacts.csv     # save to a file
matcha contacts export -f csv --no-header           # leave out the column names
```

If encryption is on, Matcha asks for your password first.

### Output Format

Each contact has four fields: `name`, `email`, `last_used` and `use_count`. The JSON output is a list of contacts, and the CSV output has one row per contact below a row with the field names.

## matcha dict

Manages the dictionaries for [spellcheck](./Spellcheck.md).

```bash
matcha dict add <language-code>       # download a dictionary
matcha dict remove <language-code>    # delete one
matcha dict list                      # show the ones you have
```

You don't need to add English, which is downloaded the first time you open the composer.

### Examples

```bash
matcha dict add en-GB     # British English
matcha dict add de        # German
matcha dict add fr        # French
matcha dict add es        # Spanish
matcha dict add ru        # Russian
```

The dictionaries come from [wooorm/dictionaries](https://github.com/wooorm/dictionaries), and the codes are the names of the directories [in that repository](https://github.com/wooorm/dictionaries/tree/main/dictionaries). Matcha saves them as `~/.config/matcha/dicts/<lang>.dic`.

## matcha config

Opens your settings, or those of a plugin, in the editor from `$EDITOR`. If that isn't set, it uses `vi`.

```bash
matcha config [plugin_name]
```

### Examples

```bash
matcha config               # ~/.config/matcha/config.json
matcha config ai_rewrite    # ~/.config/matcha/plugins/ai_rewrite.lua
```

Some plugins keep their settings, such as API keys, at the top of their own file. Others have them in Settings → Plugins.

## matcha update

Installs the latest version of Matcha.

```bash
matcha update
```

It finds out how you installed Matcha and updates it the same way. It knows Homebrew, Snap, Flatpak, AUR, Nix, WinGet, Scoop and binaries you downloaded yourself. Nothing but Matcha is updated, and a Snap stays on its channel. A downloaded binary is only replaced if the checksum of the new one is right.

## matcha oauth

Manages the browser sign-in for Gmail and Outlook.

```bash
matcha oauth auth <email>                       # sign in; opens your browser
matcha oauth auth <email> --provider outlook    # the same, if Matcha can't tell the provider
matcha oauth token <email>                      # print a fresh access token
matcha oauth revoke <email>                     # revoke and delete the stored tokens
```

You need client credentials first. For Gmail they go in `~/.config/matcha/oauth_client.json`, and for Outlook in `~/.config/matcha/oauth_client_outlook.json`. The guides for [Gmail](../setup-guides/gmail.md) and [Outlook](../setup-guides/outlook.md) explain how to get them.

`matcha gmail` is the old name of this command and still works.

## matcha version

Prints the version you have.

```bash
matcha version
```

`matcha --version` and `matcha -v` do the same.
