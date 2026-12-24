; extends

; The grammar's own query holds only what SCSS adds to CSS.
(comment) @comment
((comment) @comment.documentation
 (#match? @comment.documentation "^/\\*\\*"))

(tag_name) @tag
(nesting_selector) @tag
(universal_selector) @tag

["~" ">" "+" "-" "*" "/" "=" "^=" "|=" "~=" "$=" "*=" "==" "!="] @operator
["and" "or" "not" "only"] @operator

(class_name) @property
(id_name) @property
(namespace_name) @property
(property_name) @property
(feature_name) @property
((property_name) @variable
 (#match? @variable "^--"))
((property_name) @variable
 (#match? @variable "^\\$"))
((plain_value) @variable
 (#match? @variable "^--"))
(attribute_name) @attribute

(function_name) @function

["@media" "@import" "@charset" "@namespace" "@supports" "@keyframes" "@if" "@else"] @keyword
(at_keyword) @keyword
(to) @keyword
(from) @keyword
(important) @keyword

(string_value) @string
(color_value) @constant
(integer_value) @number
(float_value) @number
(unit) @type

["#" "," "." ":" "::" ";"] @punctuation.delimiter
["{" "}" "(" ")"] @punctuation.bracket
