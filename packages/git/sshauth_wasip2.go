//go:build wasip2

package main

import (
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"syscall"

	"golang.org/x/crypto/ssh"
)

// hostSigner is an ssh.Signer backed by the emmux:ssh/agent host
// oracle: the private key stays in the host vault; the guest only
// ever sees signatures and the public key.
type hostSigner struct {
	keyID  string
	once   sync.Once
	pub    ssh.PublicKey
	pubErr error
}

func (s *hostSigner) loadPub() (ssh.PublicKey, error) {
	s.once.Do(func() {
		line, err := syscall.SSHPublicKey(s.keyID)
		if err != nil {
			s.pubErr = err
			return
		}
		pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
		s.pub = pub
		s.pubErr = err
	})
	return s.pub, s.pubErr
}

func (s *hostSigner) PublicKey() ssh.PublicKey {
	pub, _ := s.loadPub()
	return pub
}

func (s *hostSigner) Algorithms() []string {
	pub, err := s.loadPub()
	if err != nil || pub == nil {
		return nil
	}
	switch pub.Type() {
	case "ssh-ed25519", "sk-ssh-ed25519@openssh.com":
		return []string{"ssh-ed25519"}
	case "ssh-rsa":
		return []string{"rsa-sha2-256", "rsa-sha2-512", "ssh-rsa"}
	default:
		return []string{pub.Type()}
	}
}

func hashForAlgo(algo string) (string, error) {
	switch algo {
	case "ssh-ed25519":
		return "none", nil
	case "rsa-sha2-256", "ecdsa-sha2-nistp256":
		return "sha256", nil
	case "rsa-sha2-512", "ecdsa-sha2-nistp521":
		return "sha512", nil
	case "ecdsa-sha2-nistp384":
		return "sha384", nil
	case "ssh-rsa":
		return "sha1", nil
	}
	return "", fmt.Errorf("ssh: unsupported signing algorithm %q", algo)
}

func (s *hostSigner) Sign(rnd io.Reader, data []byte) (*ssh.Signature, error) {
	return s.SignWithAlgorithm(rnd, data, "")
}

func (s *hostSigner) SignWithAlgorithm(_ io.Reader, data []byte, algorithm string) (*ssh.Signature, error) {
	pub, err := s.loadPub()
	if err != nil {
		return nil, err
	}
	if algorithm == "" {
		algorithm = pub.Type()
		if pub.Type() == "ssh-rsa" {
			algorithm = "rsa-sha2-256"
		}
	}
	hashName, err := hashForAlgo(algorithm)
	if err != nil {
		return nil, err
	}
	blob, err := syscall.SSHSign(s.keyID, hashName, data)
	if err != nil {
		return nil, err
	}
	return &ssh.Signature{Format: algorithm, Blob: blob}, nil
}

func hostKeyCallback() ssh.HostKeyCallback {
	return func(hostname string, _ net.Addr, key ssh.PublicKey) error {
		line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
		res, err := syscall.SSHVerifyHost(hostname, line)
		if err != nil {
			return err
		}
		if res == "recorded" {
			fmt.Fprintf(os.Stderr, "Warning: Permanently added '%s' to the list of known hosts.\n", hostname)
		}
		return nil
	}
}
