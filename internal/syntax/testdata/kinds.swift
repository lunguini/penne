/// Parser docs.
struct Parser {
    static let MAX_ITEMS = 42
    let name: String
    func parse(_ item: Item, enabled: Bool) -> String {
        if enabled {
            print(item.name)
            return item.name.uppercased()
        }
        return "none\n"
    }
}
func helper(value: Int) -> Int { return value }
struct Box { init() {} }
