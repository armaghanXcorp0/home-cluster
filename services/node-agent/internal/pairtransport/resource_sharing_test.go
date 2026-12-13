package pairtransport

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestResourceSharingIsOptInAndCanBeDisabled(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	t.Setenv("APPDATA", root)
	configDir, err := localConfigDirectory()
	if err != nil { t.Fatal(err) }
	member := memberState{ClusterID: "sharing-cluster", DeviceID: "sharing-device", PrivateKey: make([]byte, 64)}
	raw, err := json.Marshal(member)
	if err != nil { t.Fatal(err) }
	path := filepath.Join(configDir, membershipFile)
	if err := secureWrite(path, raw); err != nil { t.Fatal(err) }

	enabled, isMember, err := ResourceSharingState()
	if err != nil { t.Fatal(err) }
	if !isMember || enabled { t.Fatalf("new membership should be opted out: member=%v enabled=%v", isMember, enabled) }
	if err := SetResourceSharingEnabled(true); err != nil { t.Fatal(err) }
	enabled, isMember, err = ResourceSharingState()
	if err != nil { t.Fatal(err) }
	if !isMember || !enabled { t.Fatalf("sharing did not enable: member=%v enabled=%v", isMember, enabled) }
	if err := SetResourceSharingEnabled(false); err != nil { t.Fatal(err) }
	enabled, isMember, err = ResourceSharingState()
	if err != nil { t.Fatal(err) }
	if !isMember || enabled { t.Fatalf("sharing did not disable: member=%v enabled=%v", isMember, enabled) }
}

func TestResourceSharingStateForUnpairedComputer(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	t.Setenv("APPDATA", root)
	enabled, isMember, err := ResourceSharingState()
	if err != nil { t.Fatal(err) }
	if enabled || isMember { t.Fatalf("unpaired computer must not share resources: member=%v enabled=%v", isMember, enabled) }
	if err := SetResourceSharingEnabled(true); err == nil { t.Fatal("unpaired computer must not enable resource sharing") }
}


func TestConcurrentMemberStateUpdatesPreserveBothFields(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	t.Setenv("APPDATA", root)
	configDir, err := localConfigDirectory()
	if err != nil { t.Fatal(err) }
	member := memberState{
		ClusterID: "race-cluster",
		ControllerEndpoint: "old.local",
		ControllerPort: DefaultPort,
		DeviceID: "race-device",
		DeviceName: "Race test",
		PrivateKey: make([]byte, ed25519.PrivateKeySize),
	}
	raw, err := json.Marshal(member)
	if err != nil { t.Fatal(err) }
	path := filepath.Join(configDir, membershipFile)
	if err := secureWrite(path, raw); err != nil { t.Fatal(err) }

	start := make(chan struct{})
	errs := make(chan error, 2)
	go func() {
		<-start
		errs <- SetResourceSharingEnabled(true)
	}()
	go func() {
		<-start
		current := member
		errs <- saveControllerEndpoint(path, &current, "new.local")
	}()
	close(start)
	for i := 0; i < 2; i++ {
		if err := <-errs; err != nil { t.Fatal(err) }
	}

	_, _, saved, err := readMemberStateFile()
	if err != nil { t.Fatal(err) }
	if !saved.ShareResources { t.Fatal("concurrent sharing update was lost") }
	if saved.ControllerEndpoint != "new.local" { t.Fatalf("controller endpoint = %q, want new.local", saved.ControllerEndpoint) }
}


func TestForgetRevokedMembershipRemovesOnlyMatchingProtectedIdentity(t *testing.T) {
	path := filepath.Join(t.TempDir(), membershipFile)
	expected := memberState{
		ClusterID: "revoked-cluster",
		DeviceID: "revoked-device",
		PrivateKey: make([]byte, ed25519.PrivateKeySize),
	}
	raw, err := json.Marshal(expected)
	if err != nil { t.Fatal(err) }
	if err := secureWrite(path, raw); err != nil { t.Fatal(err) }

	wrongIdentity := expected
	wrongIdentity.DeviceID = "different-device"
	if err := forgetRevokedMembership(path, wrongIdentity); err == nil {
		t.Fatal("must not remove a membership with a different device identity")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("membership was removed after identity mismatch: %v", err)
	}
	if err := forgetRevokedMembership(path, expected); err != nil {
		t.Fatalf("forgetRevokedMembership() error = %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("membership still exists after confirmed revocation: %v", err)
	}
}
