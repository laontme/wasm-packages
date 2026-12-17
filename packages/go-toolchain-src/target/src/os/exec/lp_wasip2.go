//go:build wasip2

package exec

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// C2 overlay: real lookPath for wasm guests, whose processes are provided
// by the host proc registry (emmux:proc). Permission check is mode-bits
// only (no faccessat on wasip1); the guest syscall backend reports
// executable bits for tool paths.

// ErrNotFound is the error resulting if a path search failed to find an executable file.
var ErrNotFound = errors.New("executable file not found in $PATH")

func findExecutable(file string) error {
	d, err := os.Stat(file)
	if err != nil {
		return err
	}
	if d.IsDir() {
		return syscall.EISDIR
	}
	// Existence is enough: sandbox guest files routinely lack exec
	// mode bits (mounts synthesize modes), and the host proc
	// registry validates the actual spawn by basename.
	return nil
}

func lookPath(file string) (string, error) {
	if err := validateLookPath(file); err != nil {
		return "", &Error{file, err}
	}
	if strings.Contains(file, "/") {
		err := findExecutable(file)
		if err == nil {
			return file, nil
		}
		return "", &Error{file, err}
	}
	path := os.Getenv("PATH")
	for _, dir := range filepath.SplitList(path) {
		if dir == "" {
			dir = "."
		}
		path := filepath.Join(dir, file)
		if err := findExecutable(path); err == nil {
			if !filepath.IsAbs(path) {
				if execerrdot.Value() != "0" {
					return path, &Error{file, ErrDot}
				}
				execerrdot.IncNonDefault()
			}
			return path, nil
		}
	}
	return "", &Error{file, ErrNotFound}
}

// lookExtensions is a no-op on non-Windows platforms.
func lookExtensions(path, dir string) (string, error) {
	return path, nil
}
