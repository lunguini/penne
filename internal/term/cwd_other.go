//go:build !linux && (!darwin || !cgo)

package term

func processDirectory(int) string { return "" }
