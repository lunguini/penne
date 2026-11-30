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

(impl_item
  (declaration_list
    (function_item (identifier) @method)))
(trait_item
  (declaration_list
    (function_signature_item (identifier) @method)))

((macro_invocation macro: (identifier) @function.builtin)
 (#any-of? @function.builtin "assert" "assert_eq" "debug_assert" "debug_assert_eq" "eprint" "eprintln" "format" "format_args" "panic" "print" "println" "todo" "unreachable" "vec" "write" "writeln"))
