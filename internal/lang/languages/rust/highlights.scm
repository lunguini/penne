; extends

["if" "else" "match"] @keyword.conditional
["for" "while" "loop"] @keyword.repeat
["return" "break" "continue"] @keyword.control

(lifetime (identifier) @type)

(closure_parameters (identifier) @variable.parameter)
(closure_parameters (parameter (identifier) @variable.parameter))

(const_item (identifier) @constant)
(static_item (identifier) @constant)
((identifier) @constant
 (#match? @constant "^[A-Z][A-Z\\d_]+$"))
(float_literal) @number
(integer_literal) @number

; Calls: the bundled query names them as it names definitions. An
; upper-case callee stays the bundled enum constructor.
((call_expression function: (identifier) @function.call)
 (#not-match? @function.call "^[A-Z]"))
(call_expression function: (scoped_identifier name: (identifier) @function.call))
(call_expression function: (field_expression field: (field_identifier) @function.method.call))
((generic_function function: (identifier) @function.call)
 (#not-match? @function.call "^[A-Z]"))
(generic_function function: (scoped_identifier name: (identifier) @function.call))
(generic_function function: (field_expression field: (field_identifier) @function.method.call))

((macro_invocation macro: (identifier) @function.builtin)
 (#any-of? @function.builtin "assert" "assert_eq" "debug_assert" "debug_assert_eq" "eprint" "eprintln" "format" "format_args" "panic" "print" "println" "todo" "unreachable" "vec" "write" "writeln"))
