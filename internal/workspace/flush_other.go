//go:build !darwin

package workspace

import "os"

// handOver makes f's content durable: here a sync reaches the drive's
// medium, so flushDrives has nothing left to do.
func handOver(f *os.File) error { return f.Sync() }

func flushDrives([]string) error { return nil }
