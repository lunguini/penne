; extends

["if" "elsif" "else" "unless" "case" "when"] @keyword.conditional
["for" "until" "while"] @keyword.repeat
["return" "break" "next" "redo" "retry"] @keyword.control
["begin" "rescue" "ensure"] @keyword.exception

((identifier) @variable
 (#is? local))

; Calls: the bundled query names a method called as it names a
; definition; the definitions follow.
(call method: (identifier) @function.method.call)

((comment) @comment.documentation
 (#match? @comment.documentation "^##"))

(method name: [(identifier) (constant)] @function)
(singleton_method name: [(identifier) (constant)] @function)

(block_parameter (identifier) @variable.parameter)
(block_parameters (identifier) @variable.parameter)
(destructured_parameter (identifier) @variable.parameter)
(hash_splat_parameter (identifier) @variable.parameter)
(lambda_parameters (identifier) @variable.parameter)
(method_parameters (identifier) @variable.parameter)
(splat_parameter (identifier) @variable.parameter)
(keyword_parameter name: (identifier) @variable.parameter)
(optional_parameter name: (identifier) @variable.parameter)

((call
  method: (identifier) @function.method.builtin)
 (#any-of? @function.method.builtin "attr_reader" "attr_writer" "attr_accessor" "fail" "p" "print" "puts" "raise" "require" "require_relative"))
