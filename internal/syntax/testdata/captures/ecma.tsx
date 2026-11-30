/** Docs for the module. */
// A plain comment.
const MAX_ITEMS = 42;
var OLD_LIMIT = 7;
let lower = "a\tb\n";
enum Color { Red, Green }
const handler = function (x: number) { return x; };
const arrow = (y: string) => y;
function walk({ a, b }: Opts, [c, d]: number[], ...rest: string[]): void {
  const { e, f } = a;
  if (a) { return; } else if (b) { throw new Error("bad\x41"); }
  switch (c) { case 1: break; default: continue; }
  for (const x of rest) { while (d) { do { d--; } while (d); } }
  try { walk(a); } catch (err) { console.log(err); } finally { lower = `t${a}`; }
}
function opt(p?: { q, r }, s?: [number], ...t: number[]) {}
class Box { size(n: number) { return n; } }
const View = ({ name }: Props) => <Panel title="item" open>{name}<br /></Panel>;
