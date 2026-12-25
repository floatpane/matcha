# PGP Email Security

With PGP you can sign emails, so that people can check they're really from you, and encrypt them, so that only the recipients can read them. Matcha does both, and it also checks signatures and decrypts the emails you receive. Your key can be a file or on a YubiKey, and each account can have its own.

## Setting Up PGP (File-Based Keys)

### 1. Generate a PGP Key Pair

If you already have a key, go on to the next step. If not, make one with GnuPG:

```bash
gpg --full-generate-key
```

It asks a few questions. "RSA and RSA" with 4096 bits is a good choice. How long the key should be valid is up to you. Use the same email address as in Matcha.

### 2. Export Your Keys

Matcha reads your keys from files, so export them:

```bash
mkdir -p ~/.config/matcha/pgp
chmod 700 ~/.config/matcha/pgp

gpg --export --armor your@email.com > ~/.config/matcha/pgp/public.asc
gpg --export-secret-keys --armor your@email.com > ~/.config/matcha/pgp/private.asc

chmod 600 ~/.config/matcha/pgp/private.asc
```

`private.asc` is your secret key. *Never give it to anyone.* The last command makes sure that other users on your computer can't read it.

### 3. Configure in Matcha

Open Settings, select your account and go to the PGP section. Enter the paths to the two files and leave Key Source on File. If you want to sign everything you send, turn on Sign by Default.

In `~/.config/matcha/config.json`, it looks like this:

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

With Sign by Default on, there's nothing else to do. Otherwise, turn on Sign in the row under the text when you write an email. People whose mail program supports PGP will see that the email is signed.

### 5. Sending Encrypted Emails

In the same row, there's a switch called Encrypt PGP. Move to it with `tab` and press `space` or `enter`, or click it. A check mark shows that it's on. It only appears once Matcha has found a public key for at least one of the recipients. When you reply to an encrypted email or forward it, it's on from the start.

While it's on, the email is *never sent unencrypted*. If a recipient's key is missing, Matcha doesn't send the email and tells you whose key it needs. You can then add the key or turn encryption off.

To encrypt an email to someone, you need their public key. Matcha often [finds it by itself](#automatic-key-discovery-wkd). If it doesn't, ask them for it, or look on their website or a keyserver. Save it under their address:

```
~/.config/matcha/pgp/alice@example.com.asc
```

This gets a key from a keyserver and saves it:

```bash
gpg --recv-keys <key-id>
gpg --export --armor alice@example.com > ~/.config/matcha/pgp/alice@example.com.asc
```

Matcha always encrypts to your own key as well, so you can read the email in your Sent folder.

### Automatic Key Discovery (WKD)

Many mail providers publish the public keys of their users in a standard place, called a [Web Key Directory](https://datatracker.ietf.org/doc/draft-koch-openpgp-webkey-service/). Matcha looks there when it needs a key that you don't have, and saves what it finds in `~/.config/matcha/pgp/`.

#### Encryption

If you turn on encryption and some keys are missing, Matcha asks before it looks for them:

```
Missing PGP keys for:
  • alice@example.com
  • bob@example.org

Download from WKD?
```

Press `y` to download them, which also turns on encryption, or `n` to cancel. If a key can't be found, a notification tells you. Encryption stays on until you turn it off.

#### Signature Verification

If you open a signed email and don't have the sender's key, Matcha looks for it without asking. The first time, the email may say "PGP unverified" for a moment. Once the key is saved, it says "PGP verified".

#### Supported Domains

This works with every domain that publishes its keys. Among them are `proton.me`, `protonmail.com`, `posteo.de`, `mailbox.org` and many companies and universities. To see whether a domain does, open `https://<domain>/.well-known/openpgpkey/` in your browser.

#### Privacy Considerations

Matcha only asks the domain of the address, over HTTPS, and never a keyserver run by someone else. The operator of that domain can see that somebody asked for the key, though. Since keys are saved, this normally happens just once per person.

### Supported Key Formats

Key files can be text (`.asc`, starting with `-----BEGIN PGP PUBLIC KEY BLOCK-----`) or binary (`.gpg`).

## Setting Up PGP with YubiKey

If your key is on a YubiKey or another OpenPGP smartcard, Matcha signs and decrypts on the device. The private key never leaves it.

### Prerequisites

Your YubiKey needs a signing key. If it doesn't have one, you can [move your existing key](#moving-your-gpg-key-to-a-yubikey) to it or [make a new one](#generating-a-key-directly-on-yubikey).

On Linux, you also need the `pcscd` service and the CCID driver, which programs use to talk to smartcards. macOS has this built in.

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

### Configure in Matcha

Open Settings, select your account and go to the PGP section. Set Key Source to YubiKey and enter the PIN of your YubiKey. Turn on Sign by Default if you want it.

The PIN is stored in your system's keyring, not in `config.json`, where you'll only see this:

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

### Moving Your GPG Key to a YubiKey

*Make a backup of your key first.* Once you save, it's only on the YubiKey, and you can't get it back out.

Find the ID of your key and open it:

```bash
gpg --list-secret-keys --keyid-format long
gpg --edit-key <KEY-ID>
```

Then move the signing key to the card. Choose slot 1, the signature key, when it asks:

```
gpg> keytocard
gpg> save
```

### Generating a Key Directly on YubiKey

```
$ gpg --card-edit
gpg/card> admin
gpg/card> generate
```

### Decrypting Email with a YubiKey

If your YubiKey also has a decryption key, Matcha uses it for encrypted emails. You don't have to set up anything else, and it uses the same PIN.

What happens behind the scenes depends on the type of key. With RSA keys, Matcha talks to the card directly. GnuPG's `scdaemon` tends to keep the card for itself, so Matcha runs `gpgconf --kill scdaemon` first. ECDH and Curve25519 keys don't work that way, so Matcha uses your local `gpg` for them. It does the same if the card doesn't answer within 20 seconds.

When `gpg` is involved, it would normally ask for the PIN in a window of its own, which makes a mess of the terminal. To avoid that, Matcha hands the PIN to `gpg-agent` beforehand. The agent only accepts this if `~/.gnupg/gpg-agent.conf` contains `allow-preset-passphrase`, so *Matcha adds that line for you* the first time it decrypts something.

To see what's going on, start Matcha with `--debug --logs`.

## Status Indicators

When you read an email, its PGP status is next to the date. On narrow screens you only see the icon.

"PGP verified" means that the signature is right. "PGP unverified" means there's a signature, but Matcha couldn't check it, usually because it doesn't have the sender's key. "PGP encrypted" means the email was encrypted and Matcha could decrypt it.

## PGP vs S/MIME

Matcha also supports [S/MIME](/Features/SMIME), which does the same job in a different way. You can't sign an email with both.

With PGP, you make your own key and decide yourself whose keys you trust. It's common in open source projects and among people who care about privacy. With S/MIME, an authority issues you a certificate, and mail programs trust it because they trust the authority. That's more work to set up, but many companies use it.

If you're not sure, use whatever the people you write to are using. If they don't use either, PGP is easier to start with.

## Troubleshooting

### "Failed to connect to PC/SC daemon"

The `pcscd` service isn't running. Start it and check that it's up:

```bash
sudo systemctl enable --now pcscd.socket
systemctl status pcscd.socket
```

### "No OpenPGP smartcard found"

First see whether your computer notices the YubiKey at all:

```bash
lsusb | grep -i yubi
```

If it does, make sure the [CCID driver](#prerequisites) is installed. Then look at the status of `pcscd`. If it mentions `LIBUSB_ERROR_ACCESS` or `LIBUSB_ERROR_BUSY`, see the next two sections.

```bash
systemctl status pcscd
```

### "LIBUSB_ERROR_ACCESS" in pcscd logs

`pcscd` isn't allowed to use the USB device. A udev rule fixes that:

```bash
echo 'ACTION=="add", SUBSYSTEM=="usb", ATTR{idVendor}=="1050", MODE="0666"' | \
  sudo tee /etc/udev/rules.d/70-yubikey.rules

sudo udevadm control --reload-rules
sudo udevadm trigger
```

Unplug the YubiKey, plug it back in, and restart `pcscd`:

```bash
sudo systemctl restart pcscd.socket pcscd.service
```

### "LIBUSB_ERROR_BUSY" in pcscd logs

Another program is using the YubiKey, most likely GnuPG's `scdaemon`. Tell it to go through `pcscd`, so that both can use the key:

```bash
echo -e "disable-ccid\npcsc-shared" >> ~/.gnupg/scdaemon.conf
gpgconf --kill scdaemon
```

### Decryption hangs and the YubiKey LED glows steadily

If the light were flashing, the YubiKey would be waiting for you to touch it. A steady light means that another program has the card, usually `scdaemon`. Matcha stops that before it decrypts, and tries `gpg` after 20 seconds. If it still hangs, stop it yourself:

```bash
gpgconf --kill scdaemon
```

If this keeps happening, let the two programs [share the card](#libusb-error-busy-in-pcscd-logs).

### A pinentry dialog appears and breaks the TUI

Matcha normally prevents this by adding a line to the settings of `gpg-agent`. If it isn't allowed to write to your GnuPG directory, add the line yourself:

```bash
echo "allow-preset-passphrase" >> ~/.gnupg/gpg-agent.conf
gpg-connect-agent reloadagent /bye
```

### "PIN verification failed"

If you've never changed the PIN, it's `123456`. You should change it: run `gpg --card-edit`, then `passwd`.

After three wrong attempts the PIN is locked. To reset it, run `gpg --card-edit`, then `admin`, then `passwd`. You need the Admin PIN for this, which is `12345678` unless you've changed it.

### "No PGP keys found in keyring"

The file you exported may be empty or damaged. These commands should show your key:

```bash
gpg --show-keys ~/.config/matcha/pgp/public.asc
gpg --show-keys ~/.config/matcha/pgp/private.asc
```

### Signature shows as "Unverified"

Matcha doesn't have the sender's key and couldn't find it either. Ask the sender for it and save it here:

```
~/.config/matcha/pgp/<sender-email>.asc
```
