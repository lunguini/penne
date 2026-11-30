; extends c

["try" "catch" "throw"] @keyword.exception
(auto) @type.builtin
(parameter_declaration
  declarator: (reference_declarator (identifier) @variable.parameter))

(function_definition
  declarator: (function_declarator declarator: (field_identifier) @method))
(call_expression
  function: (field_expression field: (field_identifier) @method))
