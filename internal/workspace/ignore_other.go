//go:build !unix

package workspace

import "os"

const ignoreOpenFlags = os.O_RDONLY
