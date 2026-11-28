//go:build darwin && cgo

package term

/*
#include <libproc.h>
#include <string.h>

static int shell_cwd(int pid, char *path) {
	struct proc_vnodepathinfo info;
	if (proc_pidinfo(pid, PROC_PIDVNODEPATHINFO, 0, &info, sizeof(info)) != sizeof(info)) {
		return 0;
	}
	return strlcpy(path, info.pvi_cdir.vip_path, MAXPATHLEN) < MAXPATHLEN;
}
*/
import "C"

func processDirectory(pid int) string {
	var path [C.MAXPATHLEN]C.char
	if C.shell_cwd(C.int(pid), &path[0]) == 0 {
		return ""
	}
	return C.GoString(&path[0])
}
