package storage

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/securefile"
)

type persistedShare struct {
	Share
	RootPath string `json:"root_path"`
}

type persistedState struct {
	Shares []persistedShare `json:"shares"`
}

type Store struct {
	mu sync.Mutex
	statePath string
}

func NewForCurrentUser() (*Store, error) {
	root, err := os.UserConfigDir()
	if err != nil { return nil, fmt.Errorf("resolve user configuration directory: %w", err) }
	configDir := filepath.Join(root, "com.homecluster.desktop")
	if err := os.MkdirAll(configDir, 0o700); err != nil { return nil, fmt.Errorf("create HomeCluster storage directory: %w", err) }
	if err := os.Chmod(configDir, 0o700); err != nil { return nil, fmt.Errorf("protect HomeCluster storage directory: %w", err) }
	info, err := os.Lstat(configDir)
	if err != nil { return nil, err }
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 { return nil, errors.New("HomeCluster storage path is not a real directory") }
	if err := securefile.CheckPrivateDirectory(configDir, info); err != nil { return nil, err }
	store := &Store{statePath: filepath.Join(configDir, "shared-folders.json")}
	if _, err := store.loadLocked(); err != nil {
		if !errors.Is(err, os.ErrNotExist) { return nil, fmt.Errorf("load shared folder configuration: %w", err) }
		if err := store.saveLocked(persistedState{Shares: []persistedShare{}}); err != nil { return nil, err }
	}
	return store, nil
}

func NewAtPathForTesting(statePath string) (*Store, error) {
	if !filepath.IsAbs(statePath) { return nil, errors.New("storage state path must be absolute") }
	return &Store{statePath: filepath.Clean(statePath)}, nil
}

func (s *Store) AddFolder(path, displayName string) (Share, error) {
	root, err := validateRoot(path)
	if err != nil { return Share{}, err }
	name := strings.TrimSpace(displayName)
	if name == "" { name = filepath.Base(root) }
	if err := validateName(name); err != nil { return Share{}, err }

	s.mu.Lock()
	defer s.mu.Unlock()
	state, err := s.loadLocked()
	if err != nil { return Share{}, err }
	if len(state.Shares) >= MaxShares { return Share{}, fmt.Errorf("a maximum of %d folders can be shared from one computer", MaxShares) }
	for _, existing := range state.Shares {
		if samePath(existing.RootPath, root) { return Share{}, errors.New("this folder is already shared") }
	}
	idBytes := make([]byte, 18)
	if _, err := rand.Read(idBytes); err != nil { return Share{}, fmt.Errorf("generate share ID: %w", err) }
	share := Share{ID: base64.RawURLEncoding.EncodeToString(idBytes), Name: name, AddedAtUTC: time.Now().UTC(), Available: true}
	state.Shares = append(state.Shares, persistedShare{Share: share, RootPath: root})
	if err := s.saveLocked(state); err != nil { return Share{}, err }
	return share, nil
}

func (s *Store) Remove(id string) error {
	if id == "" || len(id) > 64 { return errors.New("folder share ID is invalid") }
	s.mu.Lock()
	defer s.mu.Unlock()
	state, err := s.loadLocked()
	if err != nil { return err }
	filtered := make([]persistedShare, 0, len(state.Shares))
	found := false
	for _, item := range state.Shares {
		if item.ID == id { found = true; continue }
		filtered = append(filtered, item)
	}
	if !found { return errors.New("shared folder was not found") }
	state.Shares = filtered
	return s.saveLocked(state)
}

func (s *Store) List() ([]Share, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state, err := s.loadLocked()
	if err != nil { return nil, err }
	result := make([]Share, 0, len(state.Shares))
	for _, item := range state.Shares {
		share := item.Share
		info, statErr := os.Lstat(item.RootPath)
		share.Available = statErr == nil && info.IsDir() && info.Mode()&os.ModeSymlink == 0
		result = append(result, share)
	}
	sort.Slice(result, func(i, j int) bool { return strings.ToLower(result[i].Name) < strings.ToLower(result[j].Name) })
	return result, nil
}

func (s *Store) PublicShares() ([]Share, error) {
	shares, err := s.List()
	if err != nil { return nil, err }
	result := make([]Share, 0, len(shares))
	for _, share := range shares {
		if share.Available { result = append(result, share) }
	}
	return result, nil
}

func (s *Store) ListEntries(shareID, relative string) ([]Entry, error) {
	root, err := s.rootForShare(shareID)
	if err != nil { return nil, err }
	directory, rel, err := resolveWithinRoot(root, relative)
	if err != nil { return nil, err }
	info, err := os.Lstat(directory)
	if err != nil { return nil, err }
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() { return nil, errors.New("requested path is not a shared directory") }
	items, err := os.ReadDir(directory)
	if err != nil { return nil, fmt.Errorf("read shared directory: %w", err) }
	if len(items) > MaxEntriesPerDirectory { return nil, fmt.Errorf("folder has more than %d entries; open a subfolder to continue", MaxEntriesPerDirectory) }
	result := make([]Entry, 0, len(items))
	for _, item := range items {
		if item.Type()&os.ModeSymlink != 0 { continue }
		entryInfo, err := item.Info()
		if err != nil || (!entryInfo.IsDir() && !entryInfo.Mode().IsRegular()) { continue }
		child := item.Name()
		if rel != "" { child = filepath.Join(rel, item.Name()) }
		result = append(result, Entry{
			Name: item.Name(), RelativePath: filepath.ToSlash(child),
			IsDirectory: entryInfo.IsDir(), SizeBytes: entryInfo.Size(), ModifiedAtUTC: entryInfo.ModTime().UTC(),
		})
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].IsDirectory != result[j].IsDirectory { return result[i].IsDirectory }
		return strings.ToLower(result[i].Name) < strings.ToLower(result[j].Name)
	})
	return result, nil
}

func (s *Store) OpenFile(shareID, relative string) (*os.File, Entry, error) {
	root, err := s.rootForShare(shareID)
	if err != nil { return nil, Entry{}, err }
	path, rel, err := resolveWithinRoot(root, relative)
	if err != nil { return nil, Entry{}, err }
	before, err := os.Lstat(path)
	if err != nil { return nil, Entry{}, err }
	if before.Mode()&os.ModeSymlink != 0 || !before.Mode().IsRegular() { return nil, Entry{}, errors.New("only regular files can be downloaded") }
	if before.Size() > MaxDownloadBytes { return nil, Entry{}, fmt.Errorf("file exceeds the %d GB download limit", MaxDownloadBytes/(1<<30)) }
	file, err := os.Open(path)
	if err != nil { return nil, Entry{}, err }
	after, err := file.Stat()
	if err != nil { _ = file.Close(); return nil, Entry{}, err }
	if !os.SameFile(before, after) || !after.Mode().IsRegular() {
		_ = file.Close()
		return nil, Entry{}, errors.New("file changed while it was being opened")
	}
	return file, Entry{
		Name: filepath.Base(path), RelativePath: filepath.ToSlash(rel),
		SizeBytes: after.Size(), ModifiedAtUTC: after.ModTime().UTC(),
	}, nil
}

func (s *Store) rootForShare(id string) (string, error) {
	if id == "" || len(id) > 64 { return "", errors.New("folder share ID is invalid") }
	s.mu.Lock()
	defer s.mu.Unlock()
	state, err := s.loadLocked()
	if err != nil { return "", err }
	for _, item := range state.Shares {
		if item.ID != id { continue }
		root, err := validateRoot(item.RootPath)
		if err != nil { return "", errors.New("shared folder is unavailable or no longer safe") }
		return root, nil
	}
	return "", errors.New("shared folder was not found")
}

func (s *Store) loadLocked() (persistedState, error) {
	info, err := os.Lstat(s.statePath)
	if err != nil { return persistedState{}, err }
	if !info.Mode().IsRegular() { return persistedState{}, errors.New("shared folder state is not a regular file") }
	if err := securefile.CheckPrivateFile(s.statePath, info); err != nil { return persistedState{}, err }
	if info.Size() > 1<<20 { return persistedState{}, errors.New("shared folder state exceeds its size limit") }
	raw, err := os.ReadFile(s.statePath)
	if err != nil { return persistedState{}, err }
	var state persistedState
	if err := json.Unmarshal(raw, &state); err != nil { return persistedState{}, fmt.Errorf("decode shared folder state: %w", err) }
	if len(state.Shares) > MaxShares { return persistedState{}, errors.New("too many shared folders are configured") }
	seen := make(map[string]bool, len(state.Shares))
	for _, item := range state.Shares {
		if item.ID == "" || len(item.ID) > 64 || seen[item.ID] { return persistedState{}, errors.New("shared folder state contains an invalid ID") }
		seen[item.ID] = true
		if err := validateName(item.Name); err != nil { return persistedState{}, errors.New("shared folder state contains an invalid name") }
		if !filepath.IsAbs(item.RootPath) { return persistedState{}, errors.New("shared folder root path is invalid") }
	}
	return state, nil
}

func (s *Store) saveLocked(state persistedState) error {
	raw, err := json.MarshalIndent(state, "", "  ")
	if err != nil { return err }
	if err := os.MkdirAll(filepath.Dir(s.statePath), 0o700); err != nil { return err }
	tmp := s.statePath + ".tmp"
	_ = os.Remove(tmp)
	file, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil { return err }
	if _, err := file.Write(raw); err != nil { _ = file.Close(); _ = os.Remove(tmp); return err }
	if err := file.Sync(); err != nil { _ = file.Close(); _ = os.Remove(tmp); return err }
	if err := file.Close(); err != nil { _ = os.Remove(tmp); return err }
	if err := os.Chmod(tmp, 0o600); err != nil { _ = os.Remove(tmp); return err }
	tmpInfo, err := os.Lstat(tmp)
	if err != nil { _ = os.Remove(tmp); return err }
	if err := securefile.CheckPrivateFile(tmp, tmpInfo); err != nil { _ = os.Remove(tmp); return err }
	if err := os.Rename(tmp, s.statePath); err != nil { _ = os.Remove(tmp); return err }
	return nil
}

func validateRoot(path string) (string, error) {
	if strings.TrimSpace(path) == "" || strings.ContainsRune(path, 0) { return "", errors.New("choose a valid folder to share") }
	absolute, err := filepath.Abs(path)
	if err != nil { return "", err }
	info, err := os.Lstat(absolute)
	if err != nil { return "", fmt.Errorf("open selected folder: %w", err) }
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() { return "", errors.New("only a real folder can be shared") }
	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil { return "", err }
	resolved, err = filepath.Abs(resolved)
	if err != nil { return "", err }
	volumeRoot := filepath.VolumeName(resolved) + string(os.PathSeparator)
	if samePath(filepath.Clean(resolved), filepath.Clean(volumeRoot)) { return "", errors.New("sharing an entire drive or filesystem root is not allowed") }
	return filepath.Clean(resolved), nil
}

func resolveWithinRoot(root, relative string) (string, string, error) {
	if strings.ContainsRune(relative, 0) { return "", "", errors.New("requested path is invalid") }
	clean := filepath.Clean(filepath.FromSlash(relative))
	if clean == "." { clean = "" }
	if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(os.PathSeparator)) {
		return "", "", errors.New("requested path escapes the shared folder")
	}
	candidate := filepath.Join(root, clean)
	resolved, err := filepath.EvalSymlinks(candidate)
	if err != nil { return "", "", err }
	resolved, err = filepath.Abs(resolved)
	if err != nil { return "", "", err }
	rel, err := filepath.Rel(root, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", "", errors.New("requested path escapes the shared folder")
	}
	return resolved, rel, nil
}

func validateName(name string) error {
	if strings.TrimSpace(name) != name || len(name) == 0 || len(name) > 64 { return errors.New("folder name must contain 1 to 64 characters") }
	for _, char := range name { if char < 32 || char == 127 { return errors.New("folder name contains unsupported characters") } }
	return nil
}

func samePath(a, b string) bool {
	if runtime.GOOS == "windows" { return strings.EqualFold(filepath.Clean(a), filepath.Clean(b)) }
	return filepath.Clean(a) == filepath.Clean(b)
}
