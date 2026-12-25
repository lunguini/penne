; extends

["if" "else" "when"] @keyword.conditional
["for" "while" "do"] @keyword.repeat
["return" "break" "continue"] @keyword.control
["throw" "try" "catch" "finally"] @keyword.exception

; Calls: the bundled query names them as it names definitions. Its
; builtin-call pattern then loses to them, so it is repeated after.
(call_expression . (simple_identifier) @function.call)
(call_expression
  (navigation_expression
    (navigation_suffix (simple_identifier) @function.method.call)))
((call_expression . (simple_identifier) @function.builtin)
 (#any-of? @function.builtin "arrayOf" "arrayOfNulls" "byteArrayOf" "shortArrayOf" "intArrayOf" "longArrayOf" "ubyteArrayOf" "ushortArrayOf" "uintArrayOf" "ulongArrayOf" "floatArrayOf" "doubleArrayOf" "booleanArrayOf" "charArrayOf" "emptyArray" "mapOf" "setOf" "listOf" "emptyMap" "emptySet" "emptyList" "mutableMapOf" "mutableSetOf" "mutableListOf" "print" "println" "error" "TODO" "run" "runCatching" "repeat" "lazy" "lazyOf" "enumValues" "enumValueOf" "assert" "check" "checkNotNull" "require" "requireNotNull" "with" "synchronized"))
(constructor_invocation (user_type (type_identifier) @type))
((call_expression . (simple_identifier) @type)
 (#match? @type "^[A-Z]"))

((simple_identifier) @constant
 (#match? @constant "^[A-Z_][A-Z\\d_]+$"))

((multiline_comment) @comment.documentation
 (#match? @comment.documentation "^/\\*\\*"))
