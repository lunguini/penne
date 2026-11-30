; extends

["if" "else" "switch" "case" "default"] @keyword.conditional
["for" "while" "do"] @keyword.repeat
["return" "break" "continue"] @keyword.control
["try" "catch" "finally" "throw"] @keyword.exception

(method_invocation name: (identifier) @function.method.call)

(field_declaration
  declarator: (variable_declarator name: (identifier) @property))
((field_declaration
  declarator: (variable_declarator name: (identifier) @constant))
 (#match? @constant "^_*[A-Z][A-Z\\d_]+$"))
(formal_parameter (identifier) @variable.parameter)
(spread_parameter (variable_declarator (identifier) @variable.parameter))
(lambda_expression parameters: (inferred_parameters (identifier) @variable.parameter))
(lambda_expression parameters: (identifier) @variable.parameter)

((type_identifier) @type.builtin
 (#any-of? @type.builtin "Boolean" "Byte" "Character" "Collection" "Double" "Float" "Integer" "List" "Long" "Map" "Number" "Object" "Optional" "Set" "Short" "Stream" "String" "Void"))

((block_comment) @comment.documentation
 (#match? @comment.documentation "^/\\*\\*"))
