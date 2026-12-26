# S/MIME Email Security

S/MIME lets you sign emails, so that people can check they're really from you, and encrypt them, so that only the recipients can read them. It's mostly used in companies. If you're wondering whether you need this or PGP, see [the comparison](/Features/PGP#pgp-vs-s-mime).

Matcha also checks the signatures on emails you receive and decrypts the ones that were encrypted for you. Each account can have its own certificate.

## Setting Up S/MIME

### 1. Obtain a Certificate

You need a certificate and its private key. Your company may give you one, or you can get one from a certificate authority. To try things out, you can also [make your own](#creating-a-self-signed-certificate).

### 2. Configure in Matcha

Open Settings, select your account and enter the paths to your certificate and your private key, both in PEM format. If you want to sign everything you send, turn on Sign by Default.

In `~/.config/matcha/config.json`, it looks like this:

```json
{
  "accounts": [
    {
      "email": "you@example.com",
      "smime_cert": "/home/you/.certs/cert.pem",
      "smime_key": "/home/you/.certs/private.pem",
      "smime_sign_by_default": true
    }
  ]
}
```

### 3. Sending Signed Emails

With Sign by Default on, there's nothing else to do. Otherwise, turn on Sign in the row under the text when you write an email. Most mail programs show the recipient that the email came from you and wasn't changed on the way.

### 4. Sending Encrypted Emails

In the same row, there's a switch called Encrypt S/MIME. Move to it with `tab` and press `space` or `enter`, or click it. A check mark shows that it's on. It only appears once you have a certificate for at least one of the recipients. When you reply to an encrypted email or forward it, it's on from the start.

While it's on, the email is *never sent unencrypted*. If a recipient's certificate is missing, Matcha doesn't send the email and tells you whose it needs. You can then add it or turn encryption off.

To encrypt an email to someone, you need their public certificate. Save it under their address:

```
~/.config/matcha/certs/alice@example.com.pem
```

Matcha always encrypts to your own certificate as well, so you can read the email in your Sent folder.

## Creating a Self-Signed Certificate

A certificate you made yourself is fine for testing, or between people who know each other. Nobody else will trust it.

### Generate the Certificate and Key

Put in your own name and address:

```bash
mkdir -p ~/.certs

openssl req -x509 -newkey rsa:4096 -keyout ~/.certs/private.pem -out ~/.certs/cert.pem \
  -days 365 -nodes -subj "/CN=Your Name/emailAddress=you@example.com"
```

The certificate is valid for a year. Change `-days` if you want it to last longer. `-nodes` means that the private key isn't protected by a passphrase, so the next step matters.

### Protect the Private Key

```bash
chmod 600 ~/.certs/private.pem
```

### Trusting Your Self-Signed Certificate

Mail programs will warn about your signature until the certificate is added to the list of trusted ones. You have to do that on your computer, and your recipients on theirs.

#### macOS

For everyone who uses the computer:

```bash
sudo security add-trusted-cert -d -r trustRoot \
  -k /Library/Keychains/System.keychain ~/.certs/cert.pem
```

Only for yourself:

```bash
security add-trusted-cert -r trustRoot \
  -k ~/Library/Keychains/login.keychain-db ~/.certs/cert.pem
```

#### Linux (Debian/Ubuntu)

```bash
sudo cp ~/.certs/cert.pem /usr/local/share/ca-certificates/my-smime.crt
sudo update-ca-certificates
```

#### Linux (Fedora/RHEL)

```bash
sudo cp ~/.certs/cert.pem /etc/pki/ca-trust/source/anchors/my-smime.pem
sudo update-ca-trust
```

### Verify the Certificate

The first command shows what's in the certificate, and the second checks whether your system trusts it:

```bash
openssl x509 -in ~/.certs/cert.pem -text -noout
openssl verify ~/.certs/cert.pem
```

## Supported Key Formats

Certificates and keys have to be PEM files, which are text. The first line of the private key tells you its format. `BEGIN PRIVATE KEY` (PKCS#8) is the best choice, and `BEGIN RSA PRIVATE KEY` (PKCS#1) works as well. Keys that start with `BEGIN EC PRIVATE KEY` can only be used to decrypt emails.
