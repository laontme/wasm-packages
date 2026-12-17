//go:build !wasip2

package main

import (
	"fmt"
	"io"
	"net"
	"sync"

	"golang.org/x/crypto/ssh"
)

// Non-wasip2 builds (host development) have no signing oracle.
type hostSigner struct {
	keyID  string
	once   sync.Once
	pub    ssh.PublicKey
	pubErr error
}

func (s *hostSigner) loadPub() (ssh.PublicKey, error) {
	s.once.Do(func() { s.pubErr = fmt.Errorf("emmux:ssh/agent unavailable on this platform") })
	return s.pub, s.pubErr
}
func (s *hostSigner) PublicKey() ssh.PublicKey { pub, _ := s.loadPub(); return pub }
func (s *hostSigner) Algorithms() []string     { return nil }
func (s *hostSigner) Sign(_ io.Reader, _ []byte) (*ssh.Signature, error) {
	return nil, fmt.Errorf("emmux:ssh/agent unavailable on this platform")
}
func (s *hostSigner) SignWithAlgorithm(_ io.Reader, _ []byte, _ string) (*ssh.Signature, error) {
	return nil, fmt.Errorf("emmux:ssh/agent unavailable on this platform")
}

func hostKeyCallback() ssh.HostKeyCallback {
	return func(string, net.Addr, ssh.PublicKey) error {
		return fmt.Errorf("emmux:ssh/agent unavailable on this platform")
	}
}
