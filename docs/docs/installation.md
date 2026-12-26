---
title: Installation Guide
sidebar_position: 2
---

# Installation Guide

## MacOS

### Homebrew

Homebrew is the easiest way to install Matcha on a Mac:

```bash
brew install --cask floatpane/matcha/matcha
```

Then start it:

```bash
matcha
```

There is [another program called Matcha](https://github.com/piqoni/matcha). If you have that one installed, rename one of the two executables so they don't clash.

### Manual Binary Download

Every version is also on the [releases page](https://github.com/floatpane/matcha/releases). Download the archive for your processor: the names end in `darwin_arm64.tar.gz` for Apple silicon and `darwin_amd64.tar.gz` for Intel. Extract it, then move the program somewhere in your path:

```bash
mv matcha /usr/local/bin/
chmod +x /usr/local/bin/matcha
```

After that, `matcha` starts it from any directory.

## Linux

Homebrew on Linux only has nightly versions. We [stopped publishing stable releases there](https://github.com/floatpane/matcha/pull/1360) with v0.40.0, so use one of the methods below for those.

### Snap

```bash
sudo snap install matcha
```

### Flatpak

```bash
flatpak install https://matcha.email/matcha.flatpakref
```

Flatpak doesn't add apps to your `PATH`, so start Matcha like this:

```bash
flatpak run com.floatpane.matcha
```

### AUR (Arch Linux) (unofficial)

```bash
yay -S matcha-client-bin
```

We don't maintain this package, so use it at your own risk. If something is wrong with it, please contact its maintainer, [Dominiquini](https://github.com/Dominiquini).

### Nix

To try Matcha without installing it, run the [Nix](https://nixos.org/) flake:

```bash
nix run github:floatpane/matcha
```

To keep it, add it to your profile:

```bash
nix profile install github:floatpane/matcha
```

### Manual Binary Download

Download the archive for your processor from the [releases page](https://github.com/floatpane/matcha/releases). The names end in `linux_amd64.tar.gz` or `linux_arm64.tar.gz`. Extract it and move the program into your path:

```bash
mv matcha /usr/local/bin/
```

Then run `matcha`.

## Windows

### WinGet

This is the easiest way to install Matcha on Windows:

```powershell
winget install --id=floatpane.matcha
```

### Manual Binary Download

Download Matcha from the [releases page](https://github.com/floatpane/matcha/releases) and put the executable in a folder where it can stay, such as `C:\CLI Tools\Matcha\`.

Windows also needs to know where to look for it. Search the Start menu for "environment variables" and open "Edit the system environment variables", then click "Environment Variables..." near the bottom of the window. Double-click `Path` under the user variables to change it for yourself only, or under the system variables to change it for everyone on the computer. Click "New", enter the folder you put Matcha in, and close all the windows with "OK".

Open a new terminal afterwards, since the ones already open still have the old path.

### WSL

Matcha also runs in the [Windows Subsystem for Linux](https://learn.microsoft.com/en-us/windows/wsl/install). Once WSL is set up, follow the [Linux instructions](#linux) in its terminal.

## Building from Source

Most people don't need this. It's useful if you want to work on Matcha or need a build of your own. You need Go and a copy of the repository, and then:

```bash
go build .
```
