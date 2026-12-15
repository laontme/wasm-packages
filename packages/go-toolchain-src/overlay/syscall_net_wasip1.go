// Copyright 2023 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build wasip1

package syscall

import (
	"runtime"
	"unsafe"
)

const (
	SHUT_RD   = 0x1
	SHUT_WR   = 0x2
	SHUT_RDWR = SHUT_RD | SHUT_WR
)

type sdflags = uint32

// Brokered egress: sockets are host-mediated wasi:sockets TCP resources.
// The host decides every connect/resolve against the operator grant; this
// layer only ferries handles and maps WASI error-codes to errnos. Listen
// and UDP are out of scope and fail with EACCES/EPROTONOSUPPORT.
//
// Canonical ABI return buffers live in package-level globals: the host
// re-enters cabi_realloc while lowering results, which can move the
// guest stack.

// err payload offsets in result ret buffers (canonical ABI alignment):
//   result<own<T>, error-code>: handle/err at 4
//   result<_, error-code>:      err at 1
//   result<option<ip-address>, error-code>: option disc at 2, variant disc at 4
var (
	p2SockCreateRet      [4]uint64
	p2SockStartRet       [4]uint64
	p2SockFinishRet      [4]uint64
	p2SockResolveRet     [4]uint64
	p2SockResolveNextRet [8]uint64
	p2SockReadRet        [4]uint64
)

//go:noescape
//go:wasmimport wasi:sockets/instance-network@0.2.0 instance-network
func p2InstanceNetwork() int32

//go:noescape
//go:wasmimport wasi:sockets/tcp-create-socket@0.2.0 create-tcp-socket
func p2CreateTCPSocket(family uint32, ret unsafe.Pointer)

//go:noescape
//go:wasmimport wasi:sockets/tcp@0.2.0 [method]tcp-socket.start-connect
func p2TCPStartConnect(sock int32, network int32, disc uint32, port uint32, x0, x1, x2, x3, x4, x5, x6, x7, x8, x9 uint32, ret unsafe.Pointer)

//go:noescape
//go:wasmimport wasi:sockets/tcp@0.2.0 [method]tcp-socket.finish-connect
func p2TCPFinishConnect(sock int32, ret unsafe.Pointer)

//go:noescape
//go:wasmimport wasi:sockets/tcp@0.2.0 [method]tcp-socket.shutdown
func p2TCPShutdown(sock int32, how uint32, ret unsafe.Pointer)

//go:noescape
//go:wasmimport wasi:sockets/tcp@0.2.0 [resource-drop]tcp-socket
func p2TCPDrop(handle int32)

//go:noescape
//go:wasmimport wasi:sockets/network@0.2.0 [resource-drop]network
func p2NetworkDrop(handle int32)

//go:noescape
//go:wasmimport wasi:sockets/ip-name-lookup@0.2.0 resolve-addresses
func p2ResolveAddresses(network int32, name *byte, nameLen uint32, ret unsafe.Pointer)

//go:noescape
//go:wasmimport wasi:sockets/ip-name-lookup@0.2.0 [method]resolve-address-stream.resolve-next-address
func p2ResolveNext(stream int32, ret unsafe.Pointer)

//go:noescape
//go:wasmimport wasi:sockets/ip-name-lookup@0.2.0 [resource-drop]resolve-address-stream
func p2ResolveStreamDrop(handle int32)

//go:noescape
//go:wasmimport wasi:sockets/tcp@0.2.0 [method]tcp-socket.start-bind
func p2TCPStartBind(sock int32, network int32, disc uint32, port uint32, x0, x1, x2, x3, x4, x5, x6, x7, x8, x9 uint32, ret unsafe.Pointer)

//go:noescape
//go:wasmimport wasi:sockets/tcp@0.2.0 [method]tcp-socket.finish-bind
func p2TCPFinishBind(sock int32, ret unsafe.Pointer)

//go:noescape
//go:wasmimport wasi:sockets/tcp@0.2.0 [method]tcp-socket.start-listen
func p2TCPStartListen(sock int32, backlog uint64, ret unsafe.Pointer)

//go:noescape
//go:wasmimport wasi:sockets/tcp@0.2.0 [method]tcp-socket.finish-listen
func p2TCPFinishListen(sock int32, ret unsafe.Pointer)

//go:noescape
//go:wasmimport wasi:sockets/tcp@0.2.0 [method]tcp-socket.accept
func p2TCPAccept(sock int32, ret unsafe.Pointer)

//go:noescape
//go:wasmimport wasi:io/streams@0.2.9 [resource-drop]input-stream
func p2InputStreamDrop(handle int32)

//go:noescape
//go:wasmimport wasi:io/streams@0.2.9 [resource-drop]output-stream
func p2OutputStreamDrop(handle int32)

var p2NetworkHandle int32 = -1

func p2Net() int32 {
	if p2NetworkHandle < 0 {
		p2NetworkHandle = p2InstanceNetwork()
	}
	return p2NetworkHandle
}

// p2SockErrno maps wasi:sockets error-code values to errnos. The guest
// stdlib branches on these (e.g. ECONNREFUSED vs EACCES retry behavior).
func p2SockErrno(code uint32) Errno {
	switch code {
	case 1: // access-denied
		return EACCES
	case 2: // not-supported
		return EPROTONOSUPPORT
	case 3, 9: // invalid-argument, invalid-state
		return EINVAL
	case 5: // timeout
		return ETIMEDOUT
	case 7, 8, 19: // not-in-progress, would-block, temporary-resolver-failure
		return EAGAIN
	case 12: // address-in-use
		return EADDRINUSE
	case 13, 18: // remote-unreachable, name-unresolvable
		return EHOSTUNREACH
	case 14: // connection-refused
		return ECONNREFUSED
	case 15, 16: // connection-reset, connection-aborted
		return ECONNRESET
	case 20: // permanent-resolver-failure
		return ENOENT
	default:
		return EIO
	}
}

func p2SockResultErrno(ret []byte, errOff int) Errno {
	if ret[0] == 0 {
		return 0
	}
	return p2SockErrno(uint32(ret[errOff]))
}

func Socket(family, sotype, proto int) (fd int, err error) {
	if sotype != SOCK_STREAM {
		return 0, EPROTONOSUPPORT
	}
	var fam uint32
	if family == AF_INET6 {
		fam = 1
	}
	ret := unsafe.Slice((*byte)(unsafe.Pointer(&p2SockCreateRet[0])), 32)
	p2CreateTCPSocket(fam, unsafe.Pointer(&ret[0]))
	if e := p2SockResultErrno(ret, 4); e != 0 {
		return 0, e
	}
	handle := int32(p2U32(ret, 4))
	fd32 := p2NextFD
	p2NextFD++
	p2SetEnt(fd32, &p2fdEnt{desc: -2, dirStream: -1, sockTCP: handle, sockIn: -1, sockOut: -1})
	return int(fd32), nil
}

func encodeSockaddr(sa Sockaddr) (disc, port uint32, x [10]uint32, err error) {
	switch sa := sa.(type) {
	case *SockaddrInet4:
		port = uint32(sa.Port)
		for i := 0; i < 4; i++ {
			x[i] = uint32(sa.Addr[i])
		}
		return 0, port, x, nil
	case *SockaddrInet6:
		port = uint32(sa.Port)
		x[0] = 0 // flow-info
		for i := 0; i < 8; i++ {
			x[1+i] = uint32(sa.Addr[2*i])<<8 | uint32(sa.Addr[2*i+1])
		}
		x[9] = sa.ZoneId
		return 1, port, x, nil
	default:
		return 0, 0, x, EINVAL
	}
}

func Connect(fd int, sa Sockaddr) error {
	ent := p2Ent(int32(fd))
	if ent == nil || ent.sockTCP < 0 {
		return EBADF
	}
	disc, port, x, err := encodeSockaddr(sa)
	if err != nil {
		return err
	}
	ret := unsafe.Slice((*byte)(unsafe.Pointer(&p2SockStartRet[0])), 32)
	p2TCPStartConnect(ent.sockTCP, p2Net(), disc, port, x[0], x[1], x[2], x[3], x[4], x[5], x[6], x[7], x[8], x[9], unsafe.Pointer(&ret[0]))
	if e := p2SockResultErrno(ret, 1); e != 0 {
		return e
	}
	fret := unsafe.Slice((*byte)(unsafe.Pointer(&p2SockFinishRet[0])), 32)
	p2TCPFinishConnect(ent.sockTCP, unsafe.Pointer(&fret[0]))
	if e := p2SockResultErrno(fret, 4); e != 0 {
		return e
	}
	ent.sockIn = int32(p2U32(fret, 4))
	ent.sockOut = int32(p2U32(fret, 8))
	netpollRegisterStreams(uintptr(fd), ent.sockIn, ent.sockOut)
	return nil
}

//go:noescape
//go:linkname netpollRegisterStreams runtime.NetpollRegisterStreams
func netpollRegisterStreams(fd uintptr, in, out int32)

//go:noescape
//go:linkname netpollUnregisterStreams runtime.NetpollUnregisterStreams
func netpollUnregisterStreams(fd uintptr)

//go:noescape
//go:linkname netpollRegisterListener runtime.NetpollRegisterListener
func netpollRegisterListener(fd uintptr, poll int32)

func Bind(fd int, sa Sockaddr) error {
	ent := p2Ent(int32(fd))
	if ent == nil || ent.sockTCP < 0 {
		return EBADF
	}
	disc, port, x, err := encodeSockaddr(sa)
	if err != nil {
		return err
	}
	ret := unsafe.Slice((*byte)(unsafe.Pointer(&p2SockStartRet[0])), 32)
	p2TCPStartBind(ent.sockTCP, p2Net(), disc, port, x[0], x[1], x[2], x[3], x[4], x[5], x[6], x[7], x[8], x[9], unsafe.Pointer(&ret[0]))
	if e := p2SockResultErrno(ret, 1); e != 0 {
		return e
	}
	p2TCPFinishBind(ent.sockTCP, unsafe.Pointer(&ret[0]))
	if e := p2SockResultErrno(ret, 1); e != 0 {
		return e
	}
	return nil
}

func StopIO(fd int) error {
	return nil
}

func Listen(fd int, backlog int) error {
	ent := p2Ent(int32(fd))
	if ent == nil || ent.sockTCP < 0 {
		return EBADF
	}
	if backlog < 0 {
		backlog = 0
	}
	ret := unsafe.Slice((*byte)(unsafe.Pointer(&p2SockStartRet[0])), 32)
	p2TCPStartListen(ent.sockTCP, uint64(backlog), unsafe.Pointer(&ret[0]))
	if e := p2SockResultErrno(ret, 1); e != 0 {
		return e
	}
	p2TCPFinishListen(ent.sockTCP, unsafe.Pointer(&ret[0]))
	if e := p2SockResultErrno(ret, 1); e != 0 {
		return e
	}
	// Register listener with the runtime netpoller (socket handle;
	// the poller subscribes per arm).
	netpollRegisterListener(uintptr(fd), ent.sockTCP)
	return nil
}

func Accept(fd int) (int, Sockaddr, error) {
	ent := p2Ent(int32(fd))
	if ent == nil || ent.sockTCP < 0 {
		return 0, nil, EBADF
	}
	ret := unsafe.Slice((*byte)(unsafe.Pointer(&p2SockFinishRet[0])), 48)
	p2TCPAccept(ent.sockTCP, unsafe.Pointer(&ret[0]))
	if ret[0] != 0 && ret[4] == 16 {
		// Listener closed (kill switch / shutdown). ENOTCONN is
		// non-temporary and not poll-retried, so http.Serve exits.
		return 0, nil, ENOTCONN
	}
	if e := p2SockResultErrno(ret, 4); e != 0 {
		return 0, nil, e
	}
	accSock := int32(p2U32(ret, 4))
	inH := int32(p2U32(ret, 8))
	outH := int32(p2U32(ret, 12))
	nfd := p2NextFD
	p2NextFD++
	p2SetEnt(nfd, &p2fdEnt{desc: -2, dirStream: -1, sockTCP: accSock, sockIn: inH, sockOut: outH})
	netpollRegisterStreams(uintptr(nfd), inH, outH)
	// wasip1 netFD.accept discards the sockaddr; return nil remote.
	return int(nfd), nil, nil
}

func Recvfrom(fd int, p []byte, flags int) (n int, from Sockaddr, err error) {
	return 0, nil, EPROTONOSUPPORT
}

func Sendto(fd int, p []byte, flags int, to Sockaddr) error {
	return EPROTONOSUPPORT
}

func Recvmsg(fd int, p, oob []byte, flags int) (n, oobn, recvflags int, from Sockaddr, err error) {
	return 0, 0, 0, nil, EPROTONOSUPPORT
}

func SendmsgN(fd int, p, oob []byte, to Sockaddr, flags int) (n int, err error) {
	return 0, EPROTONOSUPPORT
}

func GetsockoptInt(fd, level, opt int) (value int, err error) {
	return 0, nil
}

func SetsockoptInt(fd, level, opt int, value int) error {
	return nil
}

// Deadlines are no-ops: reads/writes block in the host stream. Documented
// MVP limitation (no guest netpoller yet).
func SetReadDeadline(fd int, t int64) error {
	return nil
}

func SetWriteDeadline(fd int, t int64) error {
	return nil
}

func Shutdown(fd int, how int) error {
	ent := p2Ent(int32(fd))
	if ent == nil || ent.sockTCP < 0 {
		return EBADF
	}
	var t uint32
	switch sdflags(how) {
	case SHUT_RD:
		t = 0
	case SHUT_WR:
		t = 1
	default:
		t = 2
	}
	ret := unsafe.Slice((*byte)(unsafe.Pointer(&p2SockStartRet[0])), 32)
	p2TCPShutdown(ent.sockTCP, t, unsafe.Pointer(&ret[0]))
	if e := p2SockResultErrno(ret, 1); e != 0 {
		return e
	}
	return nil
}

// HostLookupIP resolves host through the host broker (wasi ip-name-lookup).
// The host applies the operator grant and its own resolver; the guest never
// emits DNS packets. Returned strings are textual IPs, v4 or v6.
func HostLookupIP(host string) ([]string, error) {
	name := []byte(host)
	ret := unsafe.Slice((*byte)(unsafe.Pointer(&p2SockResolveRet[0])), 32)
	p2ResolveAddresses(p2Net(), &name[0], uint32(len(name)), unsafe.Pointer(&ret[0]))
	if e := p2SockResultErrno(ret, 4); e != 0 {
		return nil, e
	}
	stream := int32(p2U32(ret, 4))
	defer p2ResolveStreamDrop(stream)
	var out []string
	for {
		rret := unsafe.Slice((*byte)(unsafe.Pointer(&p2SockResolveNextRet[0])), 64)
		p2ResolveNext(stream, unsafe.Pointer(&rret[0]))
		if e := p2SockResultErrno(rret, 2); e != 0 {
			return nil, e
		}
		if rret[2] == 0 { // option none: done
			break
		}
		switch rret[4] { // variant disc
		case 0: // ipv4 tuple<u8x4> at 6 (variant payload aligned to max case align)
			out = append(out, formatIPv4(rret[6], rret[7], rret[8], rret[9]))
		case 1: // ipv6 tuple<u16x8> at 6
			var b [16]byte
			for i := 0; i < 8; i++ {
				w := uint16(rret[6+2*i]) | uint16(rret[7+2*i])<<8
				b[2*i] = byte(w >> 8)
				b[2*i+1] = byte(w)
			}
			out = append(out, formatIPv6(b))
		default:
			return nil, EIO
		}
	}
	return out, nil
}

func formatIPv4(a, b, c, d byte) string {
	return itoa(int(a)) + "." + itoa(int(b)) + "." + itoa(int(c)) + "." + itoa(int(d))
}

func formatIPv6(b [16]byte) string {
	s := ""
	for i := 0; i < 8; i++ {
		if i > 0 {
			s += ":"
		}
		w := int(b[2*i])<<8 | int(b[2*i+1])
		s += formatHex(w)
	}
	return s
}

func formatHex(v int) string {
	if v == 0 {
		return "0"
	}
	const digits = "0123456789abcdef"
	var buf [4]byte
	pos := len(buf)
	for v > 0 {
		pos--
		buf[pos] = digits[v&0xf]
		v >>= 4
	}
	return string(buf[pos:])
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	var buf [4]byte
	pos := len(buf)
	for v > 0 {
		pos--
		buf[pos] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[pos:])
}

// p2SockReadInto reads from a socket input stream into iovs (fd_read path).
func p2SockReadInto(handle int32, iovs *iovec, iovsLen size, nread *size) Errno {
	var total uint32
	for i := size(0); i < iovsLen; i++ {
		total += unsafe.Slice(iovs, int(iovsLen))[i].bufLen
	}
	ret := unsafe.Slice((*byte)(unsafe.Pointer(&p2SockReadRet[0])), 32)
	p2StreamRead(handle, uint64(total), unsafe.Pointer(&ret[0]))
	if ret[0] != 0 { // stream-error: closed
		*nread = 0
		return 0
	}
	srcPtr, srcLen := p2U32(ret, 4), int(p2U32(ret, 8))
	if srcLen == 0 {
		// Host would-block: poll.FD requires EAGAIN here to arm+park.
		return EAGAIN
	}
	src := unsafe.Slice((*byte)(unsafe.Pointer(uintptr(srcPtr))), srcLen)
	srcCopy := append([]byte(nil), src...)
	runtime.CanonFree(srcPtr, uint32(srcLen), 1)
	pos := 0
	for i := size(0); i < iovsLen && pos < len(srcCopy); i++ {
		v := &unsafe.Slice(iovs, int(iovsLen))[i]
		pos += copy(unsafe.Slice((*byte)(unsafe.Pointer(uintptr(v.buf))), int(v.bufLen)), srcCopy[pos:])
	}
	*nread = size(len(srcCopy))
	return 0
}

// p2SockWriteFrom writes iovs to a socket output stream (fd_write path),
// following the stdout check-write/write/flush permit loop.
func p2SockWriteFrom(handle int32, iovs *iovec, iovsLen size, nwritten *size) Errno {
	var total size
	for i := size(0); i < iovsLen; i++ {
		v := (*iovec)(unsafe.Pointer(uintptr(unsafe.Pointer(iovs)) + uintptr(i)*unsafe.Sizeof(iovec{})))
		if v.bufLen == 0 {
			continue
		}
		off := size(0)
		for off < v.bufLen {
			ret := &fdWriteRet
			p2StreamCheckWrite(handle, unsafe.Pointer(ret))
			if ret.tag != 0 || ret.payload == 0 {
				return EIO
			}
			chunk := v.bufLen - off
			if uint64(chunk) > ret.payload {
				chunk = size(ret.payload)
			}
			p2StreamWrite(handle, (*byte)(unsafe.Pointer(uintptr(v.buf)+uintptr(off))), chunk, unsafe.Pointer(ret))
			if ret.tag != 0 {
				return EIO
			}
			off += chunk
		}
		total += v.bufLen
	}
	ret := &fdWriteRet
	p2StreamFlush(handle, unsafe.Pointer(ret))
	if ret.tag != 0 {
		return EIO
	}
	*nwritten = total
	return 0
}
