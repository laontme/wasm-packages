// Copyright 2023 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build wasip1

package syscall

import (
	"internal/stringslite"
	"sync"
	"runtime"
	"structs"
	"unsafe"
)

// Canonical ABI return buffers live in global memory: the host re-enters
// cabi_realloc while lowering results, which can move the Go stack.
var fdWriteRet p2ResultRet
var fd_filestat_set_sizeRet [2]uint64
var p2DescStatErrnoRet [16]uint64
var p2ReadIntoRet [4]uint64
var p2WriteFromRet [4]uint64
var p2StdinReadIntoRet [4]uint64
var p2FetchDirEntsRet [2]uint64
var p2FetchDirEnts2Ret [8]uint64
var p2StartProcessRet [3]uint64
var fd_syncRet [2]uint64
var path_create_directoryRet [2]uint64
var path_filestat_getRet [16]uint64
var path_filestat_set_timesRet [2]uint64
var path_linkRet [2]uint64
var path_readlinkRet [4]uint64
var path_remove_directoryRet [2]uint64
var path_renameRet [2]uint64
var path_symlinkRet [2]uint64
var path_unlink_fileRet [2]uint64
var path_openRet [2]uint64
var randomGetRet p2ListRet
var fd_fdstat_getRet [2]uint64
var initRet p2ListRet

func init() {
	// Try to set stdio to non-blocking mode before the os package
	// calls NewFile for each fd. NewFile queries the non-blocking flag
	// but doesn't change it, even if the runtime supports non-blocking
	// stdio. Since WebAssembly modules are single-threaded, blocking
	// system calls temporarily halt execution of the module. If the
	// runtime supports non-blocking stdio, the Go runtime is able to
	// use the WASI net poller to poll for read/write readiness and is
	// able to schedule goroutines while waiting.
	// C1 spike: stdio streams are always blocking; skip fdstat calls.
}

type uintptr32 = uint32
type size = uint32
type fdflags = uint32
type filesize = uint64
type filetype = uint8
type lookupflags = uint32
type oflags = uint32
type rights = uint64
type timestamp = uint64
type dircookie = uint64
type filedelta = int64
type fstflags = uint32

type iovec struct {
	_      structs.HostLayout
	buf    uintptr32
	bufLen size
}

const (
	LOOKUP_SYMLINK_FOLLOW = 0x00000001
)

const (
	OFLAG_CREATE    = 0x0001
	OFLAG_DIRECTORY = 0x0002
	OFLAG_EXCL      = 0x0004
	OFLAG_TRUNC     = 0x0008
)

const (
	FDFLAG_APPEND   = 0x0001
	FDFLAG_DSYNC    = 0x0002
	FDFLAG_NONBLOCK = 0x0004
	FDFLAG_RSYNC    = 0x0008
	FDFLAG_SYNC     = 0x0010
)

const (
	RIGHT_FD_DATASYNC = 1 << iota
	RIGHT_FD_READ
	RIGHT_FD_SEEK
	RIGHT_FDSTAT_SET_FLAGS
	RIGHT_FD_SYNC
	RIGHT_FD_TELL
	RIGHT_FD_WRITE
	RIGHT_FD_ADVISE
	RIGHT_FD_ALLOCATE
	RIGHT_PATH_CREATE_DIRECTORY
	RIGHT_PATH_CREATE_FILE
	RIGHT_PATH_LINK_SOURCE
	RIGHT_PATH_LINK_TARGET
	RIGHT_PATH_OPEN
	RIGHT_FD_READDIR
	RIGHT_PATH_READLINK
	RIGHT_PATH_RENAME_SOURCE
	RIGHT_PATH_RENAME_TARGET
	RIGHT_PATH_FILESTAT_GET
	RIGHT_PATH_FILESTAT_SET_SIZE
	RIGHT_PATH_FILESTAT_SET_TIMES
	RIGHT_FD_FILESTAT_GET
	RIGHT_FD_FILESTAT_SET_SIZE
	RIGHT_FD_FILESTAT_SET_TIMES
	RIGHT_PATH_SYMLINK
	RIGHT_PATH_REMOVE_DIRECTORY
	RIGHT_PATH_UNLINK_FILE
	RIGHT_POLL_FD_READWRITE
	RIGHT_SOCK_SHUTDOWN
	RIGHT_SOCK_ACCEPT
)

const (
	WHENCE_SET = 0
	WHENCE_CUR = 1
	WHENCE_END = 2
)

const (
	FILESTAT_SET_ATIM     = 0x0001
	FILESTAT_SET_ATIM_NOW = 0x0002
	FILESTAT_SET_MTIM     = 0x0004
	FILESTAT_SET_MTIM_NOW = 0x0008
)

const (
	// Despite the rights being defined as a 64 bits integer in the spec,
	// wasmtime crashes the program if we set any of the upper 32 bits.
	fullRights  = rights(^uint32(0))
	readRights  = rights(RIGHT_FD_READ | RIGHT_FD_READDIR)
	writeRights = rights(RIGHT_FD_DATASYNC | RIGHT_FD_WRITE | RIGHT_FD_ALLOCATE | RIGHT_PATH_FILESTAT_SET_SIZE)

	// Some runtimes have very strict expectations when it comes to which
	// rights can be enabled on files opened by path_open. The fileRights
	// constant is used as a mask to retain only bits for operations that
	// are supported on files.
	fileRights rights = RIGHT_FD_DATASYNC |
		RIGHT_FD_READ |
		RIGHT_FD_SEEK |
		RIGHT_FDSTAT_SET_FLAGS |
		RIGHT_FD_SYNC |
		RIGHT_FD_TELL |
		RIGHT_FD_WRITE |
		RIGHT_FD_ADVISE |
		RIGHT_FD_ALLOCATE |
		RIGHT_PATH_CREATE_DIRECTORY |
		RIGHT_PATH_CREATE_FILE |
		RIGHT_PATH_LINK_SOURCE |
		RIGHT_PATH_LINK_TARGET |
		RIGHT_PATH_OPEN |
		RIGHT_FD_READDIR |
		RIGHT_PATH_READLINK |
		RIGHT_PATH_RENAME_SOURCE |
		RIGHT_PATH_RENAME_TARGET |
		RIGHT_PATH_FILESTAT_GET |
		RIGHT_PATH_FILESTAT_SET_SIZE |
		RIGHT_PATH_FILESTAT_SET_TIMES |
		RIGHT_FD_FILESTAT_GET |
		RIGHT_FD_FILESTAT_SET_SIZE |
		RIGHT_FD_FILESTAT_SET_TIMES |
		RIGHT_PATH_SYMLINK |
		RIGHT_PATH_REMOVE_DIRECTORY |
		RIGHT_PATH_UNLINK_FILE |
		RIGHT_POLL_FD_READWRITE

	// Runtimes like wasmtime and wasmedge will refuse to open directories
	// if the rights requested by the application exceed the operations that
	// can be performed on a directory.
	dirRights rights = RIGHT_FD_SEEK |
		RIGHT_FDSTAT_SET_FLAGS |
		RIGHT_FD_SYNC |
		RIGHT_PATH_CREATE_DIRECTORY |
		RIGHT_PATH_CREATE_FILE |
		RIGHT_PATH_LINK_SOURCE |
		RIGHT_PATH_LINK_TARGET |
		RIGHT_PATH_OPEN |
		RIGHT_FD_READDIR |
		RIGHT_PATH_READLINK |
		RIGHT_PATH_RENAME_SOURCE |
		RIGHT_PATH_RENAME_TARGET |
		RIGHT_PATH_FILESTAT_GET |
		RIGHT_PATH_FILESTAT_SET_SIZE |
		RIGHT_PATH_FILESTAT_SET_TIMES |
		RIGHT_FD_FILESTAT_GET |
		RIGHT_FD_FILESTAT_SET_TIMES |
		RIGHT_PATH_SYMLINK |
		RIGHT_PATH_REMOVE_DIRECTORY |
		RIGHT_PATH_UNLINK_FILE
)

// https://github.com/WebAssembly/WASI/blob/a2b96e81c0586125cc4dc79a5be0b78d9a059925/legacy/preview1/docs.md#-fd_closefd-fd---result-errno
func fd_close(fd int32) Errno {
	if fd < 3 {
		return 0
	}
	ent := p2Ent(fd)
	if ent == nil {
		return EBADF
	}
	if ent.sockTCP >= 0 {
		if ent.sockIn >= 0 {
			p2InputStreamDrop(ent.sockIn)
		}
		if ent.sockOut >= 0 {
			p2OutputStreamDrop(ent.sockOut)
		}
		p2TCPDrop(ent.sockTCP)
		netpollUnregisterStreams(uintptr(fd))
		p2DelEnt(fd)
		return 0
	}
	if ent.desc < 0 {
		p2DelEnt(fd)
		return 0
	}
	if ent.pipe != nil {
		if ent.pipeWrite {
			ent.pipe.wClosed = true
		} else {
			ent.pipe.rClosed = true
		}
		p2DelEnt(fd)
		return 0
	}
	if ent.dirStream >= 0 {
		p2DirStreamDrop(ent.dirStream)
	}
	p2DescDrop(ent.desc)
	p2DelEnt(fd)
	return 0
}

// https://github.com/WebAssembly/WASI/blob/a2b96e81c0586125cc4dc79a5be0b78d9a059925/legacy/preview1/docs.md#-fd_filestat_set_sizefd-fd-size-filesize---result-errno
func fd_filestat_set_size(fd int32, set_size filesize) Errno {
	ent := p2Ent(fd)
	if ent == nil {
		return EBADF
	}
	ret := unsafe.Slice((*byte)(unsafe.Pointer(&fd_filestat_set_sizeRet[0])), 16)
	p2DescSetSize(ent.desc, set_size, unsafe.Pointer(&ret[0]))
	return p2Res(ret[:])
}

// https://github.com/WebAssembly/WASI/blob/a2b96e81c0586125cc4dc79a5be0b78d9a059925/legacy/preview1/docs.md#-fd_preadfd-fd-iovs-iovec_array-offset-filesize---resultsize-errno
func fd_pread(fd int32, iovs *iovec, iovsLen size, offset filesize, nread *size) Errno {
	ent := p2Ent(fd)
	if ent == nil {
		return EBADF
	}
	if ent.desc < 0 {
		*nread = 0
		return 0
	}
	return p2ReadInto(ent.desc, iovs, iovsLen, offset, true, nread)
}

func fd_pwrite(fd int32, iovs *iovec, iovsLen size, offset filesize, nwritten *size) Errno {
	ent := p2Ent(fd)
	if ent == nil {
		return EBADF
	}
	if ent.desc < 0 {
		var total size
		for i := size(0); i < iovsLen; i++ {
			total += unsafe.Slice(iovs, int(iovsLen))[i].bufLen
		}
		*nwritten = total
		return 0
	}
	return p2WriteFrom(ent.desc, iovs, iovsLen, offset, nwritten)
}

func fd_read(fd int32, iovs *iovec, iovsLen size, nread *size) Errno {
	if fd == 0 {
		return p2StdinReadInto(iovs, iovsLen, nread)
	}
	ent := p2Ent(fd)
	if ent == nil {
		return EBADF
	}
	if ent.pipe != nil {
		if ent.pipeWrite {
			return EBADF
		}
		n := 0
		for i := size(0); i < iovsLen && n < len(ent.pipe.buf); i++ {
			v := &unsafe.Slice(iovs, int(iovsLen))[i]
			m := copy(unsafe.Slice((*byte)(unsafe.Pointer(uintptr(v.buf))), int(v.bufLen)), ent.pipe.buf[n:])
			n += m
		}
		ent.pipe.buf = ent.pipe.buf[n:]
		*nread = size(n)
		return 0
	}
	if ent.sockIn >= 0 {
		return p2SockReadInto(ent.sockIn, iovs, iovsLen, nread)
	}
	if ent.desc == -3 {
		*nread = 0
		return 0
	}
	if ent.desc == -4 {
		var total size
		for i := size(0); i < iovsLen; i++ {
			v := &unsafe.Slice(iovs, int(iovsLen))[i]
			b := unsafe.Slice((*byte)(unsafe.Pointer(uintptr(v.buf))), int(v.bufLen))
			for j := range b {
				b[j] = 0
			}
			total += v.bufLen
		}
		*nread = total
		return 0
	}
	e := p2ReadInto(ent.desc, iovs, iovsLen, ent.off, false, nread)
	if e == 0 {
		ent.off += uint64(*nread)
	}
	return e
}

func fd_readdir(fd int32, buf *byte, bufLen size, cookie dircookie, nwritten *size) Errno {
	ent := p2Ent(fd)
	if ent == nil || ent.desc < 0 {
		return EBADF
	}
	if err := p2FetchDirEnts(ent); err != 0 {
		return err
	}
	var total []byte
	for i := int(cookie); i < len(ent.dirEnts); i++ {
		total = append(total, ent.dirEnts[i]...)
	}
	n := copy(unsafe.Slice(buf, int(bufLen)), total)
	*nwritten = size(n)
	return 0
}

func fd_seek(fd int32, offset filedelta, whence uint32, newoffset *filesize) Errno {
	ent := p2Ent(fd)
	if ent == nil {
		return EBADF
	}
	var base int64
	switch whence {
	case WHENCE_SET:
		base = 0
	case WHENCE_CUR:
		base = int64(ent.off)
	case WHENCE_END:
		var st Stat_t
		if e := p2DescStatErrno(ent.desc, &st); e != 0 {
			return e
		}
		base = int64(st.Size)
	default:
		return EINVAL
	}
	noff := base + offset
	if noff < 0 {
		return EINVAL
	}
	ent.off = uint64(noff)
	*newoffset = filesize(noff)
	return 0
}

// https://github.com/WebAssembly/WASI/blob/a2b96e81c0586125cc4dc79a5be0b78d9a059925/legacy/preview1/docs.md#-fd_fdstat_set_rightsfd-fd-fs_rights_base-rights-fs_rights_inheriting-rights---result-errno
func fd_fdstat_set_rights(fd int32, rightsBase rights, rightsInheriting rights) Errno {
	return 0
}

func fd_filestat_get(fd int32, buf unsafe.Pointer) Errno {
	st := (*Stat_t)(buf)
	if fd < 3 {
		st.Filetype = FILETYPE_CHARACTER_DEVICE
		st.Mode = 0600
		return 0
	}
	if ent0 := p2Ent(fd); ent0 != nil && ent0.desc < 0 {
		st.Filetype = FILETYPE_CHARACTER_DEVICE
		st.Mode = 0600
		return 0
	}
	ent := p2Ent(fd)
	if ent == nil {
		return EBADF
	}
	return p2DescStatErrno(ent.desc, st)
}

type p2ResultRet struct {
	tag     uint32
	payload uint64
}

//go:wasmimport wasi:cli/stdout@0.2.9 get-stdout
func p2GetStdout() int32

//go:wasmimport wasi:cli/stderr@0.2.9 get-stderr
func p2GetStderr() int32

//go:noescape
//go:wasmimport wasi:io/streams@0.2.9 [method]output-stream.check-write
func p2StreamCheckWrite(handle int32, ret unsafe.Pointer)

//go:wasmimport wasi:io/streams@0.2.9 [method]output-stream.write
func p2StreamWrite(handle int32, ptr *byte, n uint32, ret unsafe.Pointer)

//go:wasmimport wasi:io/streams@0.2.9 [method]output-stream.blocking-flush
func p2StreamFlush(handle int32, ret unsafe.Pointer)

var p2StdoutHandle int32 = -1
var p2StderrHandle int32 = -1

func fd_write(fd int32, iovs *iovec, iovsLen size, nwritten *size) Errno {
	var h int32
	switch fd {
	case 1:
		if p2StdoutHandle < 0 {
			p2StdoutHandle = p2GetStdout()
		}
		h = p2StdoutHandle
	case 2:
		if p2StderrHandle < 0 {
			p2StderrHandle = p2GetStderr()
		}
		h = p2StderrHandle
	default:
		ent := p2Ent(fd)
		if ent == nil {
			return EBADF
		}
		if ent.pipe != nil {
			if !ent.pipeWrite || ent.pipe.rClosed {
				return EPIPE
			}
			for i := size(0); i < iovsLen; i++ {
				v := &unsafe.Slice(iovs, int(iovsLen))[i]
				ent.pipe.buf = append(ent.pipe.buf, unsafe.Slice((*byte)(unsafe.Pointer(uintptr(v.buf))), int(v.bufLen))...)
				*nwritten += v.bufLen
			}
			return 0
		}
		if ent.sockOut >= 0 {
			return p2SockWriteFrom(ent.sockOut, iovs, iovsLen, nwritten)
		}
		if ent.desc < 0 {
			var total size
			for i := size(0); i < iovsLen; i++ {
				total += unsafe.Slice(iovs, int(iovsLen))[i].bufLen
			}
			*nwritten = total
			return 0
		}
		off := ent.off
		if ent.append {
			var st Stat_t
			if e := p2DescStatErrno(ent.desc, &st); e != 0 {
				return e
			}
			off = st.Size
		}
		e := p2WriteFrom(ent.desc, iovs, iovsLen, off, nwritten)
		if e == 0 {
			ent.off = off + uint64(*nwritten)
		}
		return e
	}
	var total size
	for i := size(0); i < iovsLen; i++ {
		v := (*iovec)(unsafe.Pointer(uintptr(unsafe.Pointer(iovs)) + uintptr(i)*unsafe.Sizeof(iovec{})))
		if v.bufLen == 0 {
			continue
		}
		off := size(0)
		for off < v.bufLen {
			ret := &fdWriteRet
			p2StreamCheckWrite(h, unsafe.Pointer(ret))
			if ret.tag != 0 {
				return EIO
			}
			permit := ret.payload
			if permit == 0 {
				return EIO
			}
			chunk := v.bufLen - off
			if uint64(chunk) > permit {
				chunk = size(permit)
			}
			p2StreamWrite(h, (*byte)(unsafe.Pointer(uintptr(v.buf)+uintptr(off))), chunk, unsafe.Pointer(ret))
			if ret.tag != 0 {
				return EIO
			}
			off += chunk
		}
		total += v.bufLen
	}
	ret := &fdWriteRet
	p2StreamFlush(h, unsafe.Pointer(ret))
	if ret.tag != 0 {
		return EIO
	}
	*nwritten = total
	return 0
}

// --- C2: P2 filesystem backend ---
type p2pipe struct {
	buf     []byte
	wClosed bool
	rClosed bool
}

type p2fdEnt struct {
	desc      int32
	off       uint64
	append    bool
	dirEnts   [][]byte
	dirStream int32
	pipe      *p2pipe
	pipeWrite bool
	// Brokered TCP socket (desc == -2): host wdasi tcp-socket handle and
	// its two streams, -1 when absent.
	sockTCP int32
	sockIn  int32
	sockOut int32
}

var p2fds = map[int32]*p2fdEnt{}
var p2NextFD int32 = 3

// p2fdMu guards p2fds/p2NextFD: the compiler frontend opens files from
// parallel goroutines, and unlocked concurrent map access fatalthrows
// ("concurrent map read and map write") in the wasm guest.
var p2fdMu sync.Mutex

func p2Ent(fd int32) *p2fdEnt {
	p2fdMu.Lock()
	defer p2fdMu.Unlock()
	return p2fds[fd]
}

func p2SetEnt(fd int32, ent *p2fdEnt) {
	p2fdMu.Lock()
	p2fds[fd] = ent
	p2fdMu.Unlock()
}

func p2DelEnt(fd int32) {
	p2fdMu.Lock()
	delete(p2fds, fd)
	p2fdMu.Unlock()
}

func p2AllocFD(desc int32) int32 {
	p2fdMu.Lock()
	fd := p2NextFD
	p2NextFD++
	p2fds[fd] = &p2fdEnt{desc: desc, dirStream: -1, sockTCP: -1, sockIn: -1, sockOut: -1}
	p2fdMu.Unlock()
	return fd
}

func p2ErrnoMap(code byte) Errno {
	switch code {
	case 0:
		return EACCES
	case 1:
		return EAGAIN
	case 2:
		return EBUSY
	case 3:
		return EBADF
	case 4:
		return EBUSY
	case 5:
		return EDEADLK
	case 6:
		return EIO
	case 7:
		return EEXIST
	case 8:
		return EFBIG
	case 9:
		return EILSEQ
	case 10:
		return EINPROGRESS
	case 11:
		return EINTR
	case 12:
		return EINVAL
	case 13:
		return EIO
	case 14:
		return EISDIR
	case 15:
		return ELOOP
	case 16:
		return EMLINK
	case 17:
		return EMSGSIZE
	case 18:
		return ENAMETOOLONG
	case 19:
		return ENODEV
	case 20:
		return ENOENT
	case 21:
		return ENOLCK
	case 22:
		return ENOMEM
	case 23:
		return ENOSPC
	case 24:
		return ENOTDIR
	case 25:
		return ENOTEMPTY
	case 26:
		return EIO
	case 27:
		return ENOSYS
	case 28:
		return ENOTTY
	case 29:
		return ENXIO
	case 30:
		return EOVERFLOW
	case 31:
		return EPERM
	case 32:
		return EPIPE
	case 33:
		return EROFS
	case 34:
		return ESPIPE
	case 35:
		return ETXTBSY
	case 36:
		return EXDEV
	}
	return EIO
}

func p2Res(ret []byte) Errno {
	return p2ResOff(ret, 1)
}

// p2ResOff reads an error-code payload at the canonical result payload
// offset for the call (alignment of the ok payload type).
func p2ResOff(ret []byte, off int) Errno {
	if ret[0] == 0 {
		return 0
	}
	return p2ErrnoMap(byte(p2U32(ret, off)))
}

func p2U32(b []byte, off int) uint32 { return *(*uint32)(unsafe.Pointer(&b[off])) }
func p2U64(b []byte, off int) uint64 { return *(*uint64)(unsafe.Pointer(&b[off])) }

type p2ListRet struct {
	ptr uintptr32
	len uint32
}

//go:noescape
//go:wasmimport wasi:filesystem/preopens@0.2.9 get-directories
func p2GetDirectories(ret unsafe.Pointer)

//go:noescape
//go:wasmimport wasi:filesystem/types@0.2.9 [resource-drop]descriptor
func p2DescDrop(handle int32)

//go:noescape
//go:wasmimport wasi:filesystem/types@0.2.9 [method]descriptor.open-at
func p2OpenAt(dir int32, dirFlags uint32, path *byte, pathLen uint32, openFlags uint32, descFlags uint32, ret unsafe.Pointer)

//go:noescape
//go:wasmimport wasi:filesystem/types@0.2.9 [method]descriptor.read
func p2DescRead(desc int32, length uint64, offset uint64, ret unsafe.Pointer)

//go:noescape
//go:wasmimport wasi:filesystem/types@0.2.9 [method]descriptor.write
func p2DescWrite(desc int32, ptr *byte, n uint32, offset uint64, ret unsafe.Pointer)

//go:noescape
//go:wasmimport wasi:filesystem/types@0.2.9 [method]descriptor.stat
func p2DescStat(desc int32, ret unsafe.Pointer)

//go:noescape
//go:wasmimport wasi:filesystem/types@0.2.9 [method]descriptor.stat-at
func p2DescStatAt(desc int32, flags uint32, path *byte, pathLen uint32, ret unsafe.Pointer)

//go:noescape
//go:wasmimport wasi:filesystem/types@0.2.9 [method]descriptor.get-type
func p2DescGetType(desc int32, ret unsafe.Pointer)

//go:noescape
//go:wasmimport wasi:filesystem/types@0.2.9 [method]descriptor.set-size
func p2DescSetSize(desc int32, size uint64, ret unsafe.Pointer)

//go:noescape
//go:wasmimport wasi:filesystem/types@0.2.9 [method]descriptor.sync-data
func p2DescSyncData(desc int32, ret unsafe.Pointer)

//go:noescape
//go:wasmimport wasi:filesystem/types@0.2.9 [method]descriptor.create-directory-at
func p2CreateDirAt(desc int32, path *byte, pathLen uint32, ret unsafe.Pointer)

//go:noescape
//go:wasmimport wasi:filesystem/types@0.2.9 [method]descriptor.remove-directory-at
func p2RemoveDirAt(desc int32, path *byte, pathLen uint32, ret unsafe.Pointer)

//go:noescape
//go:wasmimport wasi:filesystem/types@0.2.9 [method]descriptor.unlink-file-at
func p2UnlinkAt(desc int32, path *byte, pathLen uint32, ret unsafe.Pointer)

//go:noescape
//go:wasmimport wasi:filesystem/types@0.2.9 [method]descriptor.rename-at
func p2RenameAt(oldDesc int32, oldPath *byte, oldPathLen uint32, newDesc int32, newPath *byte, newPathLen uint32, ret unsafe.Pointer)

//go:noescape
//go:wasmimport wasi:filesystem/types@0.2.9 [method]descriptor.link-at
func p2LinkAt(oldDesc int32, flags uint32, oldPath *byte, oldPathLen uint32, newDesc int32, newPath *byte, newPathLen uint32, ret unsafe.Pointer)

//go:noescape
//go:wasmimport wasi:filesystem/types@0.2.9 [method]descriptor.symlink-at
func p2SymlinkAt(desc int32, oldPath *byte, oldPathLen uint32, newPath *byte, newPathLen uint32, ret unsafe.Pointer)

//go:noescape
//go:wasmimport wasi:filesystem/types@0.2.9 [method]descriptor.readlink-at
func p2ReadlinkAt(desc int32, path *byte, pathLen uint32, ret unsafe.Pointer)

//go:noescape
//go:wasmimport wasi:filesystem/types@0.2.9 [method]descriptor.set-times-at
func p2SetTimesAt(desc int32, flags uint32, path *byte, pathLen uint32, atimTag uint32, atimSec uint64, atimNsec uint32, mtimTag uint32, mtimSec uint64, mtimNsec uint32, ret unsafe.Pointer)

//go:noescape
//go:wasmimport wasi:filesystem/types@0.2.9 [method]descriptor.set-times
func p2SetTimes(desc int32, atimTag uint32, atimSec uint64, atimNsec uint32, mtimTag uint32, mtimSec uint64, mtimNsec uint32, ret unsafe.Pointer)

//go:noescape
//go:wasmimport wasi:filesystem/types@0.2.9 [method]descriptor.read-directory
func p2ReadDirectory(desc int32, ret unsafe.Pointer)

//go:noescape
//go:wasmimport wasi:filesystem/types@0.2.9 [method]directory-entry-stream.read-directory-entry
func p2ReadDirEntry(stream int32, ret unsafe.Pointer)

//go:noescape
//go:wasmimport wasi:filesystem/types@0.2.9 [resource-drop]directory-entry-stream
func p2DirStreamDrop(handle int32)

//go:noescape
//go:wasmimport wasi:cli/stdin@0.2.9 get-stdin
func p2GetStdin() int32

//go:noescape
//go:wasmimport wasi:io/streams@0.2.9 [method]input-stream.read
func p2StreamRead(handle int32, length uint64, ret unsafe.Pointer)

//go:noescape
//go:wasmimport wasi:random/random@0.2.9 get-random-bytes
func p2GetRandom(n uint64, ret unsafe.Pointer)

var p2StdinHandle int32 = -1

func p2Filetype(dt byte) byte {
	switch dt {
	case 4: // fifo: Go wasip1 has no fifo type
		return FILETYPE_UNKNOWN
	case 5: // symbolic-link
		return FILETYPE_SYMBOLIC_LINK
	case 6: // regular-file
		return FILETYPE_REGULAR_FILE
	}
	return dt
}

func p2StatToStatT(ret []byte, st *Stat_t) {
	st.Dev = 0
	st.Ino = 0
	st.Filetype = p2Filetype(ret[8])
	st.Nlink = p2U64(ret, 16)
	st.Size = p2U64(ret, 24)
	st.Atime = p2OptTimeNs(ret, 32)
	st.Mtime = p2OptTimeNs(ret, 56)
	st.Ctime = p2OptTimeNs(ret, 80)
	st.Uid = 0
	st.Gid = 0
}

func p2OptTimeNs(ret []byte, off int) uint64 {
	if ret[off] == 0 {
		return 0
	}
	return p2U64(ret, off+8)*1e9 + uint64(p2U32(ret, off+16))
}

func p2DescStatErrno(desc int32, st *Stat_t) Errno {
	ret := unsafe.Slice((*byte)(unsafe.Pointer(&p2DescStatErrnoRet[0])), 128)
	p2DescStat(desc, unsafe.Pointer(&ret[0]))
	if e := p2ResOff(ret[:], 8); e != 0 {
		return e
	}
	p2StatToStatT(ret[:], st)
	return 0
}

func p2NewTimestamp(ts timestamp, set bool, now bool) (uint32, uint64, uint32) {
	if now {
		return 1, 0, 0
	}
	if !set {
		return 0, 0, 0
	}
	return 2, ts / 1e9, uint32(ts % 1e9)
}

func p2ReadInto(desc int32, iovs *iovec, iovsLen size, offset uint64, explicit bool, nread *size) Errno {
	var totalRead int
	curOff := offset
	for i := size(0); i < iovsLen; i++ {
		v := &unsafe.Slice(iovs, int(iovsLen))[i]
		if v.bufLen == 0 {
			continue
		}
		dst := unsafe.Slice((*byte)(unsafe.Pointer(uintptr(v.buf))), int(v.bufLen))
		for len(dst) > 0 {
			want := dst
			if len(want) > 256<<10 {
				want = want[:256<<10]
			}
			ret := unsafe.Slice((*byte)(unsafe.Pointer(&p2ReadIntoRet[0])), 32)
			p2DescRead(desc, uint64(len(want)), curOff, unsafe.Pointer(&ret[0]))
			if e := p2ResOff(ret[:], 4); e != 0 {
				return e
			}
			src := unsafe.Slice((*byte)(unsafe.Pointer(uintptr(p2U32(ret[:], 4)))), int(p2U32(ret[:], 8)))
			n := copy(dst, src)

			runtime.CanonFree(p2U32(ret[:], 4), p2U32(ret[:], 8), 1)
			totalRead += n
			curOff += uint64(n)
			dst = dst[n:]
			if n < len(want) {
				*nread = size(totalRead)
				return 0
			}
		}
	}
	*nread = size(totalRead)
	return 0
}

func p2WriteFrom(desc int32, iovs *iovec, iovsLen size, offset uint64, nwritten *size) Errno {
	var total size
	for i := size(0); i < iovsLen; i++ {
		v := &unsafe.Slice(iovs, int(iovsLen))[i]
		if v.bufLen == 0 {
			continue
		}
		b := unsafe.Slice((*byte)(unsafe.Pointer(uintptr(v.buf))), int(v.bufLen))
		for len(b) > 0 {
			chunk := b
			if len(chunk) > 256<<10 {
				chunk = chunk[:256<<10]
			}
			ret := unsafe.Slice((*byte)(unsafe.Pointer(&p2WriteFromRet[0])), 32)
			p2DescWrite(desc, &chunk[0], uint32(len(chunk)), offset+uint64(total), unsafe.Pointer(&ret[0]))
			if e := p2ResOff(ret[:], 8); e != 0 {
				return e
			}
			total += size(len(chunk))
			b = b[len(chunk):]
		}
	}
	*nwritten = total
	return 0
}

func p2StdinReadInto(iovs *iovec, iovsLen size, nread *size) Errno {
	if p2StdinHandle < 0 {
		p2StdinHandle = p2GetStdin()
	}
	var total uint32
	for i := size(0); i < iovsLen; i++ {
		total += unsafe.Slice(iovs, int(iovsLen))[i].bufLen
	}
	ret := unsafe.Slice((*byte)(unsafe.Pointer(&p2StdinReadIntoRet[0])), 32)
	p2StreamRead(p2StdinHandle, uint64(total), unsafe.Pointer(&ret[0]))
	if ret[0] != 0 {
		return EIO
	}
	src := unsafe.Slice((*byte)(unsafe.Pointer(uintptr(p2U32(ret[:], 4)))), int(p2U32(ret[:], 8)))
	srcLen := int(p2U32(ret[:], 8))
	srcCopy := append([]byte(nil), src...)
	runtime.CanonFree(p2U32(ret[:], 4), p2U32(ret[:], 8), 1)
	src = srcCopy
	pos := 0
	left := srcLen
	for i := size(0); i < iovsLen && left > 0; i++ {
		n := copy(unsafe.Slice((*byte)(unsafe.Pointer(uintptr(unsafe.Slice(iovs, int(iovsLen))[i].buf))), int(unsafe.Slice(iovs, int(iovsLen))[i].bufLen)), src[pos:])
		pos += n
		left -= n
	}
	*nread = size(srcLen)
	return 0
}

func p2FetchDirEnts(ent *p2fdEnt) Errno {
	if ent.dirEnts != nil {
		return 0
	}
	ret := unsafe.Slice((*byte)(unsafe.Pointer(&p2FetchDirEntsRet[0])), 16)
	p2ReadDirectory(ent.desc, unsafe.Pointer(&ret[0]))
	if e := p2ResOff(ret[:], 4); e != 0 {
		return e
	}
	stream := int32(p2U32(ret[:], 4))
	ent.dirStream = stream
	ent.dirEnts = [][]byte{}
	idx := uint64(0)
	for {
		rret := unsafe.Slice((*byte)(unsafe.Pointer(&p2FetchDirEnts2Ret[0])), 64)
		p2ReadDirEntry(stream, unsafe.Pointer(&rret[0]))
		if e := p2ResOff(rret[:], 8); e != 0 {
			return e
		}
		if rret[4] == 0 {
			break
		}
		// Host directory-entry record is {type, name} at offset 8:
		// type@8, namePtr@12, nameLen@16 (option disc@4).
		namePtr := p2U32(rret[:], 12)
		nameLen := int(p2U32(rret[:], 16))
		typ := rret[8]
		name := unsafe.Slice((*byte)(unsafe.Pointer(uintptr(namePtr))), nameLen)
		raw := make([]byte, 0, 24+len(name))
		var hdr [24]byte
		*(*uint64)(unsafe.Pointer(&hdr[0])) = idx + 1
		*(*uint32)(unsafe.Pointer(&hdr[16])) = uint32(nameLen)
		hdr[20] = p2Filetype(typ)
		raw = append(raw, hdr[:]...)
		raw = append(raw, name...)
		runtime.CanonFree(namePtr, uint32(nameLen), 1)
		ent.dirEnts = append(ent.dirEnts, raw)
		idx++
	}
	return 0
}

// --- emmux:proc spawn (virtual exec) ---
type p2Str struct {
	ptr uintptr32
	len uint32
}

//go:noescape
//go:wasmimport emmux:proc/process@0.1.0 spawn
func p2Spawn(argvPtr *byte, argvLen uint32, envPtr *byte, envLen uint32, cwdPtr *byte, cwdLen uint32, stdinPtr *byte, stdinLen uint32, ret unsafe.Pointer)

var p2ProcExit = map[int]uint32{}
var p2NextPID = 1000

func p2StrList(strs []string) []p2Str {
	out := make([]p2Str, len(strs))
	for i, str := range strs {
		out[i] = p2Str{ptr: uintptr32(uintptr(unsafe.Pointer(unsafe.StringData(str)))), len: uint32(len(str))}
	}
	return out
}

func p2StartProcess(argv0 string, argv []string, attr *ProcAttr) (int, uintptr, error) {
	dir := attr.Dir
	if dir == "" {
		dir = cwd
	}
	env := attr.Env
	if env == nil {
		env = Environ()
	}
	var stdin []byte
	getFD := func(i int) int {
		if i < len(attr.Files) {
			return int(attr.Files[i])
		}
		return -1
	}
	if fd0 := getFD(0); fd0 >= 3 {
		if ent := p2Ent(int32(fd0)); ent != nil && ent.pipe != nil {
			stdin = append([]byte(nil), ent.pipe.buf...)
			ent.pipe.buf = ent.pipe.buf[:0]
		} else if ent := p2Ent(int32(fd0)); ent != nil && ent.desc >= 0 {
			// regular file: read from current offset via descriptor read
			var buf [8192]byte
			nr := size(0)
			_ = p2ReadInto(ent.desc, &iovec{buf: uintptr32(uintptr(unsafe.Pointer(&buf[0]))), bufLen: size(len(buf))}, 1, ent.off, true, &nr)
			stdin = append(stdin, buf[:nr]...)
		}
	}
	argvList := p2StrList(argv)
	type p2KV struct {
		kp, kl, vp, vl uint32
	}
	envTuples := make([]p2KV, len(env))
	for i, e := range env {
		k, v, _ := stringsliteCut(e)
		envTuples[i] = p2KV{
			uint32(uintptr(unsafe.Pointer(unsafe.StringData(k)))), uint32(len(k)),
			uint32(uintptr(unsafe.Pointer(unsafe.StringData(v)))), uint32(len(v)),
		}
	}
	ret := unsafe.Slice((*byte)(unsafe.Pointer(&p2StartProcessRet[0])), 24)
	cwdData := (*byte)(unsafe.Pointer(unsafe.StringData(dir)))
	argvPtr := (*byte)(unsafe.Pointer(unsafe.SliceData(argvList)))
	envPtr := (*byte)(unsafe.Pointer(unsafe.SliceData(envTuples)))
	var stdinPtr *byte
	if len(stdin) > 0 {
		stdinPtr = &stdin[0]
	}
	p2Spawn(argvPtr, uint32(len(argvList)), envPtr, uint32(len(envTuples)), cwdData, uint32(len(dir)), stdinPtr, uint32(len(stdin)), unsafe.Pointer(&ret[0]))
	if ret[0] != 0 {
		msg := unsafe.Slice((*byte)(unsafe.Pointer(uintptr(p2U32(ret[:], 4)))), int(p2U32(ret[:], 8)))
		errStr := string(msg)
		runtime.CanonFree(p2U32(ret[:], 4), p2U32(ret[:], 8), 1)
		return 0, 0, p2SpawnError(errStr)
	}
	code := p2U32(ret[:], 4)
	outPtr, outLen := p2U32(ret[:], 8), int(p2U32(ret[:], 12))
	errPtr, errLen := p2U32(ret[:], 16), int(p2U32(ret[:], 20))
	if fd1 := getFD(1); fd1 >= 0 && outLen > 0 {
		out := unsafe.Slice((*byte)(unsafe.Pointer(uintptr(outPtr))), outLen)
		for len(out) > 0 {
			n, werr := Write(fd1, out)
			if werr != nil || n == 0 {
				break
			}
			out = out[n:]
		}
	}
	if fd2 := getFD(2); fd2 >= 0 && errLen > 0 {
		out := unsafe.Slice((*byte)(unsafe.Pointer(uintptr(errPtr))), errLen)
		for len(out) > 0 {
			n, werr := Write(fd2, out)
			if werr != nil || n == 0 {
				break
			}
			out = out[n:]
		}
	}
	if outLen > 0 {
		runtime.CanonFree(outPtr, uint32(outLen), 1)
	}
	if errLen > 0 {
		runtime.CanonFree(errPtr, uint32(errLen), 1)
	}
	p2NextPID++
	p2ProcExit[p2NextPID] = code
	return p2NextPID, 0, nil
}

func p2Wait4(pid int, wstatus *WaitStatus, options int, rusage *Rusage) (int, error) {
	code, ok := p2ProcExit[pid]
	if !ok {
		if pid <= 0 {
			return 0, ECHILD
		}
		return 0, ECHILD
	}
	delete(p2ProcExit, pid)
	*wstatus = WaitStatus(code << 8)
	return pid, nil
}

func fd_sync(fd int32) Errno {
	ent := p2Ent(fd)
	if ent == nil {
		return EBADF
	}
	ret := unsafe.Slice((*byte)(unsafe.Pointer(&fd_syncRet[0])), 16)
	p2DescSyncData(ent.desc, unsafe.Pointer(&ret[0]))
	return p2Res(ret[:])
}

func path_create_directory(fd int32, path *byte, pathLen size) Errno {
	ent := p2Ent(fd)
	if ent == nil {
		return EBADF
	}
	ret := unsafe.Slice((*byte)(unsafe.Pointer(&path_create_directoryRet[0])), 16)
	p2CreateDirAt(ent.desc, path, uint32(pathLen), unsafe.Pointer(&ret[0]))
	return p2Res(ret[:])
}

func path_filestat_get(fd int32, flags lookupflags, path *byte, pathLen size, buf unsafe.Pointer) Errno {
	ent := p2Ent(fd)
	if ent == nil {
		return EBADF
	}
	ret := unsafe.Slice((*byte)(unsafe.Pointer(&path_filestat_getRet[0])), 128)
	p2DescStatAt(ent.desc, uint32(flags), path, uint32(pathLen), unsafe.Pointer(&ret[0]))
	if e := p2ResOff(ret[:], 8); e != 0 {
		return e
	}
	p2StatToStatT(ret[:], (*Stat_t)(buf))
	// Tool binaries in the GOROOT pack are virtual (executed via the proc
	// registry); report execute permission so exec.LookPath accepts them.
	if pathStr := unsafe.String(path, int(pathLen)); stringslite.HasPrefix(pathStr, "pkg/tool/") {
		(*Stat_t)(buf).Mode |= 0111
	}
	return 0
}

func path_filestat_set_times(fd int32, flags lookupflags, path *byte, pathLen size, atim timestamp, mtim timestamp, fstflags fstflags) Errno {
	ent := p2Ent(fd)
	if ent == nil {
		return EBADF
	}
	at, asec, ansec := p2NewTimestamp(atim, fstflags&FILESTAT_SET_ATIM != 0, fstflags&FILESTAT_SET_ATIM_NOW != 0)
	mt, msec, mnsec := p2NewTimestamp(mtim, fstflags&FILESTAT_SET_MTIM != 0, fstflags&FILESTAT_SET_MTIM_NOW != 0)
	ret := unsafe.Slice((*byte)(unsafe.Pointer(&path_filestat_set_timesRet[0])), 16)
	p2SetTimesAt(ent.desc, uint32(flags), path, uint32(pathLen), at, asec, ansec, mt, msec, mnsec, unsafe.Pointer(&ret[0]))
	return p2Res(ret[:])
}

func path_link(oldFd int32, oldFlags lookupflags, oldPath *byte, oldPathLen size, newFd int32, newPath *byte, newPathLen size) Errno {
	oent := p2Ent(oldFd)
	nent := p2Ent(newFd)
	if oent == nil || nent == nil {
		return EBADF
	}
	ret := unsafe.Slice((*byte)(unsafe.Pointer(&path_linkRet[0])), 16)
	p2LinkAt(oent.desc, uint32(oldFlags), oldPath, uint32(oldPathLen), nent.desc, newPath, uint32(newPathLen), unsafe.Pointer(&ret[0]))
	return p2Res(ret[:])
}

func path_readlink(fd int32, path *byte, pathLen size, buf *byte, bufLen size, nwritten *size) Errno {
	ent := p2Ent(fd)
	if ent == nil {
		return EBADF
	}
	ret := unsafe.Slice((*byte)(unsafe.Pointer(&path_readlinkRet[0])), 32)
	p2ReadlinkAt(ent.desc, path, uint32(pathLen), unsafe.Pointer(&ret[0]))
	if e := p2ResOff(ret[:], 4); e != 0 {
		return e
	}
	src := unsafe.Slice((*byte)(unsafe.Pointer(uintptr(p2U32(ret[:], 4)))), int(p2U32(ret[:], 8)))
	n := copy(unsafe.Slice(buf, int(bufLen)), src)
	runtime.CanonFree(p2U32(ret[:], 4), p2U32(ret[:], 8), 1)
	*nwritten = size(n)
	return 0
}

func path_remove_directory(fd int32, path *byte, pathLen size) Errno {
	ent := p2Ent(fd)
	if ent == nil {
		return EBADF
	}
	ret := unsafe.Slice((*byte)(unsafe.Pointer(&path_remove_directoryRet[0])), 16)
	p2RemoveDirAt(ent.desc, path, uint32(pathLen), unsafe.Pointer(&ret[0]))
	return p2Res(ret[:])
}

func path_rename(oldFd int32, oldPath *byte, oldPathLen size, newFd int32, newPath *byte, newPathLen size) Errno {
	oent := p2Ent(oldFd)
	nent := p2Ent(newFd)
	if oent == nil || nent == nil {
		return EBADF
	}
	ret := unsafe.Slice((*byte)(unsafe.Pointer(&path_renameRet[0])), 16)
	p2RenameAt(oent.desc, oldPath, uint32(oldPathLen), nent.desc, newPath, uint32(newPathLen), unsafe.Pointer(&ret[0]))
	return p2Res(ret[:])
}

func path_symlink(oldPath *byte, oldPathLen size, fd int32, newPath *byte, newPathLen size) Errno {
	ent := p2Ent(fd)
	if ent == nil {
		return EBADF
	}
	ret := unsafe.Slice((*byte)(unsafe.Pointer(&path_symlinkRet[0])), 16)
	p2SymlinkAt(ent.desc, oldPath, uint32(oldPathLen), newPath, uint32(newPathLen), unsafe.Pointer(&ret[0]))
	return p2Res(ret[:])
}

func path_unlink_file(fd int32, path *byte, pathLen size) Errno {
	ent := p2Ent(fd)
	if ent == nil {
		return EBADF
	}
	ret := unsafe.Slice((*byte)(unsafe.Pointer(&path_unlink_fileRet[0])), 16)
	p2UnlinkAt(ent.desc, path, uint32(pathLen), unsafe.Pointer(&ret[0]))
	return p2Res(ret[:])
}

func path_open(rootFD int32, dirflags lookupflags, path *byte, pathLen size, oflags oflags, fsRightsBase rights, fsRightsInheriting rights, fsFlags fdflags, fd *int32) Errno {
	rent := p2Ent(rootFD)
	if rent == nil {
		if rootFD < 0 {
			return ENOENT
		}
		return EBADF
	}
	var descFlags uint32 = 1 << 5 // mutate-directory (host enforces mount rights)
	if fsRightsBase&RIGHT_FD_READ != 0 {
		descFlags |= 1 << 0
	}
	if fsRightsBase&RIGHT_FD_WRITE != 0 {
		descFlags |= 1 << 1
	}
	ret := unsafe.Slice((*byte)(unsafe.Pointer(&path_openRet[0])), 16)
	p2OpenAt(rent.desc, uint32(dirflags), path, uint32(pathLen), uint32(oflags), descFlags, unsafe.Pointer(&ret[0]))
	if e := p2ResOff(ret[:], 4); (e == EACCES || e == EROFS || e == EPERM) && descFlags&(1<<5) != 0 {
		p2OpenAt(rent.desc, uint32(dirflags), path, uint32(pathLen), uint32(oflags), descFlags&^(1<<5), unsafe.Pointer(&ret[0]))
	}
	if e := p2ResOff(ret[:], 4); e != 0 {
		return e
	}
	nfd := p2AllocFD(int32(p2U32(ret[:], 4)))
	if fsFlags&FDFLAG_APPEND != 0 {
		p2Ent(nfd).append = true
	}
	*fd = nfd
	return 0
}

func random_get(buf *byte, bufLen size) Errno {
	ret := &randomGetRet
	p2GetRandom(uint64(bufLen), unsafe.Pointer(ret))
	if ret.len != uint32(bufLen) {
		return EIO
	}
	copy(unsafe.Slice(buf, int(bufLen)), unsafe.Slice((*byte)(unsafe.Pointer(uintptr(ret.ptr))), int(ret.len)))
	runtime.CanonFree(ret.ptr, ret.len, 1)
	return 0
}

// https://github.com/WebAssembly/WASI/blob/a2b96e81c0586125cc4dc79a5be0b78d9a059925/legacy/preview1/docs.md#-fdstat-record
// fdflags must be at offset 2, hence the uint16 type rather than the
// fdflags (uint32) type.
type fdstat struct {
	_                structs.HostLayout
	filetype         filetype
	fdflags          uint16
	rightsBase       rights
	rightsInheriting rights
}

func fd_fdstat_get(fd int32, buf *fdstat) Errno {
	b := unsafe.Slice((*byte)(unsafe.Pointer(buf)), 24)
	for i := range b {
		b[i] = 0
	}
	if fd < 3 {
		buf.filetype = FILETYPE_CHARACTER_DEVICE
		return 0
	}
	ent := p2Ent(fd)
	if ent == nil {
		return EBADF
	}
	if ent.pipe != nil || ent.desc < 0 {
		buf.filetype = FILETYPE_CHARACTER_DEVICE
		return 0
	}
	ret := unsafe.Slice((*byte)(unsafe.Pointer(&fd_fdstat_getRet[0])), 16)
	p2DescGetType(ent.desc, unsafe.Pointer(&ret[0]))
	if e := p2Res(ret[:]); e != 0 {
		return e
	}
	buf.filetype = p2Filetype(ret[1])
	if ent.append {
		buf.fdflags |= FDFLAG_APPEND
	}
	return 0
}

func fd_fdstat_set_flags(fd int32, flags fdflags) Errno { return 0 }

// fd_fdstat_get_flags is accessed from internal/syscall/unix
//go:linkname fd_fdstat_get_flags

func fd_fdstat_get_flags(fd int) (uint32, error) {
	var stat fdstat
	errno := fd_fdstat_get(int32(fd), &stat)
	return uint32(stat.fdflags), errnoErr(errno)
}

// fd_fdstat_get_type is accessed from net
//go:linkname fd_fdstat_get_type

func fd_fdstat_get_type(fd int) (uint8, error) {
	var stat fdstat
	errno := fd_fdstat_get(int32(fd), &stat)
	return stat.filetype, errnoErr(errno)
}

type preopentype = uint8

const (
	preopentypeDir preopentype = iota
)

type prestatDir struct {
	_         structs.HostLayout
	prNameLen size
}

type prestat struct {
	_   structs.HostLayout
	typ preopentype
	dir prestatDir
}

type opendir struct {
	fd   int32
	name string
}

// List of preopen directories that were exposed by the runtime. The first one
// is assumed to the be root directory of the file system, and others are seen
// as mount points at sub paths of the root.
var preopens []opendir

// Current working directory. We maintain this as a string and resolve paths in
// the code because wasmtime does not allow relative path lookups outside of the
// scope of a directory; a previous approach we tried consisted in maintaining
// open a file descriptor to the current directory so we could perform relative
// path lookups from that location, but it resulted in breaking path resolution
// from the current directory to its parent.
var cwd string

func init() {
	ret := &initRet
	p2GetDirectories(unsafe.Pointer(ret))
	if ret.len > 0 {
		type tup struct {
			desc    int32
			namePtr uint32
			nameLen uint32
		}
		elems := unsafe.Slice((*tup)(unsafe.Pointer(uintptr(ret.ptr))), int(ret.len))
		defer runtime.CanonFree(ret.ptr, ret.len*12, 4)
		for i := range elems {
			name := string(unsafe.Slice((*byte)(unsafe.Pointer(uintptr(elems[i].namePtr))), int(elems[i].nameLen)))
			fd := p2AllocFD(elems[i].desc)
			preopens = append(preopens, opendir{fd: fd, name: name})
			runtime.CanonFree(elems[i].namePtr, elems[i].nameLen, 1)
		}
	}
	if cwd, _ = Getenv("PWD"); cwd != "" {
		cwd = joinPath("/", cwd)
	} else if len(preopens) > 0 {
		cwd = preopens[0].name
	}
}

// Provided by package runtime.
func now() (sec int64, nsec int32)

//go:nosplit
func appendCleanPath(buf []byte, path string, lookupParent bool) ([]byte, bool) {
	i := 0
	for i < len(path) {
		for i < len(path) && path[i] == '/' {
			i++
		}

		j := i
		for j < len(path) && path[j] != '/' {
			j++
		}

		s := path[i:j]
		i = j

		switch s {
		case "":
			continue
		case ".":
			continue
		case "..":
			if !lookupParent {
				k := len(buf)
				for k > 0 && buf[k-1] != '/' {
					k--
				}
				for k > 1 && buf[k-1] == '/' {
					k--
				}
				buf = buf[:k]
				if k == 0 {
					lookupParent = true
				} else {
					s = ""
					continue
				}
			}
		default:
			lookupParent = false
		}

		if len(buf) > 0 && buf[len(buf)-1] != '/' {
			buf = append(buf, '/')
		}
		buf = append(buf, s...)
	}
	return buf, lookupParent
}

// joinPath concatenates dir and file paths, producing a cleaned path where
// "." and ".." have been removed, unless dir is relative and the references
// to parent directories in file represented a location relative to a parent
// of dir.
//
// This function is used for path resolution of all wasi functions expecting
// a path argument; the returned string is heap allocated, which we may want
// to optimize in the future. Instead of returning a string, the function
// could append the result to an output buffer that the functions in this
// file can manage to have allocated on the stack (e.g. initializing to a
// fixed capacity). Since it will significantly increase code complexity,
// we prefer to optimize for readability and maintainability at this time.
func joinPath(dir, file string) string {
	buf := make([]byte, 0, len(dir)+len(file)+1)
	if isAbs(dir) {
		buf = append(buf, '/')
	}
	buf, lookupParent := appendCleanPath(buf, dir, false)
	buf, _ = appendCleanPath(buf, file, lookupParent)
	// The appendCleanPath function cleans the path so it does not inject
	// references to the current directory. If both the dir and file args
	// were ".", this results in the output buffer being empty so we handle
	// this condition here.
	if len(buf) == 0 {
		buf = append(buf, '.')
	}
	// If the file ended with a '/' we make sure that the output also ends
	// with a '/'. This is needed to ensure that programs have a mechanism
	// to represent dereferencing symbolic links pointing to directories.
	if buf[len(buf)-1] != '/' && isDir(file) {
		buf = append(buf, '/')
	}
	return unsafe.String(&buf[0], len(buf))
}

func isAbs(path string) bool {
	return stringslite.HasPrefix(path, "/")
}

func isDir(path string) bool {
	return stringslite.HasSuffix(path, "/")
}

// preparePath returns the preopen file descriptor of the directory to perform
// path resolution from, along with the pair of pointer and length for the
// relative expression of path from the directory.
//
// If the path argument is not absolute, it is first appended to the current
// working directory before resolution.
func preparePath(path string) (int32, *byte, size) {
	var dirFd = int32(-1)
	var dirName string

	dir := "/"
	if !isAbs(path) {
		dir = cwd
	}
	path = joinPath(dir, path)

	for _, p := range preopens {
		if len(p.name) > len(dirName) && stringslite.HasPrefix(path, p.name) {
			dirFd, dirName = p.fd, p.name
		}
	}

	path = path[len(dirName):]
	for isAbs(path) {
		path = path[1:]
	}
	if len(path) == 0 {
		path = "."
	}

	return dirFd, unsafe.StringData(path), size(len(path))
}

func Open(path string, openmode int, perm uint32) (int, error) {
	if path == "" {
		return -1, EINVAL
	}
	if path == "/dev/null" || path == "/dev/zero" {
		desc := int32(-3)
		if path == "/dev/zero" {
			desc = -4
		}
		fd := p2AllocFD(desc)
		return int(fd), nil
	}
	dirFd, pathPtr, pathLen := preparePath(path)
	fd, err := openat(dirFd, pathPtr, pathLen, openmode, perm)
	if err == nil {
	}
	return fd, err
}

func Openat(dirFd int, path string, openmode int, perm uint32) (int, error) {
	fd, err := openat(int32(dirFd), unsafe.StringData(path), size(len(path)), openmode, perm)
	if err == nil {
		if stringslite.Index(path, "hypot") >= 0 {
		}
	}
	return fd, err
}

func openat(dirFd int32, pathPtr *byte, pathLen size, openmode int, perm uint32) (int, error) {
	var oflags oflags
	if (openmode & O_CREATE) != 0 {
		oflags |= OFLAG_CREATE
	}
	if (openmode & O_TRUNC) != 0 {
		oflags |= OFLAG_TRUNC
	}
	if (openmode & O_EXCL) != 0 {
		oflags |= OFLAG_EXCL
	}

	var rights rights
	switch openmode & (O_RDONLY | O_WRONLY | O_RDWR) {
	case O_RDONLY:
		rights = fileRights & ^writeRights
	case O_WRONLY:
		rights = fileRights & ^readRights
	case O_RDWR:
		rights = fileRights
	}

	if (openmode & O_DIRECTORY) != 0 {
		if openmode&(O_WRONLY|O_RDWR) != 0 {
			return -1, EISDIR
		}
		oflags |= OFLAG_DIRECTORY
		rights &= dirRights | RIGHT_FD_READ
	}

	var fdflags fdflags
	if (openmode & O_APPEND) != 0 {
		fdflags |= FDFLAG_APPEND
	}
	if (openmode & O_SYNC) != 0 {
		fdflags |= FDFLAG_SYNC
	}

	var lflags lookupflags
	if openmode&O_NOFOLLOW == 0 {
		lflags = LOOKUP_SYMLINK_FOLLOW
	}

	var fd int32
	errno := path_open(
		dirFd,
		lflags,
		pathPtr,
		pathLen,
		oflags,
		rights,
		fileRights,
		fdflags,
		&fd,
	)
	if errno == EISDIR && oflags == 0 && fdflags == 0 && ((rights & writeRights) == 0) {
		// wasmtime and wasmedge will error if attempting to open a directory
		// because we are asking for too many rights. However, we cannot
		// determine ahead of time if the path we are about to open is a
		// directory, so instead we fallback to a second call to path_open with
		// a more limited set of rights.
		//
		// This approach is subject to a race if the file system is modified
		// concurrently, so we also inject OFLAG_DIRECTORY to ensure that we do
		// not accidentally open a file which is not a directory.
		errno = path_open(
			dirFd,
			LOOKUP_SYMLINK_FOLLOW,
			pathPtr,
			pathLen,
			oflags|OFLAG_DIRECTORY,
			rights&dirRights|RIGHT_FD_READ,
			fileRights,
			fdflags,
			&fd,
		)
	}
	return int(fd), errnoErr(errno)
}

func Close(fd int) error {
	errno := fd_close(int32(fd))
	return errnoErr(errno)
}

func CloseOnExec(fd int) {
	// nothing to do - no exec
}

func Mkdir(path string, perm uint32) error {
	if path == "" {
		return EINVAL
	}
	dirFd, pathPtr, pathLen := preparePath(path)
	errno := path_create_directory(dirFd, pathPtr, pathLen)
	return errnoErr(errno)
}

func ReadDir(fd int, buf []byte, cookie dircookie) (int, error) {
	var nwritten size
	errno := fd_readdir(int32(fd), &buf[0], size(len(buf)), cookie, &nwritten)
	return int(nwritten), errnoErr(errno)
}

type Stat_t struct {
	Dev      uint64
	Ino      uint64
	Filetype uint8
	Nlink    uint64
	Size     uint64
	Atime    uint64
	Mtime    uint64
	Ctime    uint64

	Mode int

	// Uid and Gid are always zero on wasip1 platforms
	Uid uint32
	Gid uint32
}

func Stat(path string, st *Stat_t) error {
	if path == "" {
		return EINVAL
	}
	dirFd, pathPtr, pathLen := preparePath(path)
	if dirFd < 0 {
		return ENOENT
	}
	errno := path_filestat_get(dirFd, LOOKUP_SYMLINK_FOLLOW, pathPtr, pathLen, unsafe.Pointer(st))
	setDefaultMode(st)
	return errnoErr(errno)
}

func Lstat(path string, st *Stat_t) error {
	if path == "" {
		return EINVAL
	}
	dirFd, pathPtr, pathLen := preparePath(path)
	if dirFd < 0 {
		return ENOENT
	}
	errno := path_filestat_get(dirFd, 0, pathPtr, pathLen, unsafe.Pointer(st))
	setDefaultMode(st)
	return errnoErr(errno)
}

func Fstat(fd int, st *Stat_t) error {
	errno := fd_filestat_get(int32(fd), unsafe.Pointer(st))
	setDefaultMode(st)
	return errnoErr(errno)
}

func setDefaultMode(st *Stat_t) {
	// WASI does not support unix-like permissions, but Go programs are likely
	// to expect the permission bits to not be zero so we set defaults to help
	// avoid breaking applications that are migrating to WASM.
	if st.Filetype == FILETYPE_DIRECTORY {
		st.Mode = 0700
	} else {
		st.Mode = 0600
	}
}

func Unlink(path string) error {
	if path == "" {
		return EINVAL
	}
	dirFd, pathPtr, pathLen := preparePath(path)
	errno := path_unlink_file(dirFd, pathPtr, pathLen)
	return errnoErr(errno)
}

func Rmdir(path string) error {
	if path == "" {
		return EINVAL
	}
	dirFd, pathPtr, pathLen := preparePath(path)
	errno := path_remove_directory(dirFd, pathPtr, pathLen)
	return errnoErr(errno)
}

func Chmod(path string, mode uint32) error {
	var stat Stat_t
	return Stat(path, &stat)
}

func Fchmod(fd int, mode uint32) error {
	var stat Stat_t
	return Fstat(fd, &stat)
}

func Chown(path string, uid, gid int) error {
	return ENOSYS
}

func Fchown(fd int, uid, gid int) error {
	return ENOSYS
}

func Lchown(path string, uid, gid int) error {
	return ENOSYS
}

func UtimesNano(path string, ts []Timespec) error {
	// UTIME_OMIT value must match internal/syscall/unix/at_wasip1.go
	const UTIME_OMIT = -0x2
	if path == "" {
		return EINVAL
	}
	dirFd, pathPtr, pathLen := preparePath(path)
	atime := TimespecToNsec(ts[0])
	mtime := TimespecToNsec(ts[1])
	if ts[0].Nsec == UTIME_OMIT || ts[1].Nsec == UTIME_OMIT {
		var st Stat_t
		if err := Stat(path, &st); err != nil {
			return err
		}
		if ts[0].Nsec == UTIME_OMIT {
			atime = int64(st.Atime)
		}
		if ts[1].Nsec == UTIME_OMIT {
			mtime = int64(st.Mtime)
		}
	}
	errno := path_filestat_set_times(
		dirFd,
		LOOKUP_SYMLINK_FOLLOW,
		pathPtr,
		pathLen,
		timestamp(atime),
		timestamp(mtime),
		FILESTAT_SET_ATIM|FILESTAT_SET_MTIM,
	)
	return errnoErr(errno)
}

func Rename(from, to string) error {
	if from == "" || to == "" {
		return EINVAL
	}
	oldDirFd, oldPathPtr, oldPathLen := preparePath(from)
	newDirFd, newPathPtr, newPathLen := preparePath(to)
	errno := path_rename(
		oldDirFd,
		oldPathPtr,
		oldPathLen,
		newDirFd,
		newPathPtr,
		newPathLen,
	)
	return errnoErr(errno)
}

func Truncate(path string, length int64) error {
	if path == "" {
		return EINVAL
	}
	fd, err := Open(path, O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer Close(fd)
	return Ftruncate(fd, length)
}

func Ftruncate(fd int, length int64) error {
	errno := fd_filestat_set_size(int32(fd), filesize(length))
	return errnoErr(errno)
}

const ImplementsGetwd = true

func Getwd() (string, error) {
	return cwd, nil
}

func Chdir(path string) error {
	if path == "" {
		return EINVAL
	}

	dir := "/"
	if !isAbs(path) {
		dir = cwd
	}
	path = joinPath(dir, path)

	var stat Stat_t
	dirFd, pathPtr, pathLen := preparePath(path)
	errno := path_filestat_get(dirFd, LOOKUP_SYMLINK_FOLLOW, pathPtr, pathLen, unsafe.Pointer(&stat))
	if errno != 0 {
		return errnoErr(errno)
	}
	if stat.Filetype != FILETYPE_DIRECTORY {
		return ENOTDIR
	}
	cwd = path
	return nil
}

func Readlink(path string, buf []byte) (n int, err error) {
	if path == "" {
		return 0, EINVAL
	}
	if len(buf) == 0 {
		return 0, nil
	}
	dirFd, pathPtr, pathLen := preparePath(path)
	var nwritten size
	errno := path_readlink(
		dirFd,
		pathPtr,
		pathLen,
		&buf[0],
		size(len(buf)),
		&nwritten,
	)
	// For some reason wasmtime returns ERANGE when the output buffer is
	// shorter than the symbolic link value. os.Readlink expects a nil
	// error and uses the fact that n is greater or equal to the buffer
	// length to assume that it needs to try again with a larger size.
	// This condition is handled in os.Readlink.
	return int(nwritten), errnoErr(errno)
}

func Link(path, link string) error {
	if path == "" || link == "" {
		return EINVAL
	}
	oldDirFd, oldPathPtr, oldPathLen := preparePath(path)
	newDirFd, newPathPtr, newPathLen := preparePath(link)
	errno := path_link(
		oldDirFd,
		0,
		oldPathPtr,
		oldPathLen,
		newDirFd,
		newPathPtr,
		newPathLen,
	)
	return errnoErr(errno)
}

func Symlink(path, link string) error {
	if path == "" || link == "" {
		return EINVAL
	}
	dirFd, pathPtr, pathlen := preparePath(link)
	errno := path_symlink(
		unsafe.StringData(path),
		size(len(path)),
		dirFd,
		pathPtr,
		pathlen,
	)
	return errnoErr(errno)
}

func Fsync(fd int) error {
	errno := fd_sync(int32(fd))
	return errnoErr(errno)
}

func makeIOVec(b []byte) *iovec {
	return &iovec{
		buf:    uintptr32(uintptr(unsafe.Pointer(unsafe.SliceData(b)))),
		bufLen: size(len(b)),
	}
}

func Read(fd int, b []byte) (int, error) {
	var nread size
	errno := fd_read(int32(fd), makeIOVec(b), 1, &nread)
	runtime.KeepAlive(b)
	return int(nread), errnoErr(errno)
}

func Write(fd int, b []byte) (int, error) {
	var nwritten size
	errno := fd_write(int32(fd), makeIOVec(b), 1, &nwritten)
	runtime.KeepAlive(b)
	return int(nwritten), errnoErr(errno)
}

func Pread(fd int, b []byte, offset int64) (int, error) {
	var nread size
	errno := fd_pread(int32(fd), makeIOVec(b), 1, filesize(offset), &nread)
	runtime.KeepAlive(b)
	return int(nread), errnoErr(errno)
}

func Pwrite(fd int, b []byte, offset int64) (int, error) {
	var nwritten size
	errno := fd_pwrite(int32(fd), makeIOVec(b), 1, filesize(offset), &nwritten)
	runtime.KeepAlive(b)
	return int(nwritten), errnoErr(errno)
}

func Seek(fd int, offset int64, whence int) (int64, error) {
	var newoffset filesize
	errno := fd_seek(int32(fd), filedelta(offset), uint32(whence), &newoffset)
	return int64(newoffset), errnoErr(errno)
}

func Dup(fd int) (int, error) {
	return 0, ENOSYS
}

func Dup2(fd, newfd int) error {
	return ENOSYS
}

func Pipe(fd []int) error {
	pp := &p2pipe{}
	r := p2AllocFD(-1)
	w := p2AllocFD(-1)
	p2Ent(r).pipe = pp
	p2Ent(w).pipe = pp
	p2Ent(w).pipeWrite = true
	fd[0] = int(r)
	fd[1] = int(w)
	return nil
}

func RandomGet(b []byte) error {
	// random_get in WASI preview1 takes a 32-bit length.
	// If b is larger than 32-bit, return EINVAL. Otherwise overflow occurs,
	// e.g. if b is exactly 2^32 byte long, no data will be written to b.
	if uint64(len(b)) > uint64(^size(0)) {
		return EINVAL
	}
	errno := random_get(unsafe.SliceData(b), size(len(b)))
	return errnoErr(errno)
}

// Exported for internal/syscall/unix overlay delegation.
func P2StatAt(fd int32, flags uint32, path *byte, pathLen size, buf unsafe.Pointer) Errno {
	return path_filestat_get(fd, lookupflags(flags), path, pathLen, buf)
}
func P2UnlinkAt(fd int32, path *byte, pathLen size) Errno {
	return path_unlink_file(fd, path, pathLen)
}
func P2RemoveDirAt(fd int32, path *byte, pathLen size) Errno {
	return path_remove_directory(fd, path, pathLen)
}
func P2ReadlinkAt(fd int32, path *byte, pathLen size, buf *byte, bufLen size, nwritten *size) Errno {
	return path_readlink(fd, path, pathLen, buf, bufLen, nwritten)
}
func P2MkdirAt(fd int32, path *byte, pathLen size) Errno {
	return path_create_directory(fd, path, pathLen)
}
func P2RenameAt(oldFd int32, oldPath *byte, oldPathLen size, newFd int32, newPath *byte, newPathLen size) Errno {
	return path_rename(oldFd, oldPath, oldPathLen, newFd, newPath, newPathLen)
}
func P2LinkAt(oldFd int32, oldFlags uint32, oldPath *byte, oldPathLen size, newFd int32, newPath *byte, newPathLen size) Errno {
	return path_link(oldFd, lookupflags(oldFlags), oldPath, oldPathLen, newFd, newPath, newPathLen)
}
func P2SymlinkAt(oldPath *byte, oldPathLen size, fd int32, newPath *byte, newPathLen size) Errno {
	return path_symlink(oldPath, oldPathLen, fd, newPath, newPathLen)
}
func P2SetTimesAt(fd int32, flags uint32, path *byte, pathLen size, atim uint64, mtim uint64, fstflags uint32) Errno {
	return path_filestat_set_times(fd, lookupflags(flags), path, pathLen, timestamp(atim), timestamp(mtim), fstflags)
}

func stringsliteCut(s string) (string, string, bool) {
	for i := 0; i < len(s); i++ {
		if s[i] == '=' {
			return s[:i], s[i+1:], true
		}
	}
	return s, "", false
}

type p2SpawnError string

func (e p2SpawnError) Error() string { return string(e) }
