package lspinstall

// Inside is name, an archive entry's slash-separated path, joined under
// dest; it is refused when it would land outside dest (a zip-slip). Other
// packages that unpack into a folder use it, as unzip and untarGz do.
func Inside(dest, name string) (string, error) { return inside(dest, name) }
