# Image Protocol Compatibility

::: tip
This feature is optional. To disable image display, go to Settings > General > Disable Image Display: ON. Press `i` to toggle image display for one email. Matcha blocks remote images by default; press `I` while viewing an email to load its remote images. This permission lasts only for the current message view. To load them in every email, see [Remote Images](#remote-images). Image decoding uses a sandboxed subprocess on Linux (via Landlock + seccomp) through [termimage](https://github.com/floatpane/termimage).
:::
Matcha supports modern terminal image protocols for displaying images directly in your terminal. This allows for rich email viewing with inline images, including those embedded in HTML emails (CID references), remote images, and base64-encoded data URIs.


## Supported Protocols

### 🖼️ Kitty Graphics Protocol

Full support is provided for terminals implementing the Kitty Graphics Protocol.

**Supported Terminals:**
- [Kitty](https://sw.kovidgoyal.net/kitty/)
- [Ghostty](https://ghostty.org/)
- [WezTerm](https://wezfurlong.org/wezterm/)
- [Wayst](https://github.com/91861/wayst)
- [Konsole](https://konsole.kde.org/)

### 🖼️ Sixel

Support for the Sixel graphics format, a bitmap protocol widely supported across terminal emulators and multiplexers.

**Supported Terminals:**
- [Foot](https://codeberg.org/dnkl/foot)
- [mlterm](https://github.com/arakiken/mlterm)
- [Zellij](https://zellij.dev/) (multiplexer — works on top of any terminal)
- Any terminal with `TERM` containing `xterm` and `SIXEL=1` environment variable set

### 🖼️ iTerm2 Inline Images

Native support is included for the iTerm2 inline image protocol.

**Supported Terminals:**
- [iTerm2](https://iterm2.com/)
- [Warp](https://www.warp.dev/)

## Features

- **Inline Email Images**: Display images embedded in HTML emails. The text shows at once, and the images follow in the room kept for them.
- **Remote Image Fetching**: Fetches remote images only after you press `I` for the current message, or by itself when [Load Remote Images](#remote-images) is on.
- **Data URI Support**: Renders base64-encoded inline images.
- **Smart Fallback**: Gracefully falls back to clickable links when images aren't supported.

## Remote Images

Remote images are pictures that an email loads from the internet. By default, Matcha does not load them until you ask.

- Press `I` in an email to load its remote images, or pick **Load remote images** in the command palette. This works for that email only.
- To load them in every email, turn on **Settings** → **General** → **Load Remote Images**, or set `"auto_load_remote_images": true` in the [config](/Configuration). Remote images then load as soon as an email opens: full screen, in the split preview and next to a reply. The sender can see when you read the email, so this is off by default.
- When **Disable Image Display** is also on, an email opens with its images hidden. Its remote images load when you press `i` to show the images.
- Encrypted emails (S/MIME or PGP) never load remote images by themselves. Press `I` to load them. In an email that someone changed on the way, remote images can send the decrypted text to that person.
- Remote images only load in a terminal that can show images.
- If an image does not load, Matcha does not try again by itself. Press `I` to try again. When Matcha loaded the images by itself, it shows no error.

## Debugging

If images aren't displaying correctly, you can enable debug logging to troubleshoot:

```bash
export DEBUG_IMAGE_PROTOCOL=1
export DEBUG_IMAGE_PROTOCOL_LOG=/tmp/matcha-images.log
matcha
```

Check the log file at `/tmp/matcha-images.log` for detailed information about image rendering.
