//go:build wasip1

package runtime

// C1 spike stub: no netpoller (no pollable fds in MVP guest).
// Proper impl: wasi:io/poll + subscribe-instant/readiness pollables.

func netpollinit() {}

func netpollIsPollDescriptor(fd uintptr) bool { return false }

func netpollopen(fd uintptr, pd *pollDesc) int32 { return 0 }

func netpollarm(pd *pollDesc, mode int) {}

func netpolldisarm(pd *pollDesc, mode int32) {}

func netpollclose(fd uintptr) int32 { return 0 }

func netpollBreak() {}

func netpoll(delay int64) (gList, int32) {
	if delay > 0 {
		usleep(uint32(delay / 1e3))
	}
	return gList{}, 0
}
