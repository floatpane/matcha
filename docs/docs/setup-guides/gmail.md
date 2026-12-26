---
title: Gmail
sidebar_position: 1
---

# Gmail setup

Google doesn't let mail programs use your normal password. There are two ways around that. With OAuth2, you sign in through your browser. We recommend this one, although it takes a while to set up. An app password is quicker: Google makes a separate password that you enter in Matcha.

## Option A: OAuth2 (recommended)

To let you sign in, Google wants an "app" that asks for access. You create one for yourself, and only you will use it.

You also need Python 3 on your computer.

### 1. Create a Google Cloud project

Go to [console.cloud.google.com](https://console.cloud.google.com), open the project menu at the top and choose New Project. Call it "Matcha" or anything you like, and click Create.

![Create Google Cloud project](../assets/setup-guides/gmail/oauth-create-project.png)

### 2. Enable the Gmail API

In the menu on the left, go to APIs & Services → Library. Search for Gmail API, open it and click Enable.

![Enable Gmail API](../assets/setup-guides/gmail/oauth-enable-gmail-api.png)

### 3. Configure the OAuth consent screen

Go to APIs & Services → OAuth consent screen, choose External and click Create. Enter "Matcha" as the name and your own address for both email fields, then click Create again.

Two more things are needed here. Under Data access on the left, search for `Gmail`, check it, and click Update and then Save. Under Audience, click Add Users in the Test Users section, enter your Gmail address and save.

![OAuth consent screen](../assets/setup-guides/gmail/oauth-consent-screen.png)

Your app is now in testing mode, and it can stay that way. The only drawback is that Google signs you out *every 7 days*. When that happens, repeat [step 6](#_6-authorize-your-gmail-account).

### 4. Create OAuth credentials

Go to Clients and click Create Client at the top. Choose Desktop app as the type, give it any name and click Create. Copy the client ID and the client secret.

![Create OAuth credentials](../assets/setup-guides/gmail/oauth-create-credentials.png)

### 5. Save your client credentials

Put them in a new file, `~/.config/matcha/oauth_client.json`:

```json
{
  "client_id": "YOUR_CLIENT_ID",
  "client_secret": "YOUR_CLIENT_SECRET"
}
```

### 6. Authorize your Gmail account

```bash
matcha oauth auth your@gmail.com
```

If you didn't create the file in step 5, pass the credentials here:

```bash
matcha oauth auth your@gmail.com --client-id YOUR_ID --client-secret YOUR_SECRET
```

Your browser opens. Sign in and allow the access. Google warns you that it hasn't verified the app. That's expected, since it's your own, so click Continue.

![Browser authorization](../assets/setup-guides/gmail/oauth-browser-auth.png)

When it worked, your terminal says "Authorization complete!".

### 7. Add your account in Matcha

In Matcha, go to Settings → Accounts and add an account. Choose `gmail` as the provider and `oauth2` as the auth method. The display name is what people see when you write to them. The username is your Gmail address, and the email address is usually the same.

If you want to send from another address that you've verified in Gmail, enter it under Send As Email. Otherwise leave that empty. You don't need a password.

![OAuth account setup in Matcha](../assets/setup-guides/gmail/oauth-add-account.png)

### Managing OAuth tokens

```bash
matcha oauth auth your@gmail.com      # sign in again
matcha oauth token your@gmail.com     # print a fresh access token
matcha oauth revoke your@gmail.com    # revoke and delete the stored tokens
```

## Option B: App Password

### 1. Enable 2-Step Verification

Google only offers app passwords if you use 2-Step Verification. If you don't have it yet, go to [myaccount.google.com](https://myaccount.google.com), open Security and click 2-Step Verification. Google then takes you through it.

### 2. Create an App Password

Open the [app passwords page](https://myaccount.google.com/apppasswords) and sign in again if it asks. Enter a name such as "Matcha", create the password and copy it. It has 16 characters.

*Treat it like your normal password.* Anyone who has it can read all of your mail. Matcha only keeps it on your computer, and we never see it.

![Generate Google App Password](../assets/setup-guides/gmail/generate-app-password.jpg)

### 3. Add your account in Matcha

In Matcha, go to Settings → Accounts and add an account. Choose `gmail` as the provider and enter the name that people should see. The username is your Gmail address, and the email address is usually the same. As the password, use the 16 characters you just copied.

![Enter Gmail and app password in Matcha](../assets/setup-guides/gmail/google-add-account.png)

## Troubleshooting

If Matcha says the credentials are invalid, make sure you've entered the app password and not your normal one. If that doesn't help, delete the app password in your Google account, make a new one and enter that in Matcha.

If you can't find the page for app passwords, check that 2-Step Verification is on. Some companies and schools don't allow app passwords at all.

If Google shows a warning about an unverified app and there's no Continue button, click Advanced and then "Go to Matcha (unsafe)".

If signing in through the browser worked before and now doesn't, your access has expired or was revoked. Run `matcha oauth auth your@gmail.com` again.

If you get the message "python3 not found", install Python 3, for example with `brew install python3` or `apt install python3`.
