; extends

(function_call function: (identifier) @function.call)
; The bundled builtin-type pattern loses to the later whole-type capture on
; the same span; repeat it after it so a builtin type keeps its color.
((type (identifier) @type.builtin)
 (#match? @type.builtin "^(bigint|BIGINT|int8|INT8|bigserial|BIGSERIAL|serial8|SERIAL8|bit|BIT|varbit|VARBIT|boolean|BOOLEAN|bool|BOOL|box|BOX|bytea|BYTEA|character|CHARACTER|char|CHAR|varchar|VARCHAR|cidr|CIDR|circle|CIRCLE|date|DATE|float8|FLOAT8|inet|INET|integer|INTEGER|int|INT|int4|INT4|interval|INTERVAL|json|JSON|jsonb|JSONB|line|LINE|lseg|LSEG|macaddr|MACADDR|money|MONEY|numeric|NUMERIC|decimal|DECIMAL|path|PATH|pg_lsn|PG_LSN|point|POINT|polygon|POLYGON|real|REAL|float4|FLOAT4|smallint|SMALLINT|int2|INT2|smallserial|SMALLSERIAL|serial2|SERIAL2|serial|SERIAL|serial4|SERIAL4|text|TEXT|time|TIME|timestamp|TIMESTAMP|tsquery|TSQUERY|tsvector|TSVECTOR|txid_snapshot|TXID_SNAPSHOT|enum|ENUM|range|RANGE)$"))
(create_table_statement (identifier) @type)
(create_type_statement (identifier) @type)
(from_clause (identifier) @type)
(join_clause (identifier) @type)
(insert_statement (identifier) @type)
(update_statement (identifier) @type)
(delete_statement (from_clause (identifier) @type))
(alter_table (identifier) @type)
(cte (identifier) @type)
(table_column (identifier) @property)
(argument_reference) @variable.parameter

["CASE" "WHEN" "IF" "LOOP" "WHILE" "RETURN"] @keyword.control

((comment) @comment.documentation
 (#match? @comment.documentation "^--!|^/\\*\\*"))
