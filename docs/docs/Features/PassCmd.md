# Password Command (`pass_cmd`)

If your passwords are in a password manager, Matcha can get them from there and doesn't need to store them. This works with [pass](https://www.passwordstore.org/), [gopass](https://github.com/gopasspw/gopass), [age](https://github.com/FiloSottile/age) and any other program that can print a password. If you've used `PassCmd` in [isync](https://isync.sourceforge.io/mbsync.html) or `passwordeval` in [msmtp](https://marlam.de/msmtp/msmtp.html), it's the same idea.

## Configuration

Add `pass_cmd` to the account in `~/.config/matcha/config.json`:

```json
{
  "accounts": [
    {
      "id": "unique-id-1",
      "name": "John Doe",
      "email": "john@example.com",
      "service_provider": "custom",
      "imap_server": "imap.example.com",
      "smtp_server": "smtp.example.com",
      "pass_cmd": "pass show email/john@example.com"
    }
  ]
}
```

Matcha runs the command with `sh -c` when it starts and uses what it prints as the password, without the line break at the end. The password is never written to `config.json` or to the keyring.

Commands such as `matcha list` and `matcha send` only run it for the account they need. If the daemon does the work, they don't run it at all.

## Examples

### pass / gopass

```json
"pass_cmd": "pass show email/john@example.com"
```

```json
"pass_cmd": "gopass show -o email/john@example.com"
```

### age-encrypted file

```json
"pass_cmd": "age --decrypt -i ~/.age/key.txt ~/.secrets/mail.age"
```

### Custom script

```json
"pass_cmd": "/home/john/.local/bin/get-mail-password.sh"
```

Your script has to print the password and exit with `0`.

## Notes

If an account has a `pass_cmd`, that's the only place Matcha looks for its password. It ignores the keyring and any password stored in an encrypted config. The same password is used for sending, so such an account can't have a separate SMTP password.

You can edit the account in Settings → Accounts without losing the command. Only typing a new password there replaces it.

If the command fails, Matcha writes the error to its log and goes on with an empty password, so what you'll notice is a failed login. Try the command in your shell first.

It also works together with [encryption](/Features/Encryption). The command is then stored in the encrypted config.
