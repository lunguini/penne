; Penne's Go highlight query. It replaces the grammar's bundled one, which
; was written for "first pattern wins" and lost its function captures to the
; catch-all identifier pattern under gotreesitter's rules: of two captures on
; one span the later pattern wins, and an inner capture beats an outer one.
; So general patterns come first and specific ones after them.
;
; Captures named here map to kinds in KindOf. Two are hints the Go post-pass
; (golang.go) resolves: @variable.operand (a selector's left side, a package
; when it names an import) and @string.format (a printf-style format string,
; scanned for verbs). The post-pass also finds doc comments, from what
; follows each comment: a pattern anchoring comments to declarations cost
; more than the rest of the query.

; Identifiers

(identifier) @variable
(type_identifier) @type
(field_identifier) @property
(package_identifier) @module
(label_name) @label

(type_identifier) @type.builtin
  (#match? @type.builtin "^(any|bool|byte|comparable|complex64|complex128|error|float32|float64|int|int8|int16|int32|int64|rune|string|uint|uint8|uint16|uint32|uint64|uintptr)$")

[
  (true)
  (false)
  (nil)
  (iota)
] @constant.builtin

; Declarations

(type_spec name: (type_identifier) @type.definition)
(type_alias name: (type_identifier) @type.definition)
(type_parameter_declaration name: (identifier) @type.parameter)

(const_spec name: (identifier) @constant)
(field_declaration name: (field_identifier) @property.definition)

(parameter_declaration name: (identifier) @variable.parameter)
(variadic_parameter_declaration name: (identifier) @variable.parameter)
(method_declaration
  receiver: (parameter_list
    (parameter_declaration name: (identifier) @variable.parameter.receiver)))

; Functions and methods are declared in one color and called in another,
; as GoLand does.
(function_declaration name: (identifier) @function)
(method_declaration name: (field_identifier) @function)
(method_elem name: (field_identifier) @function)

; A key in a composite literal is a field, unless the literal is a map's.
(keyed_element . (literal_element (identifier) @property))
(composite_literal
  type: (map_type)
  body: (literal_value (keyed_element . (literal_element (identifier) @variable))))

; Uses

(selector_expression operand: (identifier) @variable.operand)

(call_expression function: (identifier) @function.call)
(call_expression
  function: (selector_expression field: (field_identifier) @function.method.call))

(call_expression
  function: (identifier) @function.builtin
  (#match? @function.builtin "^(append|cap|clear|close|complex|copy|delete|imag|len|make|max|min|new|panic|print|println|real|recover)$"))

; A conversion to a predeclared type: string(b), any(v).
(call_expression
  function: (identifier) @type.builtin
  (#match? @type.builtin "^(any|bool|byte|complex64|complex128|error|float32|float64|int|int8|int16|int32|int64|rune|string|uint|uint8|uint16|uint32|uint64|uintptr)$"))

; Keywords

[
  "chan"
  "const"
  "func"
  "go"
  "defer"
  "interface"
  "map"
  "struct"
  "type"
  "var"
] @keyword

[
  "import"
  "package"
] @keyword.import

[
  "if"
  "else"
  "switch"
  "case"
  "default"
  "select"
] @keyword.conditional

[
  "for"
  "range"
] @keyword.repeat

[
  "break"
  "continue"
  "fallthrough"
  "goto"
  "return"
] @keyword.return

; Operators

[
  "--"
  "-"
  "-="
  ":="
  "!"
  "!="
  "..."
  "*"
  "*="
  "/"
  "/="
  "&"
  "&&"
  "&="
  "&^"
  "&^="
  "%"
  "%="
  "^"
  "^="
  "+"
  "++"
  "+="
  "<-"
  "<"
  "<<"
  "<<="
  "<="
  "="
  "=="
  ">"
  ">="
  ">>"
  ">>="
  "|"
  "|="
  "||"
  "~"
] @operator

; Brackets and delimiters stay in the text color, as GoLand shows them:
; capturing them cost a fifth of the query's time.

; Literals

[
  (interpreted_string_literal)
  (raw_string_literal)
  (rune_literal)
] @string

(import_spec path: (_) @string.import)

(escape_sequence) @escape

(field_declaration tag: (_) @struct.tag)

[
  (int_literal)
  (float_literal)
  (imaginary_literal)
] @number

; The format string of a printf-style call: the first argument of Printf,
; Errorf, Logf and the like, the second of Fprintf, Sscanf and Appendf.
(call_expression
  function: [
    (identifier) @_fn
    (selector_expression field: (field_identifier) @_fn)
  ]
  arguments: (argument_list . [(interpreted_string_literal) (raw_string_literal)] @string.format)
  (#match? @_fn "^(Printf|Sprintf|Errorf|Fatalf|Panicf|Logf|Skipf|Infof|Warnf|Warningf|Debugf|Tracef|Noticef|Scanf|Sprintfln|Printfln)$"))

(call_expression
  function: [
    (identifier) @_fn
    (selector_expression field: (field_identifier) @_fn)
  ]
  arguments: (argument_list . (_) . [(interpreted_string_literal) (raw_string_literal)] @string.format)
  (#match? @_fn "^(Fprintf|Fscanf|Sscanf|Appendf|Fprintfln)$"))

; Comments

(comment) @comment
