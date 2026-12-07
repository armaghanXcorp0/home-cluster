//go:build windows

package securefile

import (
	"errors"
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

var errUntrustedWindowsACL = errors.New("private file access is not restricted to the current user and trusted Windows system principals")

// CheckPrivateFile verifies both the file type and its Windows security descriptor.
// Windows FileMode permissions are not sufficient to inspect an NTFS DACL.
func CheckPrivateFile(path string, info os.FileInfo) error {
	if info == nil || !info.Mode().IsRegular() {
		return errors.New("private file path is not a regular file")
	}
	return checkWindowsSecurityDescriptor(path)
}

// CheckPrivateDirectory verifies that the HomeCluster configuration directory
// is owned by the current user and does not grant access to broad user groups.
func CheckPrivateDirectory(path string, info os.FileInfo) error {
	if info == nil || !info.IsDir() {
		return errors.New("private configuration path is not a directory")
	}
	return checkWindowsSecurityDescriptor(path)
}

func checkWindowsSecurityDescriptor(path string) error {
	descriptor, err := windows.GetNamedSecurityInfo(
		path,
		windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION,
	)
	if err != nil {
		return fmt.Errorf("read Windows security descriptor: %w", err)
	}
	if descriptor == nil {
		return errors.New("Windows did not return a security descriptor for the private path")
	}

	currentUser, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return fmt.Errorf("resolve current Windows user: %w", err)
	}
	if currentUser == nil || currentUser.User.Sid == nil {
		return errors.New("Windows did not return the current user's SID")
	}

	systemSID, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		return fmt.Errorf("resolve Windows Local System SID: %w", err)
	}
	administratorsSID, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return fmt.Errorf("resolve Windows Administrators SID: %w", err)
	}

	owner, _, err := descriptor.Owner()
	if err != nil {
		return fmt.Errorf("read Windows security descriptor owner: %w", err)
	}
	if owner == nil ||
		(!owner.Equals(currentUser.User.Sid) &&
			!owner.Equals(systemSID) &&
			!owner.Equals(administratorsSID)) {
		return errors.New("private HomeCluster data must be owned by the current user or a trusted Windows system principal")
	}

	dacl, _, err := descriptor.DACL()
	if err != nil {
		return fmt.Errorf("read Windows discretionary access control list: %w", err)
	}
	// A nil DACL grants unrestricted access on Windows. Fail closed if it
	// is absent or null rather than assuming inherited permissions are safe.
	if dacl == nil {
		return errors.New("private HomeCluster data has a missing or unrestricted Windows DACL")
	}

	for index := uint32(0); index < uint32(dacl.AceCount); index++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, index, &ace); err != nil {
			return fmt.Errorf("read Windows DACL entry %d: %w", index, err)
		}
		if ace == nil {
			return fmt.Errorf("Windows DACL entry %d is empty", index)
		}
		// INHERIT_ONLY entries do not grant access to this object. Any ACE
		// inherited by the actual token/key file is checked again there.
		if ace.Header.AceFlags&windows.INHERIT_ONLY_ACE != 0 {
			continue
		}

		switch ace.Header.AceType {
		case windows.ACCESS_DENIED_ACE_TYPE:
			// Deny entries do not grant additional access.
			continue
		case windows.ACCESS_ALLOWED_ACE_TYPE:
			// Standard ACCESS_ALLOWED_ACE stores its SID immediately after
			// the 4-byte header and 4-byte access mask. A valid SID requires
			// at least 12 bytes (SID header plus one sub-authority).
			sidOffset := unsafe.Offsetof(windows.ACCESS_ALLOWED_ACE{}.SidStart)
			if uint32(ace.Header.AceSize) < uint32(sidOffset)+12 {
				return fmt.Errorf("Windows DACL entry %d is truncated", index)
			}
			principalSID := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
			if !principalSID.IsValid() {
				return fmt.Errorf("Windows DACL entry %d contains an invalid SID", index)
			}
			sidLength := windows.GetLengthSid(principalSID)
			if uint32(ace.Header.AceSize) < uint32(sidOffset)+sidLength {
				return fmt.Errorf("Windows DACL entry %d contains a truncated SID", index)
			}
			if !isTrustedWindowsPrincipal(principalSID, currentUser.User.Sid, systemSID, administratorsSID) {
				return fmt.Errorf("%w (DACL entry %d)", errUntrustedWindowsACL, index)
			}
		default:
			// Object, callback and conditional ACE layouts need separate SID
			// parsing. Reject unknown semantics instead of silently accepting
			// an ACL whose effective access has not been reviewed.
			return fmt.Errorf("Windows DACL contains unsupported ACE type %d", ace.Header.AceType)
		}
	}

	return nil
}

func isTrustedWindowsPrincipal(candidate, currentUser, system, administrators *windows.SID) bool {
	if candidate == nil {
		return false
	}
	return candidate.Equals(currentUser) ||
		candidate.Equals(system) ||
		candidate.Equals(administrators)
}
