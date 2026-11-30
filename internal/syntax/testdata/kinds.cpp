/** Parse an item. */
struct Item { int value; };
class Parser {
public:
    int parse(Item& item, bool enabled) {
        if (!enabled) return 0;
        return item.run(R"(raw\ntext)");
    }
};
char grade() { return 'A'; }
auto f = [](int x) { return x; };
