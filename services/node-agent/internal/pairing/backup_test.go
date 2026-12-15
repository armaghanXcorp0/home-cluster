package pairing

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/clusterstate"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/workload"
)

func TestControllerRecoveryBackupRoundTripPreservesAuthorityState(t *testing.T) {
	clusterStore, err := clusterstate.New(t.TempDir())
	if err != nil { t.Fatal(err) }
	cluster, err := clusterStore.Create("Recovery Lab")
	if err != nil { t.Fatal(err) }
	authority, err := LoadAuthority(cluster.ID, clusterStore.AuthorityKeyPath())
	if err != nil { t.Fatal(err) }
	if err := authority.SetStatePath(clusterStore.AuthorityKeyPath() + ".state.json"); err != nil { t.Fatal(err) }
	policy := workload.Policy{Enabled: true, CPUWorkers: 2, MemoryLimitBytes: 256 << 20}
	if err := authority.SetControllerComputePolicy(policy); err != nil { t.Fatal(err) }

	password := "correct-horse-battery-staple"
	backup, err := authority.ExportControllerBackup(cluster, password)
	if err != nil { t.Fatal(err) }
	if len(backup) == 0 || bytes.Contains(backup, authority.private) {
		t.Fatal("backup is empty or exposes the authority private key")
	}
	restored, err := DecodeControllerBackup(backup, password)
	if err != nil { t.Fatal(err) }
	if restored.Cluster.ID != cluster.ID || restored.Cluster.ControllerID != cluster.ControllerID {
		t.Fatalf("restored cluster identity changed: %+v", restored.Cluster)
	}
	if !bytes.Equal(restored.AuthorityPrivateKey, authority.private) {
		t.Fatal("restored authority key changed")
	}
	restoredPath := filepath.Join(t.TempDir(), "cluster-authority.key")
	if err := writeRecoveryMaterialForTest(restoredPath, restored); err != nil { t.Fatal(err) }
	loaded, err := LoadAuthority(cluster.ID, restoredPath)
	if err != nil { t.Fatal(err) }
	gotPolicy, configured := loaded.ControllerComputePolicyState()
	if !configured || !gotPolicy.Enabled || gotPolicy.CPUWorkers != 2 {
		t.Fatalf("controller compute settings were not preserved: %+v configured=%v", gotPolicy, configured)
	}
}

func writeRecoveryMaterialForTest(keyPath string, material RecoveryMaterial) error {
	if err := osWriteFilePrivate(keyPath, material.AuthorityPrivateKey); err != nil { return err }
	return osWriteFilePrivate(keyPath+".state.json", material.StateJSON)
}

func osWriteFilePrivate(path string, content []byte) error {
	if err := os.WriteFile(path, content, 0o600); err != nil { return err }
	return os.Chmod(path, 0o600)
}

func TestControllerRecoveryBackupRejectsWrongPasswordTamperingAndWeakPasswords(t *testing.T) {
	clusterStore, err := clusterstate.New(t.TempDir())
	if err != nil { t.Fatal(err) }
	cluster, err := clusterStore.Create("Recovery Security")
	if err != nil { t.Fatal(err) }
	authority, err := LoadAuthority(cluster.ID, clusterStore.AuthorityKeyPath())
	if err != nil { t.Fatal(err) }
	if err := authority.SetStatePath(clusterStore.AuthorityKeyPath() + ".state.json"); err != nil { t.Fatal(err) }
	backup, err := authority.ExportControllerBackup(cluster, "my-strong-backup-password")
	if err != nil { t.Fatal(err) }
	if _, err := DecodeControllerBackup(backup, "different-backup-password"); err == nil {
		t.Fatal("backup accepted an incorrect password")
	}
	tampered := append([]byte(nil), backup...)
	tampered[len(tampered)-2] ^= 0x01
	if _, err := DecodeControllerBackup(tampered, "my-strong-backup-password"); err == nil {
		t.Fatal("tampered backup was accepted")
	}
	if _, err := DecodeControllerBackup(backup, "short"); err == nil {
		t.Fatal("weak password was accepted")
	}
	if _, err := authority.ExportControllerBackup(clusterstate.Cluster{
		ID: cluster.ID, Name: cluster.Name, ControllerID: cluster.ControllerID, CreatedAtUTC: time.Time{},
	}, "my-strong-backup-password"); err == nil {
		t.Fatal("incomplete cluster metadata was accepted")
	}
}

func TestRecoveryPassphraseRequiresPrintableASCIIAndLength(t *testing.T) {
	for _, invalid := range []string{"short", strings.Repeat("x", 1025), "password with spaces", "unicode-🔐-password"} {
		if err := validateRecoveryPassphrase(invalid); err == nil {
			t.Errorf("invalid password %q was accepted", invalid)
		}
	}
	if err := validateRecoveryPassphrase("long-enough-ascii-password"); err != nil {
		t.Fatalf("valid passphrase rejected: %v", err)
	}
}
