; extends _component

; A directive reads as the attribute it is: its mark, name, argument and
; modifiers. What is in its quotes is code, highlighted as its own language.
(directive_attribute
  [":" "." "@" "#"] @attribute)
(directive_name) @attribute
(directive_value) @attribute
(directive_modifier) @attribute
(directive_modifiers
  "." @attribute)
