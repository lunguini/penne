; extends _ecma

(variable_declarator
  name: (identifier) @function
  value: [(function_expression) (arrow_function)])

(required_parameter (object_pattern (shorthand_property_identifier_pattern) @variable.parameter))
(optional_parameter (object_pattern (shorthand_property_identifier_pattern) @variable.parameter))
(required_parameter (array_pattern (identifier) @variable.parameter))
(optional_parameter (array_pattern (identifier) @variable.parameter))
(required_parameter (rest_pattern (identifier) @variable.parameter))
(optional_parameter (rest_pattern (identifier) @variable.parameter))
(enum_body (property_identifier) @constant)
