# Encryption

Matcha can encrypt the data it keeps on your computer: your settings, your account passwords and its copies of your mail. You choose a password and enter it every time you start Matcha. The password isn't stored anywhere, which also means that *nobody can help you if you forget it*. There is no way to reset it or to get the data back.

## Enabling Encryption

Open Settings from the main menu and choose App Encryption. Enter a password twice and press Enable Encryption.

Matcha encrypts everything right away and moves your account passwords from the system's keyring into the encrypted `config.json`. If Matcha is closed before it's done, it finishes the next time you unlock it. If it can't write a file, for example because the disk is full, it decrypts everything again and encryption stays off.

## Unlocking Matcha

From now on, Matcha starts with a lock screen. Enter your password and press `enter`. If you mistype it, you can try again as often as you like. `ctrl+c` quits.

## Disabling Encryption

Open Settings, choose App Encryption and press `enter`. Matcha asks "Disable encryption?", and `y` confirms.

Your files are turned back into plain JSON and your account passwords return to the keyring, so the keyring has to be working. If Matcha is closed or can't write a file along the way, encryption stays on. Unlock Matcha as usual and try again.

## Important Notes

The encryption protects the files on your disk. While Matcha is open and unlocked, the data is in memory and readable.

The [daemon](/Features/DAEMON) never gets your password, so it can't read encrypted data and doesn't run while encryption is on. Matcha fetches your mail itself instead. When it's closed, nothing syncs and you won't be notified about new mail.

Two things are *not* encrypted: PGP keys and S/MIME certificates that your settings point to, because those are your own files, and the OAuth2 tokens for Gmail and Outlook, which are stored separately.

Turning encryption on or off empties the store of downloaded emails. Matcha downloads an email again when you open it.

## How it works

The key is derived from your password with Argon2id, and the files are encrypted with AES-256-GCM. The information needed to check your password is in `~/.config/matcha/secure.meta`. All of this is done by a library we wrote for the purpose, [go-secretbox](https://github.com/floatpane/go-secretbox), which has its own [technical documentation](https://secretbox.floatpane.com).
