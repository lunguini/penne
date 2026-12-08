; extends

; A variable's name is a variable where it is set and where it is read.
(variable_assignment name: (word) @variable)
(shell_assignment name: (word) @variable)
(define_directive name: (word) @variable)
(variable_reference (word) @variable)

; $@, $< and $^ are make's own variables (the bundled query paints them as
; escapes at priority 105, so this pattern must outbid it).
((automatic_variable ["@" "<" "^" "?" "*" "%" "|" "+" "D" "F" "@D" "<F"] @variable.builtin)
 (#set! priority 110))

; A recipe's silent prefix is punctuation, not an escape.
(recipe_line "@" @punctuation.special)
