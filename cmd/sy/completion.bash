_sy() {
	local IFS=$' \t\n'
	local current=${COMP_WORDS[COMP_CWORD]} previous=${COMP_WORDS[COMP_CWORD-1]} words=
	if ((COMP_CWORD == 1)); then
		words='-a attach board completion doctor find help index resume summarize'
	elif [[ ${COMP_WORDS[1]} == completion ]]; then
		((COMP_CWORD == 2)) && words='bash zsh'
	elif [[ ${COMP_WORDS[1]} == summarize ]]; then
		case $previous in
		-auto) words='on off' ;;
		-n | -max-usage) ;;
		*) words='-auto -max-usage -n' ;;
		esac
	fi
	mapfile -t COMPREPLY < <(compgen -W "$words" -- "$current")
}
complete -F _sy sy
