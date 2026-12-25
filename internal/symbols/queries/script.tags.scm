; JavaScript's and TypeScript's top-level const and let, beside the
; grammars' own definitions (constFunctions says which hold a function).
(program (lexical_declaration (variable_declarator name: (identifier) @name) @definition.constant))
(program (export_statement (lexical_declaration (variable_declarator name: (identifier) @name) @definition.constant)))
