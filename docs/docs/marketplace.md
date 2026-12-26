# Plugin Marketplace

The marketplace is where people share plugins for Matcha. You can look through them at [marketplace.matcha.email](https://marketplace.matcha.email) or without leaving Matcha. If you'd like to write one yourself, start with the [plugin documentation](/Features/Plugins).

## Installing Plugins

### From the Marketplace Website

Find a plugin on [marketplace.matcha.email](https://marketplace.matcha.email) and click "Install".

### From the CLI

If you know the name of the plugin, one command is enough:

```bash
matcha install <plugin_name>
```

### From the TUI

Open Plugin Marketplace in the main menu, move to a plugin with the arrow keys and press `enter`.

## Security & Trust

### Verification Process

Every plugin that's submitted gets an automatic scan, which looks for things a plugin has no business doing, such as `os.execute`, `io.popen` or anything from `debug`. If the scan finds something suspicious, someone from the Matcha team looks at the plugin.

The marketplace also stores a SHA256 hash of each plugin. When you install one with `matcha install`, Matcha compares the file it downloaded with that hash, so you'd notice if the file had been changed in the meantime.

### Trust Indicators

Plugins that passed the checks are marked as verified safe. Authors can be verified too, which means we know and trust the GitHub account behind the plugin. If both are true, the plugin installs without any questions.

### Untrusted Sources

If a plugin hasn't been verified, or its author hasn't, `matcha install` says so and asks whether you want to go on. For an unknown author it also shows the GitHub profile. It asks as well if the hash doesn't match. In that case, *say no* unless you know why the file is different.

## Submitting Plugins

You can submit a plugin on the [submission page](https://marketplace.matcha.email/submit). It has to be written in Lua, use the [Matcha plugin API](/Features/Plugins#api-reference), and be in a public repository on GitHub or GitLab. The form asks for the details, the code and its SHA256 hash.

After that, it's scanned and reviewed. Once it's approved, everyone can install it.

## For Developers

### Trusted Maintainer Program

If you've published good plugins, keep them up to date and take security seriously, you can apply on GitHub to become a verified maintainer. Your plugins then get a badge and skip the manual review, and people who install them aren't asked whether they trust you.

## Migration from Old Registry

Before the marketplace, plugins were listed in a file called `registry.json`. We're phasing that out. Plugins from it still work, and `matcha install` still looks there when the marketplace doesn't have a plugin, but please submit new ones to the marketplace. If you have a plugin in the old list, it's worth moving it over.
