/** Docs for the module. */
// A plain comment.
const MAX_ITEMS = 42;
var OLD_LIMIT = 7;
let lower = "a\tb\n";
const handler = function (x) { return x; };
const arrow = y => y;
function walk({ a, b }, [c, d], ...rest) {
  const { e, f } = a;
  if (a) { return; } else if (b) { throw new Error("bad\x41"); }
  switch (c) { case 1: break; default: continue; }
  for (const x of rest) { while (d) { do { d--; } while (d); } }
  try { walk(a); } catch (err) { console.log(err); } finally { lower = `t${a}`; }
}
class Box { size(n) { return n; } }
