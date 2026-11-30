/** Docs for a function. */
/// Line docs.
#include <stdio.h>
#define LIMIT 10
#ifdef DEBUG
#endif
struct Item { int value; };
static unsigned long count(struct Item *item, char c, long n) {
  if (c == 'x') { return 0; } else { goto done; }
  switch (n) { case 1: break; default: break; }
  for (int i = 0; i < n; i++) { while (n) { do { n--; } while (n); continue; } }
  printf("%d\n", item->value);
  char *p = malloc(4); free(p);
done:
  return strlen("a\tb");
}
class Parser {
public:
  int parse(Item& item, bool enabled) {
    try { throw 1; } catch (...) { return item.run(); }
    auto f = [](int x) { return x; };
    return this->parse(item, false);
  }
};
