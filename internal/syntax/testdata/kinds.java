/** Parser docs. */
class Parser {
    private static final int MAX_ITEMS = 42;
    private String name;
    /** Parse an item. */
    String parse(int size, String item) {
        if (size <= 0) return "none\n";
        return item.trim();
    }
}
class Lambda { Function<Integer, Integer> f = (x) -> x + 1; }
