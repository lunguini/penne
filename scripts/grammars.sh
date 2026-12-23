#!/bin/sh
# Prints the build tags for a release's syntax grammars: every grammar
# gotreesitter has but the copyleft ones (GPL, MPL), which Penne's MIT
# binary must not carry. The library's own licence audit says which.
# With "notices", prints the path of the licence texts to ship instead.
set -eu
cd "$(dirname "$0")/.."
lib=$(GOWORK=off go list -m -f '{{.Dir}}' github.com/odvcencio/gotreesitter)
if [ "${1:-}" = notices ]; then
	echo "$lib/THIRD_PARTY_NOTICES"
	exit
fi
copyleft=$(jq -r '.entries[] | select(.copyleft) | .name' "$lib/licenses/grammars.json")
[ -n "$copyleft" ] || { echo "grammars.sh: no copyleft grammars listed: did the audit's format change?" >&2; exit 1; }
tags=grammar_subset
for f in "$lib"/grammars/z_subset_blob_embed_*.go; do
	name=$(basename "$f" .go)
	name=${name#z_subset_blob_embed_}
	echo "$copyleft" | grep -qx "$name" || tags="$tags grammar_subset_$name"
done
echo "$tags"
