# Contact Management

You don't have to keep an address book. Matcha remembers the addresses from emails you send and receive, and suggests them when you type in the To field. It's not strict about spelling, so a few letters of the name or address are usually enough. The contacts are stored on your computer and work offline too.

If you have several accounts, you only see suggestions that belong to the one you're sending from. You can [change that](/Configuration#reading-and-writing) in Settings. To get your contacts out of Matcha, use [`matcha contacts export`](./CLI.md#matcha-contacts-export).

## Mailing Lists

If you often write to the same group of people, make a mailing list for them. You can do that in Settings → Mailing Lists or in `~/.config/matcha/config.json`:

```json
{
  "mailing_lists": [
    {
      "name": "Team",
      "addresses": ["alice@example.com", "bob@example.com"]
    }
  ]
}
```

Then type `Team` in the To field and press `tab` or `enter`. Matcha fills in all the addresses.
