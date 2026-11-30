/** Parse a value. */
type Entry = { name: string };
const MAX_ITEMS = 42;
function parse(entry: Entry, enabled: boolean): string {
  if (!enabled) return "no\n";
  return entry.name;
}
class Parser {
  run(size: number) { return parse({ name: "ok" }, size > 0); }
}
enum Color { Red, Green }
function destructure({a, b}: O, [c], ...rest) { return ({e}) => e; }
