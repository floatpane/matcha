---
title: Patch Email Support
---

# Patch Email Support

Some projects, such as the Linux kernel, review code by email. Matcha can send, show and apply patches, so you can take part without any other tools for it.

If you only want to use this, the first three sections are for you. The rest explains the code.

## Receiving & Viewing Patches

When you open an email with a patch, Matcha shows it as a colored diff with line numbers. Above that you see the author, the commit message, how many files and lines change, and the position in the series, if there is one.

## Applying Patches

### From the TUI (`p` key)

Press `p` while you're looking at a patch. Matcha applies it to *the directory you started Matcha in*, and then commits it. The commit has the original author's name and the full message, without the `[PATCH]` in front of the subject. If you sign your commits, git asks for your passphrase as usual.

If a part of the patch doesn't fit a file, that file isn't changed.

The commit only contains the files from the patch. If you've been working on something else in the same directory, that's left alone. Your own changes to one of the patched files are committed along with it, though.

The key isn't offered for cover letters, since there's nothing to apply.

### From the CLI (`matcha apply`)

```bash
matcha apply [patch-file] [flags]
```

This only changes the files. It never runs git, so nothing is committed. The [CLI page](../Features/CLI.md#matcha-apply) has the options and some examples.

## Sending Patches

### From the TUI (`P` key)

Press `P` in any email to open the form. Enter the path to the repository, the range of commits and the recipients. `ctrl+p` shows you what will be sent.

### From the CLI (`matcha send-patch`)

```bash
matcha send-patch [flags]
```

The [CLI page](../Features/CLI.md#matcha-send-patch) has the options and some examples.

### From-rewriting

Mail servers reject emails whose sender doesn't match the account, so patches always come from your own address. If someone else wrote the commit, the text starts with a `From:` line that names them, as with `git send-email`. The patch is then still applied under their name.

## Keybindings

`p` and `P` are called `apply_patch` and `send_patch` in your [keybinds](../Features/Keybinds.md), and you can change them there.

## Architecture

Two of our libraries do most of the work. [`go-mailpatch`](https://github.com/floatpane/go-mailpatch) reads the emails that `git format-patch` makes and returns the diff, the message and the place in the series. [`go-patchapply`](https://github.com/floatpane/go-patchapply) applies a diff to a directory without git, and runs `git format-patch` when you send one. The `gitmail` package connects the two.

### Key source files

```
gitmail/gitmail.go           reads, applies and generates patches
cli/gitmail_apply.go         matcha apply
cli/gitmail_send.go          matcha send-patch
view/patch.go                recognizes patches and draws them
view/diffview/diffview.go    draws the diff
view/highlight.go            simpler highlighting, as a fallback
tui/email_view.go            the email reader, including p and P
tui/patch_send.go            the form for sending
internal/send/send.go        applies, commits and sends from the interface
app/app.go                   passes messages between all of these
```

### Detection

`view.DetectPatch()` decides whether an email is a patch. The email has to be plain text and contain `diff --git`. HTML emails are never treated as patches, and other headers don't matter.

Before it reads the patch, it changes the line endings from `\r\n` to `\n`. This is easy to overlook, but it's important: `go-mailpatch` looks for the `---` between the message and the diff, and doesn't find it with the wrong line endings. The list of changed files would then end up in the commit message.

`parseSubjectPrefix()` gets the version and the place in the series from subjects such as `[PATCH v2]`, `[PATCH 1/3]` or `[RFC PATCH v3 2/5]`.

The command line has the whole message to work with, so it uses `IsPatch` in `gitmail/gitmail.go`, which parses it in full.

### Rendering

`RenderPatchBody` draws the box at the top, the message and the list of files. The diff comes from `diffview.RenderUnified()`. It fills the whole width and uses different backgrounds for added, deleted and unchanged lines. The language is taken from the file name and highlighted as in [code blocks](./code-blocks.md).

### Applying

`ApplyPatchCmd()` splits the message from the diff, parses the diff and passes it to `patchapply.Apply()`, which can't leave the current directory. Each file is checked in memory before it's written.

Only the files the patch touched are staged, so unrelated work doesn't end up in the commit.

`CommitPatchCmd()` then builds the commit message, including lines such as `Signed-off-by`. The author comes from the `From:` line in the text or, if there isn't one, from the header, and is given to git in environment variables such as `GIT_AUTHOR_NAME`. Git runs through `tea.ExecProcess`, which hands it the terminal for a while so that it can ask for a passphrase.

### Sending

`gitmail.PatchEmails()` turns the output of `git format-patch` into one email per commit. After that the sender is replaced, the recipients from the form and the patch are put together, and the emails are sent over SMTP.
