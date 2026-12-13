//go:build !windows

package securefile

import (
	"errors"
	"os"
)

func CheckPrivateFile(_ string, info os.FileInfo) error {
	if info == nil || !info.Mode().IsRegular() {
		return errors.New("private file path is not a regular file")
	}
	if info.Mode().Perm()&0o077 != 0 {
		return errors.New("private file permissions are too broad; expected owner-only access")
	}
	return nil
}

func CheckPrivateDirectory(_ string, info os.FileInfo) error {
	if info == nil || !info.IsDir() {
		return errors.New("private configuration path is not a directory")
	}
	if info.Mode().Perm()&0o077 != 0 {
		return errors.New("private directory permissions are too broad; expected owner-only access")
	}
	return nil
}
