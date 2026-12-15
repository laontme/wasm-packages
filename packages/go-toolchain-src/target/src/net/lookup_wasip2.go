// Copyright 2011 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build wasip2

package net

import (
	"context"
	"internal/bytealg"
	"strings"
	"sync"
	"syscall"
)

// Brokered DNS: resolution goes through the host (wasi ip-name-lookup via
// syscall.HostLookupIP), which applies the operator grant and the host
// resolver. The guest never emits DNS packets. Only IP lookup is
// implemented; other record types fail as not-found.

// readProtocolsOnce loads contents of /etc/protocols into protocols map
// for quick access.
var readProtocolsOnce = sync.OnceFunc(func() {
	file, err := open("/etc/protocols")
	if err != nil {
		return
	}
	defer file.close()

	for line, ok := file.readLine(); ok; line, ok = file.readLine() {
		// tcp    6   TCP    # transmission control protocol
		if i := bytealg.IndexByteString(line, '#'); i >= 0 {
			line = line[0:i]
		}
		f := getFields(line)
		if len(f) < 2 {
			continue
		}
		if proto, _, ok := dtoi(f[1]); ok {
			if _, ok := protocols[f[0]]; !ok {
				protocols[f[0]] = proto
			}
			for _, alias := range f[2:] {
				if _, ok := protocols[alias]; !ok {
					protocols[alias] = proto
				}
			}
		}
	}
})

// lookupProtocol looks up IP protocol name in /etc/protocols and
// returns correspondent protocol number.
func lookupProtocol(_ context.Context, name string) (int, error) {
	readProtocolsOnce()
	return lookupProtocolMap(name)
}

func (r *Resolver) lookupHost(ctx context.Context, host string) (addrs []string, err error) {
	ips, err := r.lookupIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	for _, ip := range ips {
		addrs = append(addrs, ip.String())
	}
	return addrs, nil
}

func (r *Resolver) lookupIP(ctx context.Context, network, host string) (addrs []IPAddr, err error) {
	if ipb, ok := parseIP(host); ok {
		return []IPAddr{{IP: IP(ipb[:])}}, nil
	}
	// Loopback names resolve locally (RFC 6761): no broker/DNS round
	// trip, and listen on "localhost" must not depend on egress grants.
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		loop := func(s string) IPAddr {
			b, _ := parseIP(s)
			return IPAddr{IP: IP(b[:])}
		}
		switch network {
		case "ip4":
			return []IPAddr{loop("127.0.0.1")}, nil
		case "ip6":
			return []IPAddr{loop("::1")}, nil
		default:
			return []IPAddr{loop("127.0.0.1"), loop("::1")}, nil
		}
	}
	strs, err := syscall.HostLookupIP(host)
	if err != nil {
		return nil, brokerDNSError(host, err)
	}
	for _, s := range strs {
		ipb, ok := parseIP(s)
		if !ok {
			continue
		}
		ip := IP(ipb[:])
		if network == "ip4" && ip.To4() == nil {
			continue
		}
		if network == "ip6" && ip.To4() != nil {
			continue
		}
		addrs = append(addrs, IPAddr{IP: ip})
	}
	if len(addrs) == 0 {
		return nil, &DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	return addrs, nil
}

func brokerDNSError(host string, err error) error {
	derr := &DNSError{Name: host}
	if errno, ok := err.(syscall.Errno); ok {
		switch errno {
		case syscall.EACCES:
			derr.Err = "access denied"
		case syscall.EAGAIN, syscall.ETIMEDOUT:
			derr.Err = err.Error()
			derr.IsTemporary = true
			derr.IsTimeout = true
		case syscall.EHOSTUNREACH, syscall.ENOENT:
			derr.Err = "no such host"
			derr.IsNotFound = true
		default:
			derr.Err = err.Error()
		}
	} else {
		derr.Err = err.Error()
	}
	return derr
}

func (r *Resolver) lookupPort(ctx context.Context, network, service string) (int, error) {
	return goLookupPort(network, service)
}

func unsupported(name string) error {
	return &DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

func (r *Resolver) lookupCNAME(ctx context.Context, name string) (string, error) {
	return "", unsupported(name)
}

func (r *Resolver) lookupSRV(ctx context.Context, service, proto, name string) (string, []*SRV, error) {
	return "", nil, unsupported(name)
}

func (r *Resolver) lookupMX(ctx context.Context, name string) ([]*MX, error) {
	return nil, unsupported(name)
}

func (r *Resolver) lookupNS(ctx context.Context, name string) ([]*NS, error) {
	return nil, unsupported(name)
}

func (r *Resolver) lookupTXT(ctx context.Context, name string) ([]string, error) {
	return nil, unsupported(name)
}

func (r *Resolver) lookupAddr(ctx context.Context, addr string) ([]string, error) {
	return nil, unsupported(addr)
}
