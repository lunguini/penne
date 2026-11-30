#!/usr/bin/env bash
## Print one item.
MAX_ITEMS=42
show_item() {
    local item="$1"
    if [[ -z "$item" ]]; then
        printf "%s\n" "$item"
        return 0
    fi
}
show_item "hello"
function greet() { local name="$1"; echo "hi $name"; }
