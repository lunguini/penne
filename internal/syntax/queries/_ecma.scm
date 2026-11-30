; Shared by javascript, typescript and tsx (each starts "; extends _ecma").
; The bundled queries end with a broad keyword list and uppercase-name
; rules; these contextual captures must follow them under gotreesitter's
; precedence.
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

(object_pattern (shorthand_property_identifier_pattern) @variable)
(escape_sequence) @string.escape

; Calls. The bundled queries name a definition and a call alike
; (@function, @function.method); a call is @function.call, and an
; upper-case callee stays the bundled constructor.
((call_expression function: (identifier) @function.call)
 (#not-match? @function.call "^[A-Z]"))
(call_expression
  function: (member_expression property: (property_identifier) @function.method.call))
((call_expression function: (identifier) @function.builtin)
 (#eq? @function.builtin "require"))
