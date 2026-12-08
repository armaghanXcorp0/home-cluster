package pairtransport

import (
	"encoding/json"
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
