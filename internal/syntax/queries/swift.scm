; extends

["if" "else" "switch" "case" "default" "guard"] @keyword.conditional
["for" "while" "repeat"] @keyword.repeat
["return" "break" "continue" "fallthrough"] @keyword.control
["throw" "try" "catch" "defer"] @keyword.exception

(class_body (function_declaration (simple_identifier) @method))
(protocol_function_declaration name: (simple_identifier) @method)
(call_expression (navigation_expression (navigation_suffix (simple_identifier) @method)))
(init_declaration "init" @function.method)
(lambda_parameter (simple_identifier) @variable.parameter)

((simple_identifier) @constant
 (#match? @constant "^[A-Z_][A-Z\\d_]+$"))

((type_identifier) @type.builtin
 (#any-of? @type.builtin "Array" "Bool" "Character" "Dictionary" "Double" "Float" "Int" "Int8" "Int16" "Int32" "Int64" "Optional" "Set" "String" "UInt" "UInt8" "UInt16" "UInt32" "UInt64"))

((call_expression (simple_identifier) @function.builtin)
 (#any-of? @function.builtin "assert" "debugPrint" "fatalError" "precondition" "print" "type(of:)" "unsafeBitCast"))

((comment) @comment.documentation
 (#match? @comment.documentation "^///"))
((multiline_comment) @comment.documentation
 (#match? @comment.documentation "^/\\*\\*"))
