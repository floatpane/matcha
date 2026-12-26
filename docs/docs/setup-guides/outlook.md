---
title: Outlook
sidebar_position: 3
---

# Microsoft Email

This guide is for personal Outlook and Hotmail accounts. Microsoft only lets programs into your mail if they're registered, so you'll register an app of your own and then sign in through it. It takes some clicking, but you only have to do it once. If it's too much for you, you can try an [app password](#alternative-app-password), which doesn't work for everyone.

You also need Python 3 on your computer.

## Microsoft Entra

[Entra](https://www.microsoft.com/en-us/security/business/microsoft-entra) is where Microsoft manages accounts and apps.

### Azure Account

To use it, you need an [Azure account](https://azure.microsoft.com/free/). Create one with your Outlook address. Microsoft asks for a credit card, but you won't be charged for anything in this guide.

Your account comes with a "tenant" called Default Directory. A tenant is simply a place where users and apps are kept. You can see its name in the top right corner of the [Entra admin center](https://entra.microsoft.com/#home), below your own.

### Register an Application

In the admin center, go to Identity → Applications → App registrations and click New registration. If you have several tenants, use the settings icon at the top to choose the right one first.

Give the app a name, such as "Matcha" and your username. Under "Who can use this application or access this API?", choose "Accounts in any organizational directory (Any Microsoft Entra ID tenant - Multitenant) and personal Microsoft accounts (e.g. Skype, Xbox)". *Don't skip this*, because personal accounts can't sign in with the other options.

Microsoft has [its own guide](https://learn.microsoft.com/en-us/entra/identity-platform/quickstart-register-app?tabs=certificate) for this step, in case the pages look different by now.

### Giving the App Scopes

Now you decide what the app may do. Go to App registrations → All applications, open your app and choose API permissions. Click "Add a permission", then Microsoft Graph, then Delegated permissions, and check these:

```
email
offline_access
User.Read
Mail.ReadWrite
Mail.Send
IMAP.AccessAsUser.All
SMTP.Send
```

Then click "Grant admin consent for Default Directory".

### Platform Configuration

In the menu of your app, go to Authentication and click "Add a platform". Choose Web, since the other types don't work with a client secret. Enter this as the redirect URI:

```
http://localhost:8189
```

### Setting Up a Client Secret

Go to Certificates & secrets → Client secrets and click New client secret. Copy the value right away, because *Microsoft only shows it once*. The secret expires on the date you choose here, and you'll need to make a new one then.

Finally, open Overview and copy the application (client) ID.

## Using Matcha

### 1. Save your client credentials

Put both in a new file, `~/.config/matcha/oauth_client_outlook.json`:

```json
{
  "client_id": "YOUR_APPLICATION_CLIENT_ID",
  "client_secret": "YOUR_CLIENT_SECRET_VALUE"
}
```

### 2. Authentication

```bash
matcha oauth auth your@outlook.com
```

If you didn't create the file, pass the credentials here:

```bash
matcha oauth auth your@outlook.com --provider outlook --client-id YOUR_ID --client-secret YOUR_SECRET
```

Sign in with your Outlook account in the browser and allow the access. When it worked, your terminal says "Authorization complete!".

### 3. Enabling IMAP in Outlook

Outlook doesn't let mail programs in unless you allow it. Go to [outlook.com](https://outlook.com), open Settings → Mail → Forwarding and IMAP, turn on "Let devices and apps use IMAP" and save.

### 4. Add your account in Matcha

In Matcha, go to Settings → Accounts and add an account. Choose `outlook` as the provider and `oauth2` as the auth method. The display name is what people see when you write to them. The username is your Outlook address, and the email address is usually the same. You don't need a password.

### Managing OAuth tokens

```bash
matcha oauth auth your@outlook.com      # sign in again
matcha oauth token your@outlook.com     # print a fresh access token
matcha oauth revoke your@outlook.com    # revoke and delete the stored tokens
```

## Alternative: App Password

An app password is a separate password that Microsoft makes for one program.

### 1. Enable two-step verification

App passwords are only available with two-step verification. You can turn it on at [account.microsoft.com/security](https://account.microsoft.com/security).

### 2. Create an App Password

Go to [account.live.com/proofs/manage/additional](https://account.live.com/proofs/manage/additional). Under App passwords, click "Create a new app password" and copy it.

### 3. Add your account in Matcha

Do the same as in [step 4 above](#_4-add-your-account-in-matcha), but enter the app password as the password and don't choose `oauth2`.

## Troubleshooting

If you use an app password and get an error about parsing or an unexpected answer, use OAuth2. Some of Outlook's error messages can't be read by mail programs.

If the page where you sign in doesn't ask for any permissions, check that you've added all of them in Entra. `IMAP.AccessAsUser.All`, `SMTP.Send` and `offline_access` are the important ones.

If signing in worked before and now doesn't, run `matcha oauth auth your@outlook.com` again. If that fails too, your client secret has probably expired. Make a new one in Entra and put it in `oauth_client_outlook.json`.

If you can't find app passwords, two-step verification isn't on yet.

If you get the message "python3 not found", install Python 3 with your package manager.
