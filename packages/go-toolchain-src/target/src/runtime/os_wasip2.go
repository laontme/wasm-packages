//go:build wasip2

package runtime

import (
	"unsafe"
)

// C1 spike overlay: replace wasi_snapshot_preview1 imports with canonical
// ABI P2 imports (wasi:*@0.2.9 as in wago-wasi). Hand-written lift/lower:
// list returns via retptr {ptr,len}; result returns via retptr {tag,...}.

type uintptr32 = uint32
type size = uint32
type errno = uint32
type filesize = uint64
type timestamp = uint64
type clockid = uint32

const (
	clockRealtime  clockid = 0
	clockMonotonic clockid = 1
)

type iovec struct {
	buf    uintptr32
	bufLen size
}

type listRet struct {
	ptr uintptr32
	len uint32
}

type resultRet struct {
	tag     uint32
	payload uint64
}

type wallDateTime struct {
	sec  uint64
	nsec uint32
	_    uint32
}

// canonical_abi_realloc/free: bump arena with size-class free lists.
var canonArena [64 << 20]byte
var canonOff uint32
var canonFreeList [21][512]uint32
var canonFreeCount [21]int

func canonClass(size uint32) (int, uint32) {
	class := uint32(8)
	idx := 3
	for class < size && idx < 20 {
		class *= 2
		idx++
	}
	return idx, class
}

//go:wasmexport canonical_abi_realloc
func canonRealloc(oldPtr, oldSize, align, newSize uint32) uint32 {
	if align == 0 {
		align = 1
	}
	if oldPtr != 0 && newSize <= oldSize {
		return oldPtr
	}
	if newSize == 0 {
		newSize = 1
	}
	idx, class := canonClass(newSize)
	var ptr uint32
	if canonFreeCount[idx] > 0 {
		canonFreeCount[idx]--
		ptr = canonFreeList[idx][canonFreeCount[idx]]
	} else {
		a := align
		if a < 8 {
			a = 8
		}
		off := (canonOff + a - 1) &^ (a - 1)
		if off+class > uint32(len(canonArena)) {
			throw("canonical_abi_realloc arena exhausted")
		}
		ptr = uintptr32(uintptr(unsafe.Pointer(&canonArena[off])))
		canonOff = off + class
	}
	if oldPtr != 0 {
		n := oldSize
		if newSize < n {
			n = newSize
		}
		src := unsafe.Slice((*byte)(unsafe.Pointer(uintptr(oldPtr))), int(n))
		copy(unsafe.Slice((*byte)(unsafe.Pointer(uintptr(ptr))), int(n)), src)
		canonFreeOne(oldPtr, oldSize)
	}
	return ptr
}

func canonFreeOne(ptr, size uint32) {
	if ptr == 0 || size == 0 {
		return
	}
	idx, _ := canonClass(size)
	if canonFreeCount[idx] < len(canonFreeList[idx]) {
		canonFreeList[idx][canonFreeCount[idx]] = ptr
		canonFreeCount[idx]++
	}
}

//go:wasmexport canonical_abi_free
func canonFree(ptr, size, align uint32) { canonFreeOne(ptr, size) }

// CanonFree releases a canonical ABI buffer (used by the syscall overlay).
func CanonFree(ptr, size, align uint32) { canonFreeOne(ptr, size) }

//go:noescape
//go:wasmimport wasi:clocks/monotonic-clock@0.2.9 now
func monoNow() int64

//go:noescape
//go:wasmimport wasi:clocks/wall-clock@0.2.9 now
func wallNow(ret unsafe.Pointer)

//go:noescape
//go:wasmimport wasi:random/random@0.2.9 get-random-bytes
func getRandom(n uint64, ret unsafe.Pointer)

//go:noescape
//go:wasmimport wasi:cli/environment@0.2.9 get-arguments
func getArguments(ret unsafe.Pointer)

//go:noescape
//go:wasmimport wasi:cli/environment@0.2.9 get-environment
func getEnvironment(ret unsafe.Pointer)

//go:noescape
//go:wasmimport wasi:cli/stdout@0.2.9 get-stdout
func getStdout() int32

//go:noescape
//go:wasmimport wasi:cli/stderr@0.2.9 get-stderr
func getStderr() int32

//go:noescape
//go:wasmimport wasi:io/streams@0.2.9 [method]output-stream.check-write
func streamCheckWrite(handle int32, ret unsafe.Pointer)

//go:noescape
//go:wasmimport wasi:io/streams@0.2.9 [method]output-stream.write
func streamWrite(handle int32, ptr *byte, n uint32, ret unsafe.Pointer)

//go:noescape
//go:wasmimport wasi:io/streams@0.2.9 [method]output-stream.blocking-flush
func streamFlush(handle int32, ret unsafe.Pointer)

//go:noescape
//go:wasmimport wasi:cli/exit@0.2.9 exit
func cliExit(code uint32)

func exit(code int32) {
	tag := uint32(0)
	if code != 0 {
		tag = 1
	}
	cliExit(tag)
	throw("unreachable after cli exit")
}

var stdoutHandle int32 = -1
var stderrHandle int32 = -1

// Canonical ABI return buffers must not live on the Go stack: host
// lowering re-enters cabi_realloc, which can grow and move that stack.
var write1Ret resultRet
var readRandomRet listRet
var goenvsArgsRet listRet
var goenvsEnvRet listRet
var walltimeRet wallDateTime

func write1(fd uintptr, p unsafe.Pointer, n int32) int32 {
	var h int32
	if fd == 2 {
		if stderrHandle < 0 {
			stderrHandle = getStderr()
		}
		h = stderrHandle
	} else {
		if stdoutHandle < 0 {
			stdoutHandle = getStdout()
		}
		h = stdoutHandle
	}
	ret := &write1Ret
	off := int32(0)
	for off < n {
		streamCheckWrite(h, unsafe.Pointer(ret))
		if ret.tag != 0 {
			throw("stream check-write failed")
		}
		permit := ret.payload
		if permit == 0 {
			throw("stream check-write permit zero")
		}
		chunk := n - off
		if uint64(chunk) > permit {
			chunk = int32(permit)
		}
		streamWrite(h, (*byte)(unsafe.Pointer(uintptr(p)+uintptr(off))), uint32(chunk), unsafe.Pointer(ret))
		if ret.tag != 0 {
			throw("stream write failed")
		}
		off += chunk
	}
	streamFlush(h, unsafe.Pointer(ret))
	if ret.tag != 0 {
		throw("stream flush failed")
	}
	return n
}

// usleep: spike busy-wait on monotonic clock (proper impl: subscribe-instant + poll).
func usleep(usec uint32) {
	deadline := nanotime1() + int64(usec)*1e3
	for nanotime1() < deadline {
	}
}

func readRandom(r []byte) int {
	if len(r) == 0 {
		return 0
	}
	ret := &readRandomRet
	getRandom(uint64(len(r)), unsafe.Pointer(ret))
	if ret.len != uint32(len(r)) {
		return 0
	}
	src := unsafe.Slice((*byte)(unsafe.Pointer(uintptr(ret.ptr))), int(ret.len))
	copy(r, src)
	canonFree(ret.ptr, ret.len, 1)
	return len(r)
}

func goenvs() {
	aret := &goenvsArgsRet
	getArguments(unsafe.Pointer(aret))
	argslice = make([]string, aret.len)
	if aret.len > 0 {
		elems := unsafe.Slice((*listRet)(unsafe.Pointer(uintptr(aret.ptr))), int(aret.len))
		for i := range argslice {
			b := unsafe.Slice((*byte)(unsafe.Pointer(uintptr(elems[i].ptr))), int(elems[i].len))
			argslice[i] = string(b)
			canonFree(elems[i].ptr, elems[i].len, 1)
		}
		canonFree(aret.ptr, aret.len*8, 4)
	}
	eret := &goenvsEnvRet
	getEnvironment(unsafe.Pointer(eret))
	envs = make([]string, eret.len)
	if eret.len > 0 {
		type kv struct{ kp, kl, vp, vl uint32 }
		elems := unsafe.Slice((*kv)(unsafe.Pointer(uintptr(eret.ptr))), int(eret.len))
		for i := range envs {
			k := unsafe.Slice((*byte)(unsafe.Pointer(uintptr(elems[i].kp))), int(elems[i].kl))
			v := unsafe.Slice((*byte)(unsafe.Pointer(uintptr(elems[i].vp))), int(elems[i].vl))
			envs[i] = string(k) + "=" + string(v)
			canonFree(elems[i].kp, elems[i].kl, 1)
			canonFree(elems[i].vp, elems[i].vl, 1)
		}
		canonFree(eret.ptr, eret.len*16, 4)
	}
}

func walltime() (sec int64, nsec int32) { return walltime1() }

func walltime1() (sec int64, nsec int32) {
	dt := &walltimeRet
	wallNow(unsafe.Pointer(dt))
	return int64(dt.sec), int32(dt.nsec)
}

func nanotime1() int64 { return monoNow() }

//go:nowritebarrierrec
//go:nosplit
func libpreinit() {}

//go:nowritebarrierrec
//go:nosplit
func newosproc0(stacksize uintptr, fn unsafe.Pointer) {
	throw("bad newosproc0")
}

// wasi:cli/run entry for GOOS=wasip2 programs: runtime init already ran
// via _initialize (fixup start); run user main and return success.
// Programs must not also define this export (drop old zz wrappers).
//
//go:wasmexport wasi:cli/run@0.2.0#run
func wasip2Run() uint32 {
	main_main()
	return 0
}
