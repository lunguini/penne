package workspace

import (
	"os"

	"golang.org/x/sys/unix"
)

// handOver gives f's content to its drive, which may still hold it in a
// cache: flushDrives empties that. File.Sync does both, at some 5 ms a
// file; a change across thousands of files needs the second only once.
func handOver(f *os.File) error {
	for {
		if err := unix.Fsync(int(f.Fd())); err != unix.EINTR {
			return err
		}
	}
}

// flushDrives empties the caches of the drives paths are on.
func flushDrives(paths []string) error {
	done := map[int32]bool{}
	for _, path := range paths {
		var st unix.Stat_t
		if err := unix.Stat(path, &st); err != nil {
			return err
		}
		if done[st.Dev] {
			continue
		}
		done[st.Dev] = true
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		err = f.Sync()
		f.Close()
		if err != nil {
			return err
		}
	}
	return nil
}
