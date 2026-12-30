//go:build !windows

package updater

import (
	"os"
	"syscall"
)

// execSelf atomically replaces the current process image with targetPath,
// preserving PID (critical for PID 1 inside Docker containers).
func execSelf(targetPath string) error {
	args := append([]string{targetPath}, os.Args[1:]...)
	return syscall.Exec(targetPath, args, os.Environ())
}
