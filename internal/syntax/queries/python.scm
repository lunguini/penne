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

(class_definition
  body: (block
    (function_definition name: (identifier) @method)))

((type (identifier) @type.builtin)
 (#any-of? @type.builtin "bool" "bytearray" "bytes" "complex" "dict" "float" "frozenset" "int" "list" "object" "set" "str" "tuple"))

(module . (string) @comment.documentation)
(class_definition body: (block . (string) @comment.documentation))
(function_definition body: (block . (string) @comment.documentation))
