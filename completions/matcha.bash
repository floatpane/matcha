_matcha() {
    local i word
    COMPREPLY=()
    for ((i = 1; i < COMP_CWORD; i++)); do
        case ${COMP_WORDS[i]} in
            --debug|--verbose|-V|--logs) ;;
            *) return 0 ;;
        esac
    done

    local words='send folders list read search archive delete mark-read mark-unread move
        apply send-patch contacts config dict install marketplace daemon oauth gmail
        setup-mailto setup-protocol helper update version help
        --debug --verbose -V --logs -h --help -v --version'
    while IFS= read -r word; do
        COMPREPLY+=("$word")
    done < <(compgen -W "$words" -- "${COMP_WORDS[COMP_CWORD]}")
}

complete -o default -F _matcha matcha
