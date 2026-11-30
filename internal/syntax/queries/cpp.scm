; extends

["if" "else" "switch" "case" "default"] @keyword.conditional
["for" "while" "do"] @keyword.repeat
["return" "break" "continue" "goto"] @keyword.control
["try" "catch" "throw"] @keyword.exception
["#define" "#elif" "#else" "#endif" "#if" "#ifdef" "#ifndef" "#include"] @preproc

(char_literal) @string
(primitive_type) @type.builtin
(sized_type_specifier) @type.builtin
(auto) @type.builtin

(parameter_declaration declarator: (identifier) @variable.parameter)
(parameter_declaration
  declarator: (pointer_declarator declarator: (identifier) @variable.parameter))
(parameter_declaration
  declarator: (reference_declarator (identifier) @variable.parameter))

(function_definition
  declarator: (function_declarator declarator: (field_identifier) @method))
(call_expression
  function: (field_expression field: (field_identifier) @method))

((comment) @comment.documentation
 (#match? @comment.documentation "^/\\*\\*|^///"))
(escape_sequence) @string.escape

((call_expression function: (identifier) @function.builtin)
 (#any-of? @function.builtin "abort" "assert" "calloc" "exit" "fclose" "fopen" "fprintf" "fscanf" "free" "malloc" "memcpy" "memmove" "memset" "printf" "realloc" "scanf" "snprintf" "sprintf" "sscanf" "strcmp" "strcpy" "strlen"))
