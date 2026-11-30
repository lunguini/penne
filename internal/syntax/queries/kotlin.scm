; extends

["if" "else" "when"] @keyword.conditional
["for" "while" "do"] @keyword.repeat
["return" "break" "continue"] @keyword.control
["throw" "try" "catch" "finally"] @keyword.exception

(class_body (function_declaration (simple_identifier) @method))
(call_expression
  (navigation_expression
    (navigation_suffix (simple_identifier) @method)))
(constructor_invocation (user_type (type_identifier) @type))
((call_expression . (simple_identifier) @type)
 (#match? @type "^[A-Z]"))

((simple_identifier) @constant
 (#match? @constant "^[A-Z_][A-Z\\d_]+$"))

((multiline_comment) @comment.documentation
 (#match? @comment.documentation "^/\\*\\*"))
