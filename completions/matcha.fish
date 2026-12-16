# Fish completion for the matcha CLI. Install by copying this file into a
# directory on $fish_complete_path, e.g.:
#
#   cp completions/matcha.fish ~/.config/fish/completions/
#
# The command names below mirror the dispatch switch in main.go's
# runSubcommand; completion_test.go fails when the two drift apart.

# Root

complete -c matcha -f -n '__fish_use_subcommand' -a send -d 'Send an email from the command line'
complete -c matcha -f -n '__fish_use_subcommand' -a folders -d 'List the folders of an account'
complete -c matcha -f -n '__fish_use_subcommand' -a list -d 'List the messages in a folder'
complete -c matcha -f -n '__fish_use_subcommand' -a read -d 'Print one message'
complete -c matcha -f -n '__fish_use_subcommand' -a search -d 'Search a folder'
complete -c matcha -f -n '__fish_use_subcommand' -a archive -d 'Archive messages'
complete -c matcha -f -n '__fish_use_subcommand' -a delete -d 'Delete messages'
complete -c matcha -f -n '__fish_use_subcommand' -a mark-read -d 'Mark messages as read'
complete -c matcha -f -n '__fish_use_subcommand' -a mark-unread -d 'Mark messages as unread'
complete -c matcha -f -n '__fish_use_subcommand' -a move -d 'Move messages to another folder'
complete -c matcha -f -n '__fish_use_subcommand' -a apply -d 'Apply a patch from a git-format-patch email'
complete -c matcha -f -n '__fish_use_subcommand' -a send-patch -d 'Send a git-format-patch email'
complete -c matcha -f -n '__fish_use_subcommand' -a contacts -d 'Manage contacts'
complete -c matcha -f -n '__fish_use_subcommand' -a config -d 'View or edit configuration'
complete -c matcha -f -n '__fish_use_subcommand' -a dict -d 'Manage the spellcheck dictionary'
complete -c matcha -f -n '__fish_use_subcommand' -a install -d 'Install a plugin or theme'
complete -c matcha -f -n '__fish_use_subcommand' -a marketplace -d 'Browse the plugin marketplace'
complete -c matcha -f -n '__fish_use_subcommand' -a daemon -d 'Run the background sync daemon'
complete -c matcha -f -n '__fish_use_subcommand' -a oauth -d 'Manage OAuth authorization'
complete -c matcha -f -n '__fish_use_subcommand' -a gmail -d 'Alias for oauth'
complete -c matcha -f -n '__fish_use_subcommand' -a setup-mailto -d 'Register matcha as the mailto: handler'
complete -c matcha -f -n '__fish_use_subcommand' -a setup-protocol -d 'Register the matcha: URL scheme handler'
complete -c matcha -f -n '__fish_use_subcommand' -a update -d 'Update matcha to the latest release'
complete -c matcha -f -n '__fish_use_subcommand' -a version -d 'Print version information'
complete -c matcha -f -n '__fish_use_subcommand' -a help -d 'Show help'
complete -c matcha -f -n '__fish_use_subcommand' -a helper -d 'Install or remove the desktop helper'

# Global flags

complete -c matcha -l debug -d 'Enable debug logging'
complete -c matcha -l verbose -s V -d 'Enable verbose logging'
complete -c matcha -l logs -d 'Show the in-app log panel'
complete -c matcha -s h -l help -d 'Show help'
complete -c matcha -s v -l version -d 'Print version information'

# Mail commands. These take no positional arguments, so no files.

complete -c matcha -f -n '__fish_seen_subcommand_from folders list read search archive delete mark-read mark-unread move' -l from -r -d 'Account email to use'
complete -c matcha -f -n '__fish_seen_subcommand_from folders list read search' -l json -d 'Output in JSON format'

# send

complete -c matcha -f -n '__fish_seen_subcommand_from send' -l to -r -d 'Recipient(s), comma-separated'
complete -c matcha -f -n '__fish_seen_subcommand_from send' -l cc -r -d 'CC recipient(s), comma-separated'
complete -c matcha -f -n '__fish_seen_subcommand_from send' -l bcc -r -d 'BCC recipient(s), comma-separated'
complete -c matcha -f -n '__fish_seen_subcommand_from send' -l subject -r -d 'Email subject'
complete -c matcha -f -n '__fish_seen_subcommand_from send' -l body -r -d 'Email body, "-" reads stdin'
complete -c matcha -f -n '__fish_seen_subcommand_from send' -l from -r -d 'Sender account email'
complete -c matcha -f -n '__fish_seen_subcommand_from send' -l signature -d 'Append default signature'
complete -c matcha -f -n '__fish_seen_subcommand_from send' -l sign-smime -d 'Sign with S/MIME'
complete -c matcha -f -n '__fish_seen_subcommand_from send' -l encrypt-smime -d 'Encrypt with S/MIME'
complete -c matcha -f -n '__fish_seen_subcommand_from send' -l sign-pgp -d 'Sign with PGP'
complete -c matcha -n '__fish_seen_subcommand_from send' -l attach -r -F -d 'Attachment file path'

# apply: takes a patch file path

complete -c matcha -n '__fish_seen_subcommand_from apply' -l repo -r -a '(__fish_complete_directories)' -d 'Working tree to apply into'
complete -c matcha -f -n '__fish_seen_subcommand_from apply' -l reverse -d 'Unapply the patch instead'
complete -c matcha -f -n '__fish_seen_subcommand_from apply' -l check -d 'Validate only, write nothing'
complete -c matcha -f -n '__fish_seen_subcommand_from apply' -l series -d 'Input is an mbox, apply the whole series'

# send-patch

complete -c matcha -n '__fish_seen_subcommand_from send-patch' -l repo -r -a '(__fish_complete_directories)' -d 'Git repository path'
complete -c matcha -f -n '__fish_seen_subcommand_from send-patch' -l to -r -d 'Recipient email address'
complete -c matcha -f -n '__fish_seen_subcommand_from send-patch' -l cc -r -d 'CC recipient(s), comma-separated'
complete -c matcha -f -n '__fish_seen_subcommand_from send-patch' -l subject -r -d 'Override the patch subject'
complete -c matcha -f -n '__fish_seen_subcommand_from send-patch' -l version -r -d 'Patch series version'
complete -c matcha -f -n '__fish_seen_subcommand_from send-patch' -l from -r -d 'Sender account email'
complete -c matcha -f -n '__fish_seen_subcommand_from send-patch' -l range -r -d 'Git commit range'

# contacts

complete -c matcha -f -n '__fish_seen_subcommand_from contacts; and not __fish_seen_subcommand_from export sync' -a export -d 'Export contacts to JSON or CSV'
complete -c matcha -f -n '__fish_seen_subcommand_from contacts; and not __fish_seen_subcommand_from export sync' -a sync -d 'Sync contacts from macOS Contacts'
complete -c matcha -f -n '__fish_seen_subcommand_from export' -s f -r -d 'Output format: json or csv'
complete -c matcha -n '__fish_seen_subcommand_from export' -s o -r -F -d 'Output file path'
complete -c matcha -f -n '__fish_seen_subcommand_from export' -l no-header -d 'Omit the CSV header row'

# dict

complete -c matcha -f -n '__fish_seen_subcommand_from dict; and not __fish_seen_subcommand_from add remove rm list ls' -a add -d 'Add a word'
complete -c matcha -f -n '__fish_seen_subcommand_from dict; and not __fish_seen_subcommand_from add remove rm list ls' -a remove -d 'Remove a word'
complete -c matcha -f -n '__fish_seen_subcommand_from dict; and not __fish_seen_subcommand_from add remove rm list ls' -a list -d 'List words'

# daemon

complete -c matcha -f -n '__fish_seen_subcommand_from daemon; and not __fish_seen_subcommand_from start stop status run' -a start -d 'Start the daemon'
complete -c matcha -f -n '__fish_seen_subcommand_from daemon; and not __fish_seen_subcommand_from start stop status run' -a stop -d 'Stop the daemon'
complete -c matcha -f -n '__fish_seen_subcommand_from daemon; and not __fish_seen_subcommand_from start stop status run' -a status -d 'Show daemon status'
complete -c matcha -f -n '__fish_seen_subcommand_from daemon; and not __fish_seen_subcommand_from start stop status run' -a run -d 'Run the daemon in the foreground'

# oauth / gmail

complete -c matcha -f -n '__fish_seen_subcommand_from oauth gmail; and not __fish_seen_subcommand_from auth token revoke' -a auth -d 'Authorize an account'
complete -c matcha -f -n '__fish_seen_subcommand_from oauth gmail; and not __fish_seen_subcommand_from auth token revoke' -a token -d 'Print a fresh access token'
complete -c matcha -f -n '__fish_seen_subcommand_from oauth gmail; and not __fish_seen_subcommand_from auth token revoke' -a revoke -d 'Revoke and delete stored tokens'
complete -c matcha -f -n '__fish_seen_subcommand_from oauth gmail' -l provider -r -a 'gmail outlook' -d 'OAuth2 provider'
complete -c matcha -f -n '__fish_seen_subcommand_from oauth gmail' -l client-id -r -d 'OAuth2 client ID'
complete -c matcha -f -n '__fish_seen_subcommand_from oauth gmail' -l client-secret -r -d 'OAuth2 client secret'

# helper

complete -c matcha -f -n '__fish_seen_subcommand_from helper; and not __fish_seen_subcommand_from install uninstall remove status' -a install -d 'Install the helper'
complete -c matcha -f -n '__fish_seen_subcommand_from helper; and not __fish_seen_subcommand_from install uninstall remove status' -a uninstall -d 'Remove the helper'
complete -c matcha -f -n '__fish_seen_subcommand_from helper; and not __fish_seen_subcommand_from install uninstall remove status' -a status -d 'Show helper status'

# install

complete -c matcha -f -n '__fish_seen_subcommand_from install; and not __fish_seen_subcommand_from plugin theme' -a plugin -d 'Install a plugin'
complete -c matcha -f -n '__fish_seen_subcommand_from install; and not __fish_seen_subcommand_from plugin theme' -a theme -d 'Install a theme'
