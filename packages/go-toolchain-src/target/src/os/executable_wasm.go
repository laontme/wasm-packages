// Copyright 2023 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build wasm

package os

import (
	"errors"
	"path/filepath"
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
	if len(args) == 0 || args[0] == "" {
		return "", errors.New("executable: no argv[0]")
	}
	p := args[0]
	if filepath.IsAbs(p) {
		return p, nil
	}
	if strings.Contains(p, "/") {
		cwd, err := Getwd()
		if err != nil {
			return "", err
		}
		return filepath.Join(cwd, p), nil
	}
	// Bare command name: search PATH like the Unix implementation.
	for _, dir := range filepath.SplitList(Getenv("PATH")) {
		if dir == "" {
			dir = "."
		}
		candidate := filepath.Join(dir, p)
		if !filepath.IsAbs(candidate) {
			cwd, err := Getwd()
			if err != nil {
				return "", err
			}
			candidate = filepath.Join(cwd, candidate)
		}
		if d, err := Stat(candidate); err == nil && !d.IsDir() && d.Mode()&0111 != 0 {
			return candidate, nil
		}
	}
	return "", errors.New("executable: " + p + " not found in PATH")
}
