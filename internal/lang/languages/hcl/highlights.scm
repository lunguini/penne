; extends

; The primitive type names, where a type is expected.
((variable_expr (identifier) @type.builtin)
 (#any-of? @type.builtin "string" "number" "bool" "list" "map" "set" "object" "any"))
