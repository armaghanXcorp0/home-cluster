package storage

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	statePath := filepath.Join(t.TempDir(), "config", "shared-folders.json")
	store, err := NewAtPathForTesting(statePath)
	if err != nil { t.Fatal(err) }
	if err := store.saveLocked(persistedState{Shares: []persistedShare{}}); err != nil { t.Fatal(err) }
	return store
}

func TestAddListAndRemoveShare(t *testing.T) {
	store := testStore(t)
	root := t.TempDir()
	share, err := store.AddFolder(root, "Reports")
	if err != nil { t.Fatal(err) }
	if share.Name != "Reports" || !share.Available || share.ID == "" { t.Fatalf("unexpected share: %+v", share) }
	shares, err := store.List()
	if err != nil || len(shares) != 1 || shares[0].Name != "Reports" { t.Fatalf("List() = %+v, %v", shares, err) }
	if err := store.Remove(share.ID); err != nil { t.Fatal(err) }
	shares, err = store.List()
	if err != nil || len(shares) != 0 { t.Fatalf("List after remove = %+v, %v", shares, err) }
}

func TestReadOnlyBrowsingAndOpenFile(t *testing.T) {
	store := testStore(t)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "report.txt"), []byte("report"), 0o600); err != nil { t.Fatal(err) }
	if err := os.Mkdir(filepath.Join(root, "Archive"), 0o700); err != nil { t.Fatal(err) }
	share, err := store.AddFolder(root, "Documents")
	if err != nil { t.Fatal(err) }
	entries, err := store.ListEntries(share.ID, "")
	if err != nil || len(entries) != 2 { t.Fatalf("ListEntries() = %+v, %v", entries, err) }
	file, info, err := store.OpenFile(share.ID, "report.txt")
	if err != nil { t.Fatal(err) }
	defer file.Close()
	contents, err := os.ReadFile(file.Name())
	if err != nil || string(contents) != "report" || info.SizeBytes != 6 { t.Fatalf("open file = %q, %+v, %v", contents, info, err) }
}

func TestRejectRootDuplicateAndPathTraversal(t *testing.T) {
	store := testStore(t)
	if _, err := store.AddFolder(string(os.PathSeparator), "Root"); err == nil { t.Fatal("filesystem root must not be shared") }
	root := t.TempDir()
	first, err := store.AddFolder(root, "Data")
	if err != nil { t.Fatal(err) }
	if _, err := store.AddFolder(root, "Duplicate"); err == nil { t.Fatal("duplicate root must not be shared") }
	if _, err := store.ListEntries(first.ID, "../outside"); err == nil { t.Fatal("path traversal must be rejected") }
	if _, _, err := store.OpenFile(first.ID, "../../secret"); err == nil { t.Fatal("file path traversal must be rejected") }
}

func TestSymlinksAreNotListedOrOpened(t *testing.T) {
	if runtime.GOOS == "windows" { t.Skip("symlink creation may require developer mode or elevated privileges") }
	store := testStore(t)
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil { t.Fatal(err) }
	if err := os.Symlink(outside, filepath.Join(root, "escape.txt")); err != nil { t.Fatal(err) }
	share, err := store.AddFolder(root, "Safe")
	if err != nil { t.Fatal(err) }
	entries, err := store.ListEntries(share.ID, "")
	if err != nil { t.Fatal(err) }
	if len(entries) != 0 { t.Fatalf("symlink should not be listed: %+v", entries) }
	if _, _, err := store.OpenFile(share.ID, "escape.txt"); err == nil { t.Fatal("symlink file must not be opened") }
}
