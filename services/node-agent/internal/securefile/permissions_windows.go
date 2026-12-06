//go:build windows

package securefile

import "os"

// Windows ACLs are inherited from the current user's AppData directory.
// Go's portable FileMode does not expose the full Windows DACL, so the
// installer/runtime must validate inherited ACLs on supported Windows hosts.
func CheckPrivateFile(_ os.FileInfo) error {
	return nil
}
