; extends

["if" "then" "elif" "else" "fi" "case" "esac"] @keyword.conditional
["for" "while" "until" "select"] @keyword.repeat
["return" "break" "continue"] @keyword.control

(command_name) @function.call
(variable_name) @variable
(number) @number

((command_name (word) @keyword.control)
 (#eq? @keyword.control "return"))

((comment) @comment.documentation
 (#match? @comment.documentation "^##"))

((command_name) @function.builtin
 (#any-of? @function.builtin "cd" "echo" "eval" "exec" "exit" "export" "printf" "pwd" "read" "readonly" "set" "shift" "source" "test" "trap" "unset"))
