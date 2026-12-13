package clusterstate

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/securefile"
)

func TestCreatePersistsClusterAndAuthorityKey(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	created, err := store.Create("Workshop Cluster")
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if created.ID == "" || created.ControllerID == "" {
		t.Fatalf("cluster identities must be set: %+v", created)
	}
	if created.Name != "Workshop Cluster" {
		t.Fatalf("cluster name = %q", created.Name)
	}

	loaded, err := store.Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if loaded.ID != created.ID || loaded.ControllerID != created.ControllerID {
		t.Fatalf("loaded cluster does not match: got %+v, want %+v", loaded, created)
	}
	key, err := store.LoadAuthorityPrivateKey()
	if err != nil {
		t.Fatalf("LoadAuthorityPrivateKey() error = %v", err)
	}
	if len(key) != 64 {
		t.Fatalf("authority private key length = %d", len(key))
	}

	info, err := os.Stat(store.AuthorityKeyPath())
	if err != nil {
		t.Fatal(err)
	}
	if err := securefile.CheckPrivateFile(store.AuthorityKeyPath(), info); err != nil {
		t.Errorf("authority key must have private platform-specific permissions: %v", err)
	}
}

func TestCreateRejectsSecondCluster(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create("First Cluster"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create("Second Cluster"); !errors.Is(err, ErrAlreadyCreated) {
		t.Fatalf("second Create() error = %v, want ErrAlreadyCreated", err)
	}
}

func TestCreateRejectsInvalidNames(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"", "  ", "ab", string(make([]byte, 33))} {
		if _, err := store.Create(name); err == nil {
			t.Errorf("Create(%q) should reject invalid name", name)
		}
	}
}

func TestLoadRejectsSymlinkMetadata(t *testing.T) {
	dir := t.TempDir()
	store, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "other.json")
	if err := os.WriteFile(target, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, metadataFileName)); err != nil {
		t.Skipf("symlink unavailable on this platform: %v", err)
	}
	if _, err := store.Load(); err == nil {
		t.Fatal("Load() must reject a metadata symlink")
	}
}
