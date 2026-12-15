//go:build wasip2

package os

import "syscall"

// Pipe returns a connected pair of Files; reads from r return bytes written to w.
// C2 overlay: backed by the syscall virtual pipe table.
func Pipe() (r *File, w *File, err error) {
	var fd [2]int
	if e := syscall.Pipe(fd[:]); e != nil {
		return nil, nil, NewSyscallError("pipe", e)
	}
	return NewFile(uintptr(fd[0]), "|0"), NewFile(uintptr(fd[1]), "|1"), nil
}
