; extends c

["try" "catch" "throw"] @keyword.exception
(auto) @type.builtin
(parameter_declaration
  declarator: (reference_declarator (identifier) @variable.parameter))

(call_expression
  function: (qualified_identifier name: (identifier) @function.call))
(call_expression
  function: (template_function name: (identifier) @function.call))
