; extends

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

(formal_parameters (identifier) @variable.parameter)
(arrow_function parameter: (identifier) @variable.parameter)
(object_pattern (shorthand_property_identifier_pattern) @variable)
(formal_parameters (object_pattern (shorthand_property_identifier_pattern) @variable.parameter))
(formal_parameters (array_pattern (identifier) @variable.parameter))
(formal_parameters (rest_pattern (identifier) @variable.parameter))
(escape_sequence) @string.escape
