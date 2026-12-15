// Copyright 2018 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build js || wasip1

package net

import (
	"context"
	"io"
	"os"
	"syscall"
	"time"
)

// Brokered dials replace the upstream fake network: SOCK_STREAM dials (the
// only supported egress) create a real syscall socket and Connect it,
// which the syscall overlay brokers to the host. fakeNetFD is never
// non-nil here, so netFD Read/Write/Close take the real poll.FD path.
// Listen and datagram sockets fail closed.

type fakeNetFD struct {
	fd *netFD
}

func (ffd *fakeNetFD) Read(p []byte) (n int, err error) {
	return 0, io.EOF
}

func (ffd *fakeNetFD) Write(p []byte) (nn int, err error) {
	return 0, os.NewSyscallError("write", syscall.ENOTSUP)
}

func (ffd *fakeNetFD) Close() error {
	return nil
}

func (ffd *fakeNetFD) accept(laddr Addr) (*netFD, error) {
	return nil, os.NewSyscallError("accept", syscall.EACCES)
}

func (ffd *fakeNetFD) SetDeadline(t time.Time) error {
	return os.ErrNoDeadline
}

func (ffd *fakeNetFD) SetReadDeadline(t time.Time) error {
	return os.ErrNoDeadline
}

func (ffd *fakeNetFD) SetWriteDeadline(t time.Time) error {
	return os.ErrNoDeadline
}

func (ffd *fakeNetFD) closeRead() error {
	return os.NewSyscallError("closeRead", syscall.ENOTSUP)
}

func (ffd *fakeNetFD) closeWrite() error {
	return os.NewSyscallError("closeWrite", syscall.ENOTSUP)
}

func (ffd *fakeNetFD) setReadBuffer(bytes int) error {
	return nil
}

func (ffd *fakeNetFD) setWriteBuffer(bytes int) error {
	return os.NewSyscallError("setWriteBuffer", syscall.ENOTSUP)
}

func (ffd *fakeNetFD) setLinger(sec int) error {
	return os.NewSyscallError("setLinger", syscall.ENOTSUP)
}

func sysSocket(family, sotype, proto int) (int, error) {
	return syscall.Socket(family, sotype, proto)
}

// socket returns a connected streaming fd for dials. laddr is advisory
// (the host broker always dials from an ephemeral port).
func socket(ctx context.Context, net string, family, sotype, proto int, ipv6only bool, laddr, raddr sockaddr, ctrlCtxFn func(context.Context, string, string, syscall.RawConn) error) (*netFD, error) {
	if raddr == nil {
		return listenSocket(net, family, sotype, proto, laddr, ctrlCtxFn)
	}
	if sotype != syscall.SOCK_STREAM {
		return nil, os.NewSyscallError("socket", syscall.EPROTONOSUPPORT)
	}
	if ctrlCtxFn != nil {
		return nil, os.NewSyscallError("socket", syscall.ENOTSUP)
	}
	if err := validateResolvedAddr(net, family, raddr); err != nil {
		return nil, err
	}
	sysfd, err := syscall.Socket(family, sotype, proto)
	if err != nil {
		return nil, os.NewSyscallError("socket", err)
	}
	// Connect before poll init: Connect registers the fd's streams with
	// the runtime netpoller, which Init consults for pollability.
	sa, err := raddr.sockaddr(family)
	if err != nil {
		syscall.Close(sysfd)
		return nil, err
	}
	if err := syscall.Connect(sysfd, sa); err != nil {
		syscall.Close(sysfd)
		return nil, os.NewSyscallError("connect", err)
	}
	fd := newFD(net, sysfd)
	// laddr may be a typed-nil *TCPAddr/*UDPAddr; keep newFD's default
	// empty address in that case (selfConnect dereferences laddr).
	switch la := laddr.(type) {
	case nil:
	case *TCPAddr:
		if la != nil {
			fd.laddr = la
		}
	case *UDPAddr:
		if la != nil {
			fd.laddr = la
		}
	default:
		fd.laddr = laddr
	}
	fd.raddr = raddr
	if err := fd.init(); err != nil {
		fd.Close()
		return nil, err
	}
	fd.isConnected = true
	return fd, nil
}

func validateResolvedAddr(net string, family int, sa sockaddr) error {
	switch net {
	case "tcp", "tcp4", "tcp6":
		ta, ok := sa.(*TCPAddr)
		if !ok {
			return &AddrError{Err: "non-TCP address for " + net + " network", Addr: sa.String()}
		}
		if family == syscall.AF_INET && ta.IP.To4() == nil {
			return &AddrError{Err: "non-IPv4 address", Addr: ta.IP.String()}
		}
		if family == syscall.AF_INET6 && ta.IP.To16() == nil {
			return &AddrError{Err: "non-IPv6 address", Addr: ta.IP.String()}
		}
		if ta.Port <= 0 || ta.Port >= 1<<16 {
			return &AddrError{Err: "port out of range", Addr: ta.String()}
		}
		return nil
	default:
		return &AddrError{Err: syscall.EAFNOSUPPORT.Error(), Addr: sa.String()}
	}
}

func (ffd *fakeNetFD) readFrom(p []byte) (n int, sa syscall.Sockaddr, err error) {
	return 0, nil, os.NewSyscallError("recvfrom", syscall.EPROTONOSUPPORT)
}

func (ffd *fakeNetFD) readFromInet4(p []byte, sa *syscall.SockaddrInet4) (n int, err error) {
	return 0, os.NewSyscallError("recvfrom", syscall.EPROTONOSUPPORT)
}

func (ffd *fakeNetFD) readFromInet6(p []byte, sa *syscall.SockaddrInet6) (n int, err error) {
	return 0, os.NewSyscallError("recvfrom", syscall.EPROTONOSUPPORT)
}

func (ffd *fakeNetFD) readMsg(p []byte, oob []byte, flags int) (n, oobn, retflags int, sa syscall.Sockaddr, err error) {
	return 0, 0, 0, nil, os.NewSyscallError("recvmsg", syscall.EPROTONOSUPPORT)
}

func (ffd *fakeNetFD) readMsgInet4(p []byte, oob []byte, flags int, sa *syscall.SockaddrInet4) (n, oobn, retflags int, err error) {
	return 0, 0, 0, os.NewSyscallError("recvmsg", syscall.EPROTONOSUPPORT)
}

func (ffd *fakeNetFD) readMsgInet6(p []byte, oob []byte, flags int, sa *syscall.SockaddrInet6) (n, oobn, retflags int, err error) {
	return 0, 0, 0, os.NewSyscallError("recvmsg", syscall.EPROTONOSUPPORT)
}

func (ffd *fakeNetFD) writeMsg(p []byte, oob []byte, sa syscall.Sockaddr) (n int, oobn int, err error) {
	return 0, 0, os.NewSyscallError("sendmsg", syscall.EPROTONOSUPPORT)
}

func (ffd *fakeNetFD) writeMsgInet4(p []byte, oob []byte, sa4 *syscall.SockaddrInet4) (n int, oobn int, err error) {
	return 0, 0, os.NewSyscallError("sendmsg", syscall.EPROTONOSUPPORT)
}

func (ffd *fakeNetFD) writeMsgInet6(p []byte, oob []byte, sa6 *syscall.SockaddrInet6) (n int, oobn int, err error) {
	return 0, 0, os.NewSyscallError("sendmsg", syscall.EPROTONOSUPPORT)
}

func (ffd *fakeNetFD) writeTo(p []byte, sa syscall.Sockaddr) (n int, err error) {
	return 0, os.NewSyscallError("sendto", syscall.EPROTONOSUPPORT)
}

func (ffd *fakeNetFD) writeToInet4(p []byte, sa *syscall.SockaddrInet4) (n int, err error) {
	return 0, os.NewSyscallError("sendto", syscall.EPROTONOSUPPORT)
}

func (ffd *fakeNetFD) writeToInet6(p []byte, sa *syscall.SockaddrInet6) (n int, err error) {
	return 0, os.NewSyscallError("sendto", syscall.EPROTONOSUPPORT)
}

func (ffd *fakeNetFD) dup() (f *os.File, err error) {
	return nil, os.NewSyscallError("dup", syscall.ENOSYS)
}

// listenSocket creates a brokered listening fd: host binds per grant,
// guest accepts. Backlog is clamped by the host accept queue.
func listenSocket(net string, family, sotype, proto int, laddr sockaddr, ctrlCtxFn func(context.Context, string, string, syscall.RawConn) error) (*netFD, error) {
	if sotype != syscall.SOCK_STREAM {
		return nil, os.NewSyscallError("socket", syscall.EPROTONOSUPPORT)
	}
	if ctrlCtxFn != nil {
		return nil, os.NewSyscallError("socket", syscall.ENOTSUP)
	}
	sysfd, err := syscall.Socket(family, sotype, proto)
	if err != nil {
		return nil, os.NewSyscallError("socket", err)
	}
	sa, err := laddr.sockaddr(family)
	if err != nil {
		syscall.Close(sysfd)
		return nil, err
	}
	if err := syscall.Bind(sysfd, sa); err != nil {
		syscall.Close(sysfd)
		return nil, os.NewSyscallError("bind", err)
	}
	if err := syscall.Listen(sysfd, 128); err != nil {
		syscall.Close(sysfd)
		return nil, os.NewSyscallError("listen", err)
	}
	fd := newFD(net, sysfd)
	if laddr != nil {
		fd.laddr = laddr
	}
	if err := fd.init(); err != nil {
		fd.Close()
		return nil, err
	}
	return fd, nil
}
