---
title: iCloud
sidebar_position: 2
---

# iCloud Mail setup

Apple doesn't let mail programs use your normal password. You need an app-specific password, which is a separate one just for Matcha.

## 1. Enable two-factor authentication (if not enabled)

Apple only offers app-specific passwords if you use two-factor authentication. Most people already do. If you don't, open Settings on your iPhone or iPad, tap your name, then Sign-In & Security, and turn it on there. On a Mac, it's in the same place in System Settings.

![MacOS settings](../assets/setup-guides/icloud/settings.jpg)

## 2. Generate an app-specific password

Sign in at [account.apple.com](https://account.apple.com). In the Sign-In and Security section, click App-Specific Passwords.

![App-specific password generation](../assets/setup-guides/icloud/account.png)

Click "Generate an app-specific password", enter a name such as "Matcha", and click Create.

![App-specific password creation](../assets/setup-guides/icloud/app-specific.png)

Copy the password you see. (The one in the picture doesn't work anymore.)

![Generated password](../assets/setup-guides/icloud/password.png)

*Treat it like your normal password* and don't share it with anyone. Matcha only keeps it on your computer, and we never see it.

## 3. Add your account in Matcha

In Matcha, go to Settings → Accounts and add an account.

![Matcha Add Account view](../assets/setup-guides/icloud/matcha.png)

Choose `icloud` as the provider. The display name is what people see when you write to them. The username is the address you use to sign in to your Apple Account, and the email address is usually the same. As the password, use the one you just made.

If you have more than one iCloud address, or your own domain with iCloud, you can add each address as a separate account. They can all use the same app-specific password.

## Troubleshooting

If Matcha says the credentials are invalid, make sure you've entered the app-specific password and not your normal one. If that doesn't help, delete it at [account.apple.com](https://account.apple.com), make a new one and enter that in Matcha.

If you can't find App-Specific Passwords, two-factor authentication isn't on yet.
