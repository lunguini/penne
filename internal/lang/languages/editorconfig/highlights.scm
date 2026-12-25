; extends

; true and false are booleans whatever key they sit under: the bundled
; query's last patterns paint them as numbers.
((string) @_value @boolean
 (#any-of? @_value "true" "false"))
