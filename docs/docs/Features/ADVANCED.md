# Advanced Features

A few things that don't have a page of their own.

Matcha checks for new versions and tells you about them on the main menu. `matcha update` installs the latest one.

Your inbox is there as soon as Matcha starts, because it shows the emails it remembers from last time and fetches the new ones in the background. Accounts are fetched at the same time, so a slow server doesn't hold up the others.

Images are sized to fit the text around them. To do that, Matcha works out how large a character is in your terminal. If pictures look wrong, there's a [debug log for images](/Features/Images#debugging).

The settings are in a [JSON file](/Configuration). When the format changes in a new version, Matcha converts your file for you.
