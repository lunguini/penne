/** Parse a value. */
const LIMIT = 42;
function parse(item, enabled) {
  if (!enabled) return "none\n";
  return console.log(item.name);
}
function destructure({a}, [b], ...rest) { return ({c}) => c; }
