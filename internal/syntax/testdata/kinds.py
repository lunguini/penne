"""Module docs."""
MAX_ITEMS = 42
class Parser:
    """Parser docs."""
    def parse(self, item: Item, enabled: bool = True) -> str:
        """Parse docs."""
        if not enabled:
            return len(item.name)
        return print("ok\n")
# A regular comment.
def splat(*args, **kwargs): pass
f = lambda a, b=1: a
x = f(key=1)
