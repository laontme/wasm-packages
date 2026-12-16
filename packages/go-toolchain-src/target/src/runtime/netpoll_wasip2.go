//go:build wasip2

package runtime

import (
	"unsafe"
)

// WASI P2 network poller over wasi:io/poll. Socket fds (registered by the
// syscall overlay) subscribe their input/output streams; netpoll blocks
// in the host poll call only when every goroutine is parked, mirroring
// epoll. Non-socket fds stay blocking.

type npSub struct {
	pd     *pollDesc
	mode   int32 // 'r' or 'w'
	handle int32 // pollable handle
}

var (
	npPds   []*pollDesc
	npSubs  []npSub
	npMtx   mutex
	npList  [512]int32
	npReady [512]npSub
	npRet   [4]uint64
)

type npListRet struct {
	ptr uint32
	len uint32
}

//go:noescape
//go:wasmimport wasi:io/streams@0.2.9 [method]input-stream.subscribe
func npSubscribeInput(handle int32) int32

//go:noescape
//go:wasmimport wasi:io/streams@0.2.9 [method]output-stream.subscribe
func npSubscribeOutput(handle int32) int32

//go:noescape
//go:wasmimport wasi:sockets/tcp@0.2.0 [method]tcp-socket.subscribe
func npSubscribeTCP(sock int32) int32

//go:noescape
//go:wasmimport wasi:io/poll@0.2.9 poll
func npPoll(list *int32, listLen uint32, ret unsafe.Pointer)

//go:noescape
//go:wasmimport wasi:clocks/monotonic-clock@0.2.9 subscribe-duration
func npSubscribeDuration(duration uint64) int32

//go:noescape
//go:wasmimport wasi:io/poll@0.2.9 [resource-drop]pollable
func npPollableDrop(handle int32)

// Stream registry populated by the syscall overlay at Connect time
// (syscall linknames to NetpollRegisterStreams below).
type npStreams struct {
	in, out int32
	poll    int32 // listener subscribe pollable; -1 when unset
}

var npStreamMap = map[uintptr]npStreams{}

// NetpollRegisterStreams records a socket fd's stream handles.
// Called from the syscall overlay via linkname.
//
//go:linkname NetpollRegisterStreams
func NetpollRegisterStreams(fd uintptr, in, out int32) {
	lock(&npMtx)
	e := npStreamMap[fd]
	e.in, e.out = in, out
	if _, ok := npStreamMap[fd]; !ok {
		e.poll = -1
	}
	npStreamMap[fd] = e
	unlock(&npMtx)
}

// NetpollRegisterListener records a listener fd's tcp-socket handle
// (the poll field) for per-arm subscribe.
//
//go:linkname NetpollRegisterListener
func NetpollRegisterListener(fd uintptr, poll int32) {
	lock(&npMtx)
	e, ok := npStreamMap[fd]
	if !ok {
		e = npStreams{in: -1, out: -1}
	}
	e.poll = poll
	npStreamMap[fd] = e
	unlock(&npMtx)
}

//go:linkname NetpollUnregisterStreams
func NetpollUnregisterStreams(fd uintptr) {
	// e.poll for listeners holds the tcp-socket handle, NOT a
	// pollable (per-arm subscriptions are separate handles dropped
	// on disarm). Dropping it here traps the guest with
	// "unknown handle for pollable" on every listener close.
	lock(&npMtx)
	delete(npStreamMap, fd)
	unlock(&npMtx)
}

func npSocketStreams(fd uintptr) (in int32, out int32, poll int32, ok bool) {
	lock(&npMtx)
	s, ok := npStreamMap[fd]
	unlock(&npMtx)
	return s.in, s.out, s.poll, ok
}

func netpollinit() {}

func netpollIsPollDescriptor(fd uintptr) bool {
	_, _, _, ok := npSocketStreams(fd)
	return ok
}

func netpollopen(fd uintptr, pd *pollDesc) int32 {
	if !netpollIsPollDescriptor(fd) {
		return -1
	}
	lock(&npMtx)
	npPds = append(npPds, pd)
	unlock(&npMtx)
	return 0
}

func netpollarm(pd *pollDesc, mode int) {
	in, out, pollH, ok := npSocketStreams(pd.fd)
	if !ok {
		return
	}
	lock(&npMtx)
	for _, s := range npSubs {
		if s.pd == pd && s.mode == int32(mode) {
			unlock(&npMtx)
			return
		}
	}
	if len(npSubs) >= len(npList)-1 {
		unlock(&npMtx)
		throw("netpoll: too many subscriptions")
	}
	unlock(&npMtx)
	var handle int32
	if mode == 'r' && in < 0 && pollH >= 0 {
		// Listener fd: pollH holds the tcp-socket handle; subscribe
		// fresh per arm (pollables are dropped on disarm).
		handle = npSubscribeTCP(pollH)
	} else if mode == 'r' {
		if in < 0 {
			return
		}
		handle = npSubscribeInput(in)
	} else {
		if out < 0 {
			return
		}
		handle = npSubscribeOutput(out)
	}
	lock(&npMtx)
	npSubs = append(npSubs, npSub{pd: pd, mode: int32(mode), handle: handle})
	unlock(&npMtx)
}

func npDisarmLocked(pd *pollDesc, mode int32) {
	// Manual shift (no growslice): this runs from netpoll (sysmon
	// context) where allocation/write barriers are prohibited.
	for i := 0; i < len(npSubs); {
		s := npSubs[i]
		if s.pd == pd && (mode == 0 || mode == 'r'+'w' || s.mode == mode) {
			for j := i; j < len(npSubs)-1; j++ {
				npSubs[j] = npSubs[j+1]
			}
			npSubs = npSubs[:len(npSubs)-1]
			npPollableDrop(s.handle)
			continue
		}
		i++
	}
}

func netpolldisarm(pd *pollDesc, mode int32) {
	lock(&npMtx)
	npDisarmLocked(pd, mode)
	unlock(&npMtx)
}

func netpollclose(fd uintptr) int32 {
	lock(&npMtx)
	for i := 0; i < len(npPds); i++ {
		if npPds[i].fd == fd {
			npDisarmLocked(npPds[i], 'r'|'w')
			for j := i; j < len(npPds)-1; j++ {
				npPds[j] = npPds[j+1]
			}
			npPds = npPds[:len(npPds)-1]
			break
		}
	}
	unlock(&npMtx)
	return 0
}

func netpollBreak() {}

func netpoll(delay int64) (gList, int32) {
	lock(&npMtx)
	if len(npSubs) == 0 {
		unlock(&npMtx)
		if delay > 0 {
			usleep(uint32(delay / 1e3))
		}
		return gList{}, 0
	}
	n := len(npSubs)
	for i, s := range npSubs {
		npList[i] = s.handle
	}
	timerIdx := -1
	var timerHandle int32 = -1
	if delay >= 0 {
		timerHandle = npSubscribeDuration(uint64(delay))
		timerIdx = n
		npList[n] = timerHandle
		n++
	}
	ret := (*npListRet)(unsafe.Pointer(&npRet[0]))
	npPoll(&npList[0], uint32(n), unsafe.Pointer(ret))
	readyPtr, readyLen := ret.ptr, ret.len
	readyCount := 0
	if readyLen > 0 {
		src := unsafe.Slice((*int32)(unsafe.Pointer(uintptr(readyPtr))), int(readyLen))
		for _, idx := range src {
			if int(idx) == timerIdx || int(idx) >= len(npSubs) || readyCount >= len(npReady) {
				continue
			}
			npReady[readyCount] = npSubs[idx]
			readyCount++
		}
		canonFreeOne(readyPtr, readyLen*4)
	}
	if timerHandle >= 0 {
		npPollableDrop(timerHandle)
	}
	var toRun gList
	delta := int32(0)
	for _, s := range npReady[:readyCount] {
		npDisarmLocked(s.pd, s.mode)
		s.pd.setEventErr(false, 0)
		delta += netpollready(&toRun, s.pd, s.mode)
	}
	unlock(&npMtx)
	return toRun, delta
}
