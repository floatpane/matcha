# PGP Email Security

Matcha supports PGP (Pretty Good Privacy) for signing and encrypting your emails. PGP is widely used in open-source communities, journalism, and privacy-focused environments.

## Features

- **Digital Signing**: Cryptographically sign outgoing emails so recipients can verify they came from you.
- **Encryption**: Encrypt emails so only the intended recipients can read them.
- **Signature Verification**: Automatically verify PGP signatures on incoming emails.
- **Encrypted Email Decryption**: Decrypt incoming PGP-encrypted emails using your private key.
- **WKD Key Discovery**: Automatically look up recipient and sender public keys via the Web Key Directory (WKD) protocol.
- **Per-Account Configuration**: Configure separate keys for each email account.
- **Sign by Default**: Optionally enable automatic signing for all outgoing emails.
- **Encrypted Replies**: Replies to encrypted emails, and forwards of them, are encrypted as well.
- **YubiKey Support**: Sign emails using a YubiKey or other OpenPGP smartcard.

## Setting Up PGP (File-Based Keys)

### 1. Generate a PGP Key Pair

If you don't already have a PGP key, generate one with GnuPG:

```bash
gpg --full-generate-key
```

Follow the prompts to select:
- Key type: **RSA and RSA** (default)
- Key size: **4096** bits (recommended)
- Expiration: your preference
- Name and email address

### 2. Export Your Keys

Export your public and private keys to files:

```bash
# Create a directory for your keys
mkdir -p ~/.config/matcha/pgp
chmod 700 ~/.config/matcha/pgp

# Export your public key
gpg --export --armor your@email.com > ~/.config/matcha/pgp/public.asc

# Export your private key
gpg --export-secret-keys --armor your@email.com > ~/.config/matcha/pgp/private.asc

# Protect the private key
chmod 600 ~/.config/matcha/pgp/private.asc
```

### 3. Configure in Matcha

Open **Settings**, select an account, and configure the PGP section:

| Field | Description |
|-------|-------------|
| **Public Key Path** | Path to your public key file (e.g. `~/.config/matcha/pgp/public.asc`) |
| **Private Key Path** | Path to your private key file (e.g. `~/.config/matcha/pgp/private.asc`) |
| **Key Source** | `File` for file-based keys, `YubiKey` for hardware keys |
| **Sign by Default** | Toggle to automatically sign all outgoing emails |

Your configuration is stored per-account in `~/.config/matcha/config.json`:

```json
{
  "accounts": [
    {
      "email": "you@example.com",
      "pgp_public_key": "/home/you/.config/matcha/pgp/public.asc",
      "pgp_private_key": "/home/you/.config/matcha/pgp/private.asc",
      "pgp_sign_by_default": true
    }
  ]
}
```

### 4. Sending Signed Emails

When **Sign by Default** is enabled, all outgoing emails are automatically signed with your PGP key. Recipients with PGP-capable email clients will see a verification indicator.

### 5. Sending Encrypted Emails

To encrypt an email, turn on the **Encrypt PGP** toggle in the composer's attachments row, under the body (`✓` means on). Move to it with `tab` and press `space` or `enter`, or click it. It shows once Matcha finds a public key for one of the recipients. In a reply to an encrypted email, or a forward of one, it is on from the start.

While the toggle is on, the email is never sent in clear. If the key of a recipient cannot be found, sending fails and names the recipient: add the key, or turn encryption off. For encryption to work, you need the recipient's public key stored in:

```
~/.config/matcha/pgp/<recipient-email>.asc
```

For example, to encrypt an email to `alice@example.com`, place her public key at:

```
~/.config/matcha/pgp/alice@example.com.asc
```

You can obtain someone's public key from:
- **WKD (automatic)**: Matcha looks up keys via the Web Key Directory when encrypting or verifying (see below)
- A keyserver: `gpg --recv-keys <key-id> && gpg --export --armor alice@example.com > ~/.config/matcha/pgp/alice@example.com.asc`
- Their website or email signature
- Direct exchange

Matcha automatically includes your own public key when encrypting, so you can still read the email in your Sent folder.

### Automatic Key Discovery (WKD)

Matcha supports the [Web Key Directory (WKD)](https://datatracker.ietf.org/doc/draft-koch-openpgp-webkey-service/) protocol for automatic PGP public key discovery. WKD allows domains to publish their users' public keys at a well-known HTTPS endpoint.

#### How It Works

When Matcha needs a recipient's or sender's public key and no local key file exists, it:

1. Constructs the WKD URL from the email address (e.g., `https://example.com/.well-known/openpgpkey/hu/<hash>?l=alice`)
2. Fetches the public key over HTTPS
3. Caches the key locally in `~/.config/matcha/pgp/<email>.asc` for future use

#### Encryption

When you enable PGP encryption in the composer, Matcha checks whether all recipient keys are available locally. If any are missing, a confirmation dialog lists the recipients and asks whether to download their keys via WKD:

```
Missing PGP keys for:
  • alice@example.com
  • bob@example.org

Download from WKD?
```

The dialog has **Yes** and **No** buttons. Press `y` (or click **Yes**) to download and cache the keys, which also turns on encryption. Press `n` or `esc` to cancel. Keys that cannot be found via WKD will be reported in a notification; encryption stays on until you turn it off.

#### Signature Verification

When viewing an incoming email with a PGP signature that could not be verified (the sender's key is not in your local keyring), Matcha automatically attempts a WKD lookup for the sender's domain. If the key is found, the signature is re-verified and the key is cached for future emails from that sender.

This means the first time you open a signed email from a WKD-enabled domain, it may briefly show as "PGP unverified" before updating to "PGP verified" on subsequent views.

#### Supported Domains

WKD works with any domain that publishes keys at the standard well-known path. Major providers with WKD support include:

- `proton.me` / `protonmail.com`
- `posteo.de`
- `mailbox.org`
- Many corporate and university domains

You can check if a domain supports WKD by visiting `https://<domain>/.well-known/openpgpkey/` in a browser.

#### Privacy Considerations

- WKD lookups are performed over HTTPS, so the key content is encrypted in transit
- The lookup reveals to the domain operator that someone requested a specific user's key
- Cached keys are stored locally and reused, minimizing repeat lookups
- No third-party keyservers are contacted — only the recipient's own domain

### Supported Key Formats

Matcha supports both common OpenPGP key formats:

| Format | Extension | Description |
|--------|-----------|-------------|
| ASCII-armored | `.asc` | Text-based format, starts with `-----BEGIN PGP PUBLIC KEY BLOCK-----` |
| Binary | `.gpg` | Compact binary format |

## Setting Up PGP with YubiKey

Matcha supports signing emails directly on a YubiKey or other OpenPGP-compatible smartcard. The private key never leaves the hardware device.

### Prerequisites

1. **A YubiKey with an OpenPGP key**: Your YubiKey must have a signing key loaded. You can either generate a key on-device or import an existing one using `gpg --edit-key`.

2. **PC/SC daemon**: The `pcscd` service must be running. This is the middleware that communicates with smartcards.

3. **CCID driver**: Required for USB smartcard communication.

#### Install on Arch Linux

```bash
sudo pacman -S pcsclite ccid
sudo systemctl enable --now pcscd.socket
```

#### Install on Debian/Ubuntu

```bash
sudo apt install pcscd libccid
sudo systemctl enable --now pcscd.socket
```

#### Install on Fedora

```bash
sudo dnf install pcsc-lite ccid
sudo systemctl enable --now pcscd.socket
```

#### Install on macOS

PC/SC is built into macOS. No additional installation needed.

### Configure in Matcha

1. Open **Settings** and select your account.
2. In the PGP section, set **Key Source** to `YubiKey`.
3. Enter your YubiKey PIN (stored securely in your OS keyring, never written to disk).
4. Enable **Sign by Default** if desired.

Your configuration:

```json
{
  "accounts": [
    {
      "email": "you@example.com",
      "pgp_key_source": "yubikey",
      "pgp_sign_by_default": true
    }
  ]
}
```

::: info
The YubiKey PIN is stored in your OS keyring (e.g. GNOME Keyring, KDE Wallet, macOS Keychain) and is never saved to `config.json`.
:::

### Moving Your GPG Key to a YubiKey

If you have an existing GPG key and want to move it to your YubiKey:

```bash
# Find your key ID
gpg --list-secret-keys --keyid-format long

# Edit the key
gpg --edit-key <KEY-ID>

# In the GPG prompt, move the signing subkey to the card
gpg> keytocard

# Select slot 1 (Signature key)
# Save and quit
gpg> save
```

### Generating a Key Directly on YubiKey

```bash
# Edit the card
gpg --card-edit

# Enter admin mode
gpg/card> admin

# Generate keys on-device (private key never leaves the YubiKey)
gpg/card> generate
```

### Decrypting Email with a YubiKey

Matcha can also decrypt incoming PGP email using the decryption key on your
YubiKey — the private key never leaves the device. No extra configuration is
needed beyond the YubiKey setup above; decryption uses the same PIN.

How it works under the hood:

- **RSA keys** are decrypted over a direct PC/SC session. Matcha first runs
  `gpgconf --kill scdaemon` to release the card, because GnuPG's `scdaemon`
  otherwise holds it inside a PC/SC transaction and any direct access would
  block indefinitely (the YubiKey LED glows steadily rather than flashing).
- **ECDH / Curve25519 keys** are not supported over the direct PC/SC path, so
  Matcha falls back to the local `gpg` binary (which talks to `gpg-agent`). If
  the direct session hangs for more than 20 seconds it also falls back to this
  path automatically.

To suppress the `gpg-agent` PIN prompt — a `pinentry` dialog clashes with the
TUI — Matcha pre-caches your PIN with the agent via `PRESET_PASSPHRASE`. This
requires `allow-preset-passphrase` in `~/.gnupg/gpg-agent.conf`, so Matcha adds
that line automatically (and reloads the agent) the first time it decrypts. No
manual edit is needed.

> [!NOTE]
> Decryption debug output (card open, fallback decisions, PIN caching) is only
> emitted when Matcha runs at debug log level — start it with `--debug --logs`.

## Status Indicators

When viewing an email, Matcha shows the PGP status as a badge after the date in the email's header. On narrow screens only the icon shows.

| Badge | Meaning |
|-------|---------|
| `✅ PGP verified` | The PGP signature was verified successfully |
| `⚠ PGP unverified` | A PGP signature is present but could not be verified |
| `🔒 PGP encrypted` | The email was PGP-encrypted and decrypted successfully |

## PGP vs S/MIME

Matcha supports both PGP and S/MIME. They are mutually exclusive per message: you cannot sign the same email with both. Choose based on your needs:

| | PGP | S/MIME |
|---|-----|--------|
| **Key management** | Automatic (WKD) or manual (keyservers, direct exchange) | Certificate Authorities |
| **Trust model** | Web of Trust / TOFU | Hierarchical (CA-based) |
| **Popular with** | Open-source, privacy communities | Enterprise, corporate |
| **Hardware keys** | YubiKey, smartcards | Smart cards, USB tokens |
| **Setup effort** | Lower (self-managed keys) | Higher (need CA-issued certificate) |

## Troubleshooting

### "Failed to connect to PC/SC daemon"

The `pcscd` service is not running.

```bash
# Start pcscd
sudo systemctl enable --now pcscd.socket

# Verify it's running
systemctl status pcscd.socket
```

### "No OpenPGP smartcard found"

The YubiKey is not detected. Check:

1. **Is the YubiKey plugged in?**
   ```bash
   lsusb | grep -i yubi
   ```

2. **Is the CCID driver installed?**
   ```bash
   # Arch Linux
   sudo pacman -S ccid

   # Debian/Ubuntu
   sudo apt install libccid
   ```

3. **Can pcscd see the card readers?**
   ```bash
   systemctl status pcscd
   ```
   Look for `LIBUSB_ERROR_ACCESS` or `LIBUSB_ERROR_BUSY` in the logs.

### "LIBUSB_ERROR_ACCESS" in pcscd logs

The `pcscd` user doesn't have permission to access the USB device. Add a udev rule:

```bash
# Create udev rule (adjust idProduct if needed)
echo 'ACTION=="add", SUBSYSTEM=="usb", ATTR{idVendor}=="1050", MODE="0666"' | \
  sudo tee /etc/udev/rules.d/70-yubikey.rules

# Reload rules and replug YubiKey
sudo udevadm control --reload-rules
sudo udevadm trigger
```

Then restart pcscd:

```bash
sudo systemctl restart pcscd.socket pcscd.service
```

### "LIBUSB_ERROR_BUSY" in pcscd logs

Another process (usually GnuPG's `scdaemon`) has an exclusive lock on the YubiKey. Configure `scdaemon` to share access through `pcscd`:

```bash
# Add to ~/.gnupg/scdaemon.conf
echo -e "disable-ccid\npcsc-shared" >> ~/.gnupg/scdaemon.conf

# Restart scdaemon
gpgconf --kill scdaemon
```

This tells `scdaemon` to use `pcscd` as its backend instead of grabbing the USB device directly, allowing both GnuPG and Matcha to share the YubiKey.

### Decryption hangs and the YubiKey LED glows steadily

A steady (non-flashing) LED means the card is held in a session, not waiting for
a touch. GnuPG's `scdaemon` is holding the card in a PC/SC transaction, so
Matcha's direct decryption session blocks.

Matcha now runs `gpgconf --kill scdaemon` before each decryption to release the
card, and times out after 20 seconds to fall back to the `gpg-agent` path. If it
still hangs, free the card manually:

```bash
gpgconf --kill scdaemon
```

You can also let GnuPG and Matcha share the reader via `pcscd` (see
[LIBUSB_ERROR_BUSY](#libusb_error_busy-in-pcscd-logs) above).

### A pinentry dialog appears and breaks the TUI

When decrypting via the `gpg-agent` fallback, the agent asks for the card PIN
with a `pinentry` program, whose dialog corrupts the terminal UI.

Matcha avoids this by pre-caching your PIN in `gpg-agent`, which requires
`allow-preset-passphrase` in `~/.gnupg/gpg-agent.conf`. Matcha adds this line
automatically, but if you have a restricted or read-only GnuPG home, add it
yourself and reload the agent:

```bash
echo "allow-preset-passphrase" >> ~/.gnupg/gpg-agent.conf
gpg-connect-agent reloadagent /bye
```

### "PIN verification failed"

- The default YubiKey PIN is `123456` (change it with `gpg --card-edit` then `passwd`).
- After 3 wrong PIN attempts, the PIN is locked. Reset it with the Admin PIN (default `12345678`) using `gpg --card-edit` then `admin` then `passwd`.

### "No PGP keys found in keyring"

Your exported key file may be empty or corrupted. Verify it:

```bash
# Check the public key
gpg --show-keys ~/.config/matcha/pgp/public.asc

# Check the private key
gpg --show-keys ~/.config/matcha/pgp/private.asc
```

### Signature shows as "Unverified"

This happens when the sender's public key is not available to verify the signature. Matcha will automatically attempt to fetch the key via WKD on first view. If the sender's domain does not support WKD, you can manually store their public key at:

```
~/.config/matcha/pgp/<sender-email>.asc
```
