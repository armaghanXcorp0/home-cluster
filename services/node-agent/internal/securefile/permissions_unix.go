//go:build !windows

package securefile

import (
	"errors"
	"os"
)

func CheckPrivateFile(info os.FileInfo) error {
	if info.Mode().Perm()&0o077 != 0 {
		return errors.New("private file permissions are too broad; expected owner-only access")
	}
	return nil
}
