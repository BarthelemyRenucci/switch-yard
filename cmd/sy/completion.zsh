_sy() {
	local -a commands=(
		'attach:show a background session of Claude Code'
		'board:show the sessions, open or resume one'
		'completion:print the completion script of a shell'
		'doctor:check the setup and list live sessions'
		'find:search past sessions'
		'help:show the commands and the keys'
		'index:update the index of past sessions'
		'resume:continue a session that has ended'
		'summarize:describe past sessions with Claude Haiku'
	)
	if ((CURRENT == 2)); then
		_describe command commands
		_arguments '-a[account]:account number or email:'
		return
	fi
	case $words[2] in
	completion) ((CURRENT == 3)) && _values shell bash zsh ;;
	summarize)
		shift words
		((CURRENT--))
		# Announcing the session IDs here would keep zsh from inserting an option.
		_arguments -A '-*' '-n[how many sessions]:count:' '-auto[do it when sessions end]:state:(on off)' \
			'-max-usage[spare an account above this share of its quota]:percent:'
		;;
	esac
}
compdef _sy sy
