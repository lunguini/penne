--! SQL docs
CREATE TABLE items (
  id INTEGER,
  name TEXT
);
SELECT COUNT(id) AS total FROM items WHERE id > $1;
CREATE TYPE mood AS ENUM ('sad');
