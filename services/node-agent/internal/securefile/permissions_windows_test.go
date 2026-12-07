//go:build windows

package securefile

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestPrivateDirectoryAndFileUseCurrentUserACL(t *testing.T) {
	directory := t.TempDir()
	directoryInfo, err := os.Lstat(directory)
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckPrivateDirectory(directory, directoryInfo); err != nil {
		t.Fatalf("temporary directory should have a trusted Windows ACL: %v", err)
	}

	path := filepath.Join(directory, "private.key")
	if err := os.WriteFile(path, []byte("test secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckPrivateFile(path, info); err != nil {
		t.Fatalf("temporary file should have a trusted Windows ACL: %v", err)
	}
}

func TestTrustedWindowsPrincipalAllowlist(t *testing.T) {
	currentUser, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	system, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		t.Fatal(err)
	}
	administrators, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		t.Fatal(err)
	}
	world, err := windows.CreateWellKnownSid(windows.WinWorldSid)
	if err != nil {
		t.Fatal(err)
	}
	users, err := windows.CreateWellKnownSid(windows.WinBuiltinUsersSid)
	if err != nil {
		t.Fatal(err)
	}
	authenticated, err := windows.CreateWellKnownSid(windows.WinAuthenticatedUserSid)
	if err != nil {
		t.Fatal(err)
	}

	for _, principal := range []struct {
		name string
		sid  *windows.SID
		want bool
	}{
		{name: "current user", sid: currentUser.User.Sid, want: true},
		{name: "Local System", sid: system, want: true},
		{name: "Administrators", sid: administrators, want: true},
		{name: "Everyone", sid: world, want: false},
		{name: "Users", sid: users, want: false},
		{name: "Authenticated Users", sid: authenticated, want: false},
	} {
		t.Run(principal.name, func(t *testing.T) {
			got := isTrustedWindowsPrincipal(principal.sid, currentUser.User.Sid, system, administrators)
			if got != principal.want {
				t.Fatalf("isTrustedWindowsPrincipal() = %v, want %v", got, principal.want)
			}
		})
	}
}
