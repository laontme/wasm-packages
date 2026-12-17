// Copyright 2023 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build wasm

package os

import (
	"errors"
	"path"
	"strings"
)

// Emmux overlay (replaces stock executable_wasm.go, which always
// errors): wasm guests run under a host proc registry (emmux:proc)
// and can re-exec themselves by path, so report the real guest
// executable path derived from argv[0] like executable_path.go does
// on Unix. This is what lets cmds that locate themselves (notably
// the telemetry upload sidecar) work inside the sandbox instead of
// failing with "Executable not implemented for wasip2".
func executable() (string, error) {
	if len(Args) == 0 || Args[0] == "" {
		return "", errors.New("executable: no argv[0]")
	}
	p := Args[0]
	if path.IsAbs(p) {
		return p, nil
	}
	if strings.Contains(p, "/") {
		cwd, err := Getwd()
		if err != nil {
			return "", err
		}
		return path.Join(cwd, p), nil
	}
	// Bare command name: search PATH like the Unix implementation.
	// (path/filepath cannot be used here: it imports os.)
	for _, dir := range strings.Split(Getenv("PATH"), ":") {
		if dir == "" {
			dir = "."
		}
		candidate := path.Join(dir, p)
		if !path.IsAbs(candidate) {
			cwd, err := Getwd()
			if err != nil {
				return "", err
			}
			candidate = path.Join(cwd, candidate)
		}
		if d, err := Stat(candidate); err == nil && !d.IsDir() && d.Mode()&0111 != 0 {
			return candidate, nil
		}
	}
	// Prefer an explicit placeholder in $GOROOT/bin (the host proc
	// registry resolves spawns by basename, and exec.LookPath
	// needs a real file to accept an absolute path). Guest env
	// does not set GOROOT (cmd/go derives it), and the toolchain
	// mount lives at /goroot in the sandbox, so try both.
	for _, goroot := range []string{Getenv("GOROOT"), "/goroot"} {
		if goroot == "" {
			continue
		}
		// Existence only: guest Stat mode bits do not carry exec
		// permissions for mount files, and the host proc registry
		// resolves the spawn by basename regardless.
		candidate := path.Join(goroot, "bin", p)
		if d, err := Stat(candidate); err == nil && !d.IsDir() {
			return candidate, nil
		}
	}
	// Bare names are also resolvable by the host proc registry
	// (emmux:proc) at exec time — many sandbox commands (go,
	// coreutils, ...) exist only there, not as files. Exec will
	// LookPath-resolve it; returning the bare name is the honest
	// answer for virtual commands.
	return p, nil
}
