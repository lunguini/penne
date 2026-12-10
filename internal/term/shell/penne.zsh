# Penne's shell integration for zsh: marks each prompt, command and its
# exit status (OSC 133) so Penne can jump between commands and select
# their output. It changes nothing else.
[[ -o interactive ]] || return 0
[[ -n ${__penne_integrated-} ]] && return 0
typeset -g __penne_integrated=1 __penne_status=0 __penne_ran=

# The status is read by the first precmd hook, before others change $?.
__penne_status() { __penne_status=$? }

__penne_precmd() {
	if [[ -n $__penne_ran ]]; then
		builtin printf '\e]133;D;%s\a' "$__penne_status"
	fi
	__penne_ran=
	# Themes rebuild the prompt in their own hooks: this one runs last.
	if [[ $PS1 != *$'\e]133;A'* ]]; then
		PS1=$'%{\e]133;A\a%}'"$PS1"$'%{\e]133;B\a%}'
	fi
}

__penne_preexec() {
	builtin printf '\e]133;C\a'
	__penne_ran=1
}

# Moves __penne_precmd to the end once the user's files have added theirs.
__penne_init() {
	precmd_functions=(${precmd_functions:#__penne_init} __penne_precmd)
	__penne_precmd
}

builtin autoload -Uz add-zsh-hook
precmd_functions=(__penne_status ${precmd_functions[@]} __penne_init)
add-zsh-hook preexec __penne_preexec
