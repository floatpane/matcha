# Encryption

Matcha supports optional full-disk encryption of all local data using a password you choose. The password is never stored anywhere — not on disk, not in the OS keyring, not in environment variables. You enter it each time you open matcha.

## Architecture

```mermaid
flowchart TD
    subgraph LOCK["Startup"]
        UI["Lock Screen UI"]
    end

    subgraph VAULT["go-secretbox Vault"]
        PWD["User Password"]
        ARG["Argon2id KDF"]
        KEY["AES-256-GCM Key"]
        META["secure.meta"]
    end

    subgraph DATA["Protected Local Data"]
        CFG["~/.config/matcha/config.json, with account passwords"]
        CACHE["Per-folder email cache"]
        FCACHE["folder_cache.json"]
    end

    UI -->|"Enter password"| PWD
    PWD --> ARG
    ARG --> KEY
    KEY -->|"decrypt"| META
    META -->|"derive file keys"| CFG
    META -->|"derive file keys"| CACHE
    META -->|"derive file keys"| FCACHE
```

Encryption is powered by [**go-secretbox**](https://github.com/floatpane/go-secretbox). Full specification and technical details are at [secretbox.floatpane.com](https://secretbox.floatpane.com).

## Enabling Encryption

1. Open **Settings** from the main menu.
2. Select **App Encryption**.
3. Enter a password and confirm it.
4. Press **Enable Encryption**.

All existing data files will be encrypted immediately, and your account passwords move from the OS keyring into the encrypted `config.json`. On next launch, matcha will prompt for your password before showing anything.

If matcha is closed before it has finished, it encrypts the remaining files the next time you unlock it. If a file cannot be written, for example because the disk is full, matcha decrypts everything again and encryption stays off.

## Unlocking Matcha

When encryption is enabled, matcha shows a lock screen on startup: the Matcha logo above a card titled **Matcha is locked** with a password field, and `enter: unlock • ctrl+c: quit` along the bottom.

Enter your password to decrypt and proceed. If the password is wrong, you'll see an error under the card and can try again.

## Disabling Encryption

1. Open **Settings** from the main menu.
2. Select **App Encryption** and press `enter` to turn encryption off.
3. Confirm with **y** when asked **Disable encryption?**

All files will be decrypted back to plain JSON, account passwords will be restored to the OS keyring, and the `secure.meta` file will be removed.

If matcha is closed or cannot write a file before it has finished, encryption stays on. Unlock matcha as usual and disable it again.

## Important Notes

- **If you forget your password, your data cannot be recovered.** There is no reset mechanism.
- The encryption protects data at rest. Once unlocked, data is decrypted in memory for the session.
- Enabling or disabling encryption empties the cache of email bodies. Matcha downloads an email again the next time you open it.
- The background daemon never gets your password, so it cannot read encrypted data. While encryption is on, matcha syncs mail itself and the daemon stops; there is no background sync or new-mail notification while matcha is closed.
- PGP keys and S/MIME certificates referenced by path in your config are not encrypted by matcha (they are external files managed by you).
- OAuth2 tokens are managed separately and are not covered by this encryption.
