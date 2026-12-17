//go:build wasip2
// +build wasip2

package git

import (
	"syscall"
	"time"

	"github.com/go-git/go-git/v5/plumbing/format/index"
)

func init() {
	fillSystemInfo = func(e *index.Entry, sys interface{}) {
		if os, ok := sys.(*syscall.Stat_t); ok {
			// wasip2 Stat_t timestamps are nanoseconds since epoch.
			e.CreatedAt = time.Unix(0, int64(os.Ctime))
			e.Dev = uint32(os.Dev)
			e.Inode = uint32(os.Ino)
			e.GID = os.Gid
			e.UID = os.Uid
		}
	}
}

func isSymlinkWindowsNonAdmin(_ error) bool {
	return false
}
