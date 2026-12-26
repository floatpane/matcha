# Plugins

You can extend Matcha with plugins written in Lua. A plugin can react when mail arrives, change how emails are shown, add keyboard shortcuts, help you write and talk to web services.

If you only want to use plugins that others have made, have a look at the [marketplace](/marketplace). The rest of this page is mostly about writing your own.

## Getting Started

### Plugin Location

Plugins go in `~/.config/matcha/plugins/`, and Matcha loads them when it starts. A plugin is either a single `.lua` file or a directory with an `init.lua` in it:

```
~/.config/matcha/plugins/
├── hello.lua
├── notify_github.lua
└── my_plugin/
    └── init.lua
```

### Your First Plugin

Save this as `~/.config/matcha/plugins/hello.lua`:

```lua
local matcha = require("matcha")

matcha.on("startup", function()
  matcha.log("hello plugin loaded")
end)
```

Restart Matcha, and `hello plugin loaded` appears in the log.

## API Reference

Everything is in the `matcha` module:

```lua
local matcha = require("matcha")
```

### matcha.on(event, callback)

Runs your function whenever something happens. The [events](#events) are listed further down.

```lua
matcha.on("email_received", function(email)
  matcha.log("New email from: " .. email.from)
end)
```

### matcha.log(message)

Writes a message to Matcha's log, which goes to stderr. This is handy when you're looking for a mistake.

```lua
matcha.log("something happened")
```

### matcha.set_status(area, text)

Shows a short text in a help bar until you change it. The area is `"inbox"`, `"composer"` or `"email_view"`. In the inbox, the text is at the right end of the bar. An empty text removes it.

```lua
matcha.set_status("inbox", "5 unread")
matcha.set_status("composer", "420 chars")
matcha.set_status("inbox", "")
```

### matcha.set_compose_field(field, value)

Changes a field of the email that's being written. The field is `"to"`, `"cc"`, `"bcc"`, `"subject"` or `"body"`. This only works while the composer is open, for example in a `composer_updated` callback, and the change is made after your function returns.

This adds a Bcc to every email:

```lua
matcha.on("composer_updated", function(state)
  if state.bcc == "" then
    matcha.set_compose_field("bcc", "archive@example.com")
  end
end)
```

### matcha.bind_key(key, area, description, callback)

Adds a keyboard shortcut. `key` is written as in [keybinds](/Features/Keybinds#key-syntax), such as `"g"` or `"ctrl+k"`. `area` is `"inbox"`, `"email_view"` or `"composer"`, and `description` is the short text for the help bar.

In the inbox and the email view, your function gets the selected email, with the same fields as in [`email_received`](#email-received). In the composer it gets what has been written so far, as in [`composer_updated`](#composer-updated).

Keys that type a character don't work while someone is typing, so use something like `"ctrl+g"` in the composer.

```lua
matcha.bind_key("ctrl+i", "inbox", "info", function(email)
  if email then
    matcha.notify("Subject: " .. email.subject, 3)
  end
end)

matcha.bind_key("ctrl+g", "composer", "greeting", function(state)
  matcha.set_compose_field("body", "Hi there,\n\n" .. state.body)
end)
```

### matcha.http(options)

Makes an HTTP request. The options are `url`, `method`, `headers` and `body`. Only `url` is required, and the method is `"GET"` unless you say otherwise.

If it works, you get a table with the `status` (a number), the `body` and the `headers`, whose names are in lowercase. If it doesn't, you get `nil` and an error message.

```lua
local res, err = matcha.http({ url = "https://api.example.com/status" })
if err then
  matcha.log("error: " .. err)
  return
end
matcha.log("status: " .. res.status)
```

This one sends JSON:

```lua
local res, err = matcha.http({
  url     = "https://example.com/webhook",
  method  = "POST",
  headers = { ["Content-Type"] = "application/json" },
  body    = '{"text":"New email received!"}',
})
```

Requests are given up after 10 seconds, and you get at most 1 MB of the response. Only `http` and `https` addresses are allowed.

### matcha.prompt(placeholder, callback)

Asks for some text in the composer. Your function gets it when the user presses `enter`. If they press `esc`, it isn't called.

This only works inside a `bind_key` callback for the composer.

```lua
matcha.bind_key("ctrl+r", "composer", "rewrite", function(state)
  matcha.prompt("Enter instruction:", function(input)
    matcha.log("User typed: " .. input)
  end)
end)
```

### matcha.mark_read(uid, account_id, folder)

Marks an email as read, in Matcha and on the server, after your function returns. POP3 servers can't store this, so for them Matcha only remembers it on your computer.

```lua
matcha.bind_key("ctrl+r", "inbox", "mark read", function(email)
  if email then
    matcha.mark_read(email.uid, email.account_id, email.folder)
  end
end)
```

### matcha.mark_unread(uid, account_id, folder)

The same, but marks the email as unread.

```lua
matcha.bind_key("ctrl+u", "inbox", "mark unread", function(email)
  if email then
    matcha.mark_unread(email.uid, email.account_id, email.folder)
  end
end)
```

### matcha.suppress_auto_read()

Matcha marks an email as read when you open it. Call this in an `email_viewed` callback to prevent that. Anywhere else, it does nothing.

```lua
matcha.on("email_viewed", function(email)
  if email.from:find("newsletter@") then
    matcha.suppress_auto_read()
  end
end)
```

### matcha.notify(message [, seconds])

Shows a [notification](/Features/UI#notifications) in the corner of the screen. It stays for 2 seconds unless you pass another number.

```lua
matcha.notify("You have new mail!")
matcha.notify("Important!", 5)
matcha.notify("Quick flash", 0.5)
```

### matcha.store_set(key, value)

Saves a string that's still there after a restart. Every plugin has its own storage and can't see what others have saved.

```lua
matcha.store_set("last_seen_uid", "12345")
```

### matcha.store_get(key)

Returns a saved string, or `nil` if there isn't one.

```lua
local uid = matcha.store_get("last_seen_uid")
if uid then
  matcha.log("last seen: " .. uid)
end
```

### matcha.store_delete(key)

Deletes a saved string. It's fine if it doesn't exist.

```lua
matcha.store_delete("last_seen_uid")
```

Storage belongs to a plugin, so these functions need to know which one is calling. If they can't tell, `store_set` raises an error so that you don't lose data without noticing, while `store_get` and `store_delete` do nothing.

### matcha.store_keys()

Returns the names of everything your plugin has saved, in alphabetical order.

```lua
for _, key in ipairs(matcha.store_keys()) do
  matcha.log("stored key: " .. key)
end
```

## Events

### startup

Happens once, when Matcha has started and all plugins are loaded.

```lua
matcha.on("startup", function()
  matcha.log("plugin ready")
end)
```

### shutdown

Happens when Matcha closes.

```lua
matcha.on("shutdown", function()
  matcha.log("goodbye")
end)
```

### email_received

Happens for every email that has arrived since the folder was last fetched.

```lua
matcha.on("email_received", function(email)
  matcha.log(email.from .. ": " .. email.subject)
end)
```

The email is a table with these fields:

```
uid           number     ID of the email
from          string     sender
to            table      list of recipients
subject       string     subject
date          string     date, in ISO 8601 format
is_read       boolean    whether it has been read
account_id    string     ID of the account
folder        string     name of the folder, such as "INBOX"
```

### email_viewed

Happens when you open an email. You get the same table as in `email_received`.

```lua
matcha.on("email_viewed", function(email)
  matcha.log("Reading: " .. email.subject)
end)
```

### email_send_before

Happens just before an email is sent.

```lua
matcha.on("email_send_before", function(email)
  matcha.log("Sending to: " .. email.to)
end)
```

The table has the fields `to`, `cc`, `subject` and `account_id`. All of them are strings, including the recipients.

### email_send_after

Happens after an email was sent. If sending fails, it doesn't happen. Your function gets no arguments.

```lua
matcha.on("email_send_after", function()
  matcha.notify("Email sent!")
end)
```

### folder_changed

Happens when you go to another folder. You get its name.

```lua
matcha.on("folder_changed", function(folder)
  matcha.log("Now viewing: " .. folder)
end)
```

### composer_updated

Happens on every keystroke in the composer, so keep your function fast.

```lua
matcha.on("composer_updated", function(state)
  matcha.set_status("composer", state.body_len .. " chars")
end)
```

You get a table with `body`, `subject`, `to`, `cc` and `bcc`, all strings, and `body_len`, the length of the text in bytes.

### email_body_render

Happens right before the text of an email is shown, and lets you change it. Your function gets three things: the email, the text as it's about to be shown, and the original text or HTML of the message. Return a new text to show that, or `nil` to leave everything as it is.

This one makes every TODO red and removes a footer:

```lua
matcha.on("email_body_render", function(email, rendered, raw)
  rendered = rendered:gsub("TODO", function(m)
    return matcha.style(m, { color = "#ff0000", bold = true })
  end)
  rendered = rendered:gsub("%-%-%-%s*Sent via Tracker.*$", "")
  return rendered
end)
```

And this one uses the original message to count the links in it:

```lua
matcha.on("email_body_render", function(email, rendered, raw)
  local urls = {}
  for url in raw:gmatch("https?://[%w%-_%.~%?=&/%%#:]+") do
    urls[#urls + 1] = url
  end
  if #urls == 0 then return rendered end
  local header = matcha.style("URLs: " .. #urls, { bold = true })
  return header .. "\n\n" .. rendered
end)
```

`matcha.style(text, opts)` gives a text colors and other styles. `color` and `bg` can be hex values (`"#rrggbb"`), names (`"red"`) or ANSI color numbers as strings. `bold`, `italic`, `underline`, `strikethrough`, `faint`, `blink` and `reverse` are either `true` or `false`.

Keep in mind that the text you get already contains the codes for colors and styles. A pattern won't match if one of those codes is in the middle, so look for short pieces of plain text.

## Marketplace

### Browse Plugins

You can find plugins on the [website](/marketplace) or in Matcha. Open Plugin Marketplace in the main menu, or run:

```bash
matcha marketplace
```

### Install a Plugin

`matcha install` takes a name, an address or a file:

```bash
matcha install ai_rewrite
matcha install https://raw.githubusercontent.com/floatpane/matcha/master/plugins/hello.lua
matcha install path/to/my_plugin.lua
```

Restart Matcha to load the plugin.

### Configure a Plugin

Look in Settings → Plugins first. Plugins that don't have options there usually keep them at the top of their own file, which this opens in your editor:

```bash
matcha config ai_rewrite
```

### Submit Your Plugin

If you've made something others could use, please share it. Before you do, put a comment at the top of the file that says what it does, and try it with the latest version of Matcha. A plugin that does one thing well is better than one that does five.

The best way is to [submit it to the marketplace](/marketplace#submitting-plugins).

You can also open a pull request in the [Matcha repository](https://github.com/floatpane/matcha) and add your plugin to [`plugins/registry.json`](https://github.com/floatpane/matcha/blob/master/plugins/registry.json). That's the older list, which the marketplace is replacing:

```json
{
  "name": "my_plugin",
  "title": "My Plugin",
  "description": "A short description of what your plugin does.",
  "file": "my_plugin.lua",
  "url": "https://raw.githubusercontent.com/YOUR_USER/YOUR_REPO/main/my_plugin.lua"
}
```

`url` is the place where your file is. Leave it out if you add the file to `plugins/` in our repository.

## Example Plugins

The [`plugins/`](https://github.com/floatpane/matcha/tree/master/plugins) directory of the repository has more than 35 plugins that you can use, read and copy from.

`hello.lua` is the smallest one. `unread_counter.lua` and `char_counter.lua` show how to put something in a help bar, and `toggle_read.lua` how to add a key. `notify_github.lua` reacts to new mail, and `prevent_auto_read.lua` to opened mail. For web requests, look at `weather_status.lua` or `webhook_notify.lua`. `ai_rewrite.lua` is a larger one, with requests, a prompt and changes to the text. It has [its own guide](/setup-guides/ai-rewrite).

## Security

Plugins run in a restricted Lua 5.1. They can use `base`, `string`, `table`, `math` and `package`, but not `os`, `io` or `debug`, so they can't read your files or run programs. Other Lua libraries aren't available.

They *can* read your emails and make web requests, though. Only install plugins from people you trust.
