; extends

; The keys of ENV, ARG and LABEL read as the properties they are.
(env_pair name: (unquoted_string) @property)
(arg_instruction name: (unquoted_string) @property)
(label_pair key: (unquoted_string) @property)

; Build flags such as --from=build and --chmod=644.
(param) @attribute

; The stage a FROM names, for later COPY --from and a next FROM.
(image_alias) @variable
