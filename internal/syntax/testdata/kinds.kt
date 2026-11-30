/** Parser docs. */
data class Item(val name: String)
const val MAX_ITEMS = 42
class Parser {
    fun parse(item: Item, enabled: Boolean): String {
        if (!enabled) return "none\n"
        println(item.name)
        val created = Item("new")
        return created.name.trim()
    }
}
fun helper(value: Int): Int { return value }
val f = { x: Int -> x }
