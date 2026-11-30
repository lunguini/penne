/** Add values. */
#define LIMIT 16
struct Item { int count; };
int add(int left, const struct Item *item) {
    if (left > 0) return printf("%d\n", item->count);
    return 0;
}
char grade(void) { return 'A'; }
