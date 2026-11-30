//! Module docs.
/// A data item.
struct Item { name: &'static str, enabled: bool }
const PI: f64 = 3.14;
fn helper(value: i32) -> i32 { value }
impl Item {
    pub fn parse(&self, item: Item, enabled: bool) -> f64 {
        if enabled { return item.score + PI; }
        println!("none\n");
        0.0
    }
}
fn closures() { let f = |x: i32, y| x + y; }
