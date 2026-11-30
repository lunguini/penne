; Go project symbols. Definitions are captured at their names where a
; declaration can bind multiple names (fields, constants, and variables).
; That keeps grouped declarations distinct while preserving their enclosing
; type in the outliner tree.

(source_file
  (function_declaration name: (identifier) @name) @definition.function)

(source_file
  (method_declaration name: (field_identifier) @name) @definition.method)

(source_file
  (type_declaration
    (type_spec name: (type_identifier) @name type: (struct_type)) @definition.struct))

(source_file
  (type_declaration
    (type_spec name: (type_identifier) @name type: (interface_type)) @definition.interface))

(source_file
  (type_declaration
    (type_spec name: (type_identifier) @name type: [(type_identifier) (qualified_type) (generic_type) (pointer_type) (array_type) (slice_type) (map_type) (channel_type) (function_type) (parenthesized_type)]) @definition.type))

(source_file
  (type_declaration
    (type_alias name: (type_identifier) @name) @definition.type))

(field_declaration name: (field_identifier) @name @definition.field)

; An embedded field has no "name" field; its type name is the field's name.
(field_declaration !name type: (type_identifier) @name @definition.field)
(field_declaration !name type: (qualified_type (type_identifier) @name @definition.field))
(field_declaration !name type: (pointer_type (type_identifier) @name @definition.field))
(field_declaration !name type: (generic_type (type_identifier) @name @definition.field))

(method_elem name: (field_identifier) @name @definition.method)

(source_file
  (const_declaration
    (const_spec name: (identifier) @name @definition.constant)))

(source_file
  (var_declaration
    (var_spec name: (identifier) @name @definition.variable)))
