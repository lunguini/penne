; What the component languages (Vue, Svelte, Astro) share over HTML's query:
; a plain value's quotes are part of the string, as in code.
(attribute
  (quoted_attribute_value
    ["\"" "'"] @string))
