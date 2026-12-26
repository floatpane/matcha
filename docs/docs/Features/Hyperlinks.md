# Hyperlink Support (OSC 8)

In most modern terminals, you can click the links in an email. Matcha uses a terminal feature called OSC 8 for this and finds out by itself whether your terminal has it. If it doesn't, you see the full address as text and can copy it.

It works in Kitty, Ghostty, WezTerm, Alacritty, Foot, iTerm2, Hyper, Warp and the terminal in VS Code, and also in GNOME Terminal, Tilix and others that are based on VTE. tmux and screen can pass links on, but you may have to configure them for it.

You can also open links without the mouse: press `o` in an email to see a list of them.
