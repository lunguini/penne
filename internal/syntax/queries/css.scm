; extends

((property_name) @variable
 (#match? @variable "^--"))
((plain_value) @variable
 (#match? @variable "^--"))
(color_value) @constant
(escape_sequence) @string.escape

((comment) @comment.documentation
 (#match? @comment.documentation "^/\\*\\*"))
