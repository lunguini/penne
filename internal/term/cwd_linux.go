package term

import (
	"os"
	"strconv"
)

func processDirectory(pid int) string {
	path, _ := os.Readlink("/proc/" + strconv.Itoa(pid) + "/cwd")
	return path
}
