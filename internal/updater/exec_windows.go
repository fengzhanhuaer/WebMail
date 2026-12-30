//go:build windows

package updater

import "errors"

func execSelf(targetPath string) error {
	return errors.New("in-place exec is not supported on Windows")
}
