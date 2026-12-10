# Penne's shell integration for fish: marks each prompt, command and its
# exit status (OSC 133). fish 4 marks prompts itself; marks twice over
# are read once.
if status is-interactive; and not set -q __penne_integrated
    set -g __penne_integrated 1
    function __penne_prompt --on-event fish_prompt
        printf '\e]133;A\a'
    end
    function __penne_preexec --on-event fish_preexec
        printf '\e]133;C\a'
    end
    function __penne_postexec --on-event fish_postexec
        printf '\e]133;D;%s\a' $status
    end
end
