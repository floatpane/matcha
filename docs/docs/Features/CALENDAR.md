# Calendar Invites

When someone invites you to a meeting by email, Matcha shows the invite above the text, with the title, the time, the place and the organizer. You can answer it right there.

## Keybindings

Press `1` to accept, `2` to decline, or `3` to accept tentatively. These keys only do something while you're looking at an email with an invite. You can [change them](/Features/Keybinds).

## RSVP Details

Your answer goes to the organizer as an email. It says in plain words what you answered, for people who read it themselves, and it contains the reply as calendar data, for programs that update the event on their own. The same data is attached as `invite.ics`, in case a program only looks at attachments. The email shows up in the same conversation as the invite.

If you forward an invite, its `.ics` file is sent along.

## Compatibility

The replies follow the iMIP standard (RFC 6047). Outlook and Exchange, Apple Calendar and Mail, and Thunderbird all understand it.

Google Calendar is the exception. It handles answers through its own system and mostly ignores the ones that come by email. The organizer still gets your email, but your status in their calendar may not change. If that matters, answer in Google Calendar.

## Supported Formats

Matcha understands invites that are part of the email itself (`text/calendar`) and those attached as `.ics` files. It shows new invites as well as cancellations. If it can't read an `.ics` file, you'll find the file in the list of attachments.

Invites are saved together with the email, so you can also look at them offline.
