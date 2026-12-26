# Image Protocol Compatibility

Matcha can show pictures right in the terminal, both the ones that are part of an email and the ones it links to. Your terminal has to support one of the three protocols below.

If you don't want to see pictures, turn on Settings → General → Disable Image Display. To show or hide them in just one email, press `i`.

## Supported Protocols

### Kitty Graphics Protocol

This one works in [Kitty](https://sw.kovidgoyal.net/kitty/), [Ghostty](https://ghostty.org/), [WezTerm](https://wezfurlong.org/wezterm/), [Wayst](https://github.com/91861/wayst) and [Konsole](https://konsole.kde.org/).

### Sixel

Sixel is an older format that works in [Foot](https://codeberg.org/dnkl/foot) and [mlterm](https://github.com/arakiken/mlterm), and in [Zellij](https://zellij.dev/) on top of any terminal. If your terminal supports Sixel, has `xterm` in its `TERM` variable and still shows no pictures, set `SIXEL=1` before you start Matcha.

### iTerm2 Inline Images

This works in [iTerm2](https://iterm2.com/) and [Warp](https://www.warp.dev/).

In any other terminal, you get links in place of the pictures.

## Remote Images

Many emails don't contain their pictures but load them from the internet. The sender can use that to see when you read the email, so Matcha doesn't load them unless you ask. The text appears first, with room left for the pictures.

Press `I` to load the remote images of the email you're reading, or choose "Load remote images" in the command palette. This only counts for that one email, and only until you close it.

If you want them in every email, turn on Settings → General → Load Remote Images, or set `"auto_load_remote_images": true` in the [config](/Configuration). They then load as soon as you open an email, including in the split preview and next to a reply. If you've also turned on Disable Image Display, they load when you press `i`.

Encrypted emails (S/MIME or PGP) are always an exception, and you have to press `I` in each of them. The reason is a known attack: someone who changes an encrypted email on its way to you can use a remote image to *send themselves the decrypted text*.

If an image doesn't load, press `I` to try again. Matcha doesn't retry by itself, and when it loaded the images on its own it doesn't show an error either. In terminals that can't show pictures, nothing is loaded at all.

## Security

Broken or malicious image files are a common way to attack programs. On Linux, Matcha therefore decodes images in a separate process that is locked down with Landlock and seccomp. This is part of our [termimage](https://github.com/floatpane/termimage) library.

## Debugging

If pictures don't show up or look wrong, have Matcha write a log:

```bash
export DEBUG_IMAGE_PROTOCOL=1
export DEBUG_IMAGE_PROTOCOL_LOG=/tmp/matcha-images.log
matcha
```

Open the email again, then look in `/tmp/matcha-images.log`. If you report a bug about images, please include it.
