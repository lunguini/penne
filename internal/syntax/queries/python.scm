; extends

["if" "elif" "else" "match" "case"] @keyword.conditional
["for" "while"] @keyword.repeat
["return" "break" "continue"] @keyword.control
["raise" "try" "except" "finally"] @keyword.exception

(parameters (identifier) @variable.parameter)
(parameters (typed_parameter (identifier) @variable.parameter))
(default_parameter (identifier) @variable.parameter)
(typed_default_parameter (identifier) @variable.parameter)
(parameters (list_splat_pattern (identifier) @variable.parameter))
(parameters (dictionary_splat_pattern (identifier) @variable.parameter))
(typed_parameter (list_splat_pattern (identifier) @variable.parameter))
(typed_parameter (dictionary_splat_pattern (identifier) @variable.parameter))
(lambda_parameters (identifier) @variable.parameter)
(keyword_argument (identifier) @property)

; Calls: the bundled query names them as it names definitions. Its
; builtin-call pattern then loses to them, so it is repeated after.
((call function: (identifier) @function.call)
 (#not-match? @function.call "^[A-Z]"))
(call function: (attribute attribute: (identifier) @function.method.call))
((call function: (identifier) @function.builtin)
 (#match? @function.builtin "^(abs|all|any|ascii|bin|bool|breakpoint|bytearray|bytes|callable|chr|classmethod|compile|complex|delattr|dict|dir|divmod|enumerate|eval|exec|filter|float|format|frozenset|getattr|globals|hasattr|hash|help|hex|id|input|int|isinstance|issubclass|iter|len|list|locals|map|max|memoryview|min|next|object|oct|open|ord|pow|print|property|range|repr|reversed|round|set|setattr|slice|sorted|staticmethod|str|sum|super|tuple|type|vars|zip|__import__)$"))

((type (identifier) @type.builtin)
 (#any-of? @type.builtin "bool" "bytearray" "bytes" "complex" "dict" "float" "frozenset" "int" "list" "object" "set" "str" "tuple"))

(module . (string) @comment.documentation)
(class_definition body: (block . (string) @comment.documentation))
(function_definition body: (block . (string) @comment.documentation))
