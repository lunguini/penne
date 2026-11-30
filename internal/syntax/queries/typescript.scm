; extends

; The bundled query ends with a broad keyword list and uppercase-name rules.
; These contextual captures must follow them under gotreesitter's precedence.
["if" "else" "switch" "case" "default"] @keyword.conditional
["for" "while" "do"] @keyword.repeat
["return" "break" "continue" "throw"] @keyword.control
["try" "catch" "finally"] @keyword.exception

((comment) @comment.documentation
 (#match? @comment.documentation "^/\\*\\*"))

((lexical_declaration
  (variable_declarator name: (identifier) @constant))
 (#match? @constant "^[A-Z_][A-Z\\d_]+$"))
((variable_declaration
  (variable_declarator name: (identifier) @constant))
 (#match? @constant "^[A-Z_][A-Z\\d_]+$"))

(variable_declarator
  name: (identifier) @function
  value: [(function_expression) (arrow_function)])

(object_pattern (shorthand_property_identifier_pattern) @variable)
(required_parameter (object_pattern (shorthand_property_identifier_pattern) @variable.parameter))
(optional_parameter (object_pattern (shorthand_property_identifier_pattern) @variable.parameter))
(required_parameter (array_pattern (identifier) @variable.parameter))
(optional_parameter (array_pattern (identifier) @variable.parameter))
(required_parameter (rest_pattern (identifier) @variable.parameter))
(optional_parameter (rest_pattern (identifier) @variable.parameter))
(enum_body (property_identifier) @constant)
(escape_sequence) @string.escape
