# Penne's shell integration for bash, run instead of your startup files: it
# reads them as bash would (a login shell's profile, else ~/.bashrc), then
# marks each prompt, command and its exit status (OSC 133).
if [[ -n ${PENNE_BASH_LOGIN-} ]]; then
	builtin unset PENNE_BASH_LOGIN
	[[ -r /etc/profile ]] && builtin source /etc/profile
	for __penne_file in ~/.bash_profile ~/.bash_login ~/.profile; do
		if [[ -r $__penne_file ]]; then
			builtin source "$__penne_file"
			break
		fi
	done
	builtin unset __penne_file
elif [[ -r ~/.bashrc ]]; then
	builtin source ~/.bashrc
fi

if [[ $- == *i* && -z ${__penne_integrated-} ]]; then
	__penne_integrated=1
	__penne_status=0

	# The first prompt command: the status, before others change $?.
	__penne_status() {
		__penne_status=$?
		return "$__penne_status"
	}
	# The last: the end mark, and the prompt's marks around PS1 (which
	# prompt themes may have rebuilt before).
	__penne_prompt() {
		builtin printf '\e]133;D;%s\a' "$__penne_status"
		if [[ $PS1 != *'\e]133;A'* ]]; then
			PS1='\[\e]133;A\a\]'"$PS1"'\[\e]133;B\a\]'
		fi
		return "$__penne_status"
	}
	PROMPT_COMMAND="__penne_status;${PROMPT_COMMAND:+$PROMPT_COMMAND;}__penne_prompt"
	# Output starts (bash 4.4 and later; older ones mark prompts only).
	if ((BASH_VERSINFO[0] > 4 || BASH_VERSINFO[0] == 4 && BASH_VERSINFO[1] >= 4)); then
		PS0=$'\e]133;C\a'"${PS0-}"
	fi
fi
