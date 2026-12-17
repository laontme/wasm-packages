// Copyright 2026 The Emmux Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build wasip2

package syscall

import (
	"errors"
	"runtime"
	"unsafe"
)

// Emmux overlay: emmux:ssh/agent signing oracle. Private keys live
// only in the host vault; guests ask the host to sign challenges
// and to verify/record host keys. Result encoding follows the
// component canonical ABI for result<T, string>: discriminant at
// offset 0, (ptr, len) pair at offset 4.

var p2SSHSignRet [2]uint64
var p2SSHPublicKeyRet [2]uint64
var p2SSHVerifyHostRet [2]uint64

//go:wasmimport emmux:ssh/agent@0.1.0 sign
func p2SSHSign(keyPtr *byte, keyLen uint32, hashPtr *byte, hashLen uint32, dataPtr *byte, dataLen uint32, ret unsafe.Pointer)

//go:wasmimport emmux:ssh/agent@0.1.0 public-key
func p2SSHPublicKey(keyPtr *byte, keyLen uint32, ret unsafe.Pointer)

//go:wasmimport emmux:ssh/agent@0.1.0 verify-host
func p2SSHVerifyHost(hostPtr *byte, hostLen uint32, keyPtr *byte, keyLen uint32, ret unsafe.Pointer)

func sshAgentString(s string) (*byte, uint32) {
	if s == "" {
		var z byte
		return &z, 0
	}
	return unsafe.StringData(s), uint32(len(s))
}

// sshAgentResult decodes a result<list<u8>|string, string> ret area.
// Returns payload bytes and error string ("" on success).
func sshAgentResult(ret []byte) ([]byte, string) {
	isErr := ret[0] != 0
	ptr := p2U32(ret, 4)
	length := int(p2U32(ret, 8))
	if length == 0 {
		if isErr {
			return nil, "emmux:ssh/agent: empty error"
		}
		return nil, ""
	}
	b := unsafe.Slice((*byte)(unsafe.Pointer(uintptr(ptr))), length)
	out := append([]byte(nil), b...)
	runtime.CanonFree(ptr, uint32(length), 1)
	if isErr {
		return nil, string(out)
	}
	return out, ""
}

// SSHSign asks the host signing oracle to sign data with the named
// vault key. hash is one of "none", "sha1", "sha256", "sha512".
// The returned bytes are the SSH signature blob (as carried in
// ssh.Signature.Blob), ready to wrap with the algorithm format.
func SSHSign(keyID, hash string, data []byte) ([]byte, error) {
	kp, kl := sshAgentString(keyID)
	hp, hl := sshAgentString(hash)
	var dp *byte
	if len(data) > 0 {
		dp = unsafe.SliceData(data)
	}
	ret := unsafe.Slice((*byte)(unsafe.Pointer(&p2SSHSignRet[0])), 16)
	p2SSHSign(kp, kl, hp, hl, dp, uint32(len(data)), unsafe.Pointer(&ret[0]))
	out, errStr := sshAgentResult(ret)
	if errStr != "" {
		return nil, errors.New(errStr)
	}
	return out, nil
}

// SSHPublicKey returns the authorized_keys line for a vault key.
func SSHPublicKey(keyID string) (string, error) {
	kp, kl := sshAgentString(keyID)
	ret := unsafe.Slice((*byte)(unsafe.Pointer(&p2SSHPublicKeyRet[0])), 16)
	p2SSHPublicKey(kp, kl, unsafe.Pointer(&ret[0]))
	out, errStr := sshAgentResult(ret)
	if errStr != "" {
		return "", errors.New(errStr)
	}
	return string(out), nil
}

// SSHVerifyHost asks the host to verify a host key against its
// known-hosts set (recording new keys). Returns "ok", "recorded",
// or an error describing the mismatch.
func SSHVerifyHost(hostPort, keyLine string) (string, error) {
	hp, hl := sshAgentString(hostPort)
	kp, kl := sshAgentString(keyLine)
	ret := unsafe.Slice((*byte)(unsafe.Pointer(&p2SSHVerifyHostRet[0])), 16)
	p2SSHVerifyHost(hp, hl, kp, kl, unsafe.Pointer(&ret[0]))
	out, errStr := sshAgentResult(ret)
	if errStr != "" {
		return "", errors.New(errStr)
	}
	return string(out), nil
}
