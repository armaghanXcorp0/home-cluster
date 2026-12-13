package artifactstore

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/securefile"
)

const (
	ChunkSize int64 = 1 << 20
	MaxArtifactBytes int64 = 1 << 30
	MaxStoreBytes int64 = 2 << 30
	MaxArtifacts = 64
	MaxChunks = int((MaxArtifactBytes + ChunkSize - 1) / ChunkSize)
	MaxNameBytes = 128
)

type Kind string

const (
	KindDataset Kind = "dataset"
	KindModel Kind = "model"
	KindCheckpoint Kind = "checkpoint"
)

type Visibility string

const (
	VisibilityPrivate Visibility = "private"
	VisibilityCluster Visibility = "cluster"
)

type ManifestRequest struct {
	SHA256 string `json:"sha256"`
	Name string `json:"name"`
	Kind Kind `json:"kind"`
	Visibility Visibility `json:"visibility"`
	SizeBytes int64 `json:"size_bytes"`
	ChunkSHA256 []string `json:"chunk_sha256"`
}

type Manifest struct {
	ManifestRequest
	ChunkSize int64 `json:"chunk_size"`
	OwnerDeviceID string `json:"owner_device_id"`
	CreatedAtUTC time.Time `json:"created_at_utc"`
	CompletedAtUTC *time.Time `json:"completed_at_utc,omitempty"`
	Complete bool `json:"complete"`
}

type Store struct {
	mu sync.Mutex
	root string
}

// One Store instance per user data path keeps local UI and mTLS peer handlers
// synchronized when they access the same on-disk artifact directory.
var currentUserStoresMu sync.Mutex
var currentUserStores = make(map[string]*Store)

func NewForCurrentUser() (*Store, error) {
	configRoot, err := os.UserConfigDir()
	if err != nil {
		return nil, fmt.Errorf("resolve user configuration directory: %w", err)
	}
	configDir := filepath.Join(configRoot, "com.homecluster.desktop")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		return nil, fmt.Errorf("create HomeCluster configuration directory: %w", err)
	}
	if err := os.Chmod(configDir, 0o700); err != nil {
		return nil, fmt.Errorf("protect HomeCluster configuration directory: %w", err)
	}
	info, err := os.Lstat(configDir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("HomeCluster configuration path is not a real directory")
	}
	if err := securefile.CheckPrivateDirectory(configDir, info); err != nil {
		return nil, err
	}
	root := filepath.Join(configDir, "artifacts")
	currentUserStoresMu.Lock()
	defer currentUserStoresMu.Unlock()
	if existing := currentUserStores[root]; existing != nil {
		return existing, nil
	}
	store, err := newAt(root)
	if err != nil {
		return nil, err
	}
	currentUserStores[root] = store
	return store, nil
}

func NewAtPathForTesting(root string) (*Store, error) {
	if !filepath.IsAbs(root) {
		return nil, errors.New("artifact store path must be absolute")
	}
	return newAt(filepath.Clean(root))
}

func newAt(root string) (*Store, error) {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, fmt.Errorf("create artifact store: %w", err)
	}
	if err := os.Chmod(root, 0o700); err != nil {
		return nil, fmt.Errorf("protect artifact store: %w", err)
	}
	info, err := os.Lstat(root)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("artifact store path is not a real directory")
	}
	if err := securefile.CheckPrivateDirectory(root, info); err != nil {
		return nil, err
	}
	return &Store{root: root}, nil
}

func (s *Store) Create(owner string, request ManifestRequest) (Manifest, error) {
	if err := validateOwner(owner); err != nil {
		return Manifest{}, err
	}
	if err := validateRequest(request); err != nil {
		return Manifest{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	dir := filepath.Join(s.root, request.SHA256)
	if existing, err := s.loadManifestLocked(request.SHA256); err == nil {
		if sameRequest(existing.ManifestRequest, request) {
			if existing.OwnerDeviceID == owner {
				return existing, nil
			}
			// A completed cluster-visible digest is immutable and content-addressed.
			// Another member may reuse it, but cannot replace its owner or contents.
			if existing.Complete && existing.Visibility == VisibilityCluster {
				return existing, nil
			}
		}
		return Manifest{}, errors.New("an artifact with this digest already exists with different metadata or ownership")
	} else if !errors.Is(err, os.ErrNotExist) {
		return Manifest{}, err
	}

	count, used, err := s.usageLocked()
	if err != nil {
		return Manifest{}, err
	}
	if count >= MaxArtifacts {
		return Manifest{}, fmt.Errorf("artifact store is limited to %d artifacts", MaxArtifacts)
	}
	if used+request.SizeBytes > MaxStoreBytes {
		return Manifest{}, fmt.Errorf("artifact store quota exceeded (maximum %d bytes)", MaxStoreBytes)
	}

	manifest := Manifest{
		ManifestRequest: request,
		ChunkSize: ChunkSize,
		OwnerDeviceID: owner,
		CreatedAtUTC: time.Now().UTC(),
	}
	if err := os.MkdirAll(filepath.Join(dir, "chunks"), 0o700); err != nil {
		return Manifest{}, err
	}
	chunksInfo, err := os.Lstat(filepath.Join(dir, "chunks"))
	if err != nil || !chunksInfo.IsDir() || chunksInfo.Mode()&os.ModeSymlink != 0 {
		return Manifest{}, errors.New("artifact chunks path is not a real directory")
	}
	if err := securefile.CheckPrivateDirectory(filepath.Join(dir, "chunks"), chunksInfo); err != nil {
		return Manifest{}, err
	}
	if err := s.saveManifestLocked(manifest); err != nil {
		_ = os.RemoveAll(dir)
		return Manifest{}, err
	}
	return manifest, nil
}

func (s *Store) PutChunk(owner, id string, index int, declaredSize int64, source io.Reader) error {
	if err := validateOwner(owner); err != nil {
		return err
	}
	if !validDigest(id) || source == nil {
		return errors.New("artifact chunk request is invalid")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	manifest, err := s.loadManifestLocked(id)
	if err != nil {
		return err
	}
	if manifest.OwnerDeviceID != owner {
		return errors.New("only the artifact owner may upload chunks")
	}
	expected, err := expectedChunkSize(manifest, index)
	if err != nil {
		return err
	}
	if declaredSize != expected {
		return fmt.Errorf("chunk %d must contain exactly %d bytes", index, expected)
	}
	data, err := io.ReadAll(io.LimitReader(source, expected+1))
	if err != nil {
		return fmt.Errorf("read artifact chunk: %w", err)
	}
	if int64(len(data)) != expected {
		return fmt.Errorf("chunk %d must contain exactly %d bytes", index, expected)
	}
	digest := sha256.Sum256(data)
	if hex.EncodeToString(digest[:]) != manifest.ChunkSHA256[index] {
		return errors.New("artifact chunk checksum does not match its manifest")
	}
	chunksDir := filepath.Join(s.root, id, "chunks")
	if err := ensurePrivateDirectory(chunksDir); err != nil {
		return err
	}
	path := s.chunkPath(id, index)
	if info, statErr := os.Lstat(path); statErr == nil {
		if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("artifact chunk path is not a regular file")
		}
		if err := securefile.CheckPrivateFile(path, info); err != nil {
			return err
		}
		existing, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		if string(existing) == string(data) {
			return nil
		}
		return errors.New("a different chunk already exists at this index")
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return statErr
	}
	return writeAtomic(path, data)
}

func (s *Store) Finalize(owner, id string) (Manifest, error) {
	if err := validateOwner(owner); err != nil {
		return Manifest{}, err
	}
	if !validDigest(id) {
		return Manifest{}, errors.New("artifact digest is invalid")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	manifest, err := s.loadManifestLocked(id)
	if err != nil {
		return Manifest{}, err
	}
	if manifest.OwnerDeviceID != owner {
		return Manifest{}, errors.New("only the artifact owner may finalize it")
	}
	if manifest.Complete {
		return manifest, nil
	}
	if err := ensurePrivateDirectory(filepath.Join(s.root, id, "chunks")); err != nil {
		return Manifest{}, err
	}
	fullHash := sha256.New()
	var total int64
	for index := range manifest.ChunkSHA256 {
		path := s.chunkPath(id, index)
		info, err := os.Lstat(path)
		if err != nil {
			return Manifest{}, fmt.Errorf("artifact chunk %d is missing", index)
		}
		if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			return Manifest{}, fmt.Errorf("artifact chunk %d is not a regular file", index)
		}
		if err := securefile.CheckPrivateFile(path, info); err != nil {
			return Manifest{}, err
		}
		file, err := os.Open(path)
		if err != nil {
			return Manifest{}, fmt.Errorf("artifact chunk %d is missing", index)
		}
		chunkHash := sha256.New()
		written, copyErr := io.Copy(io.MultiWriter(fullHash, chunkHash), file)
		closeErr := file.Close()
		if copyErr != nil {
			return Manifest{}, fmt.Errorf("verify artifact chunk %d: %w", index, copyErr)
		}
		if closeErr != nil {
			return Manifest{}, closeErr
		}
		if hex.EncodeToString(chunkHash.Sum(nil)) != manifest.ChunkSHA256[index] {
			return Manifest{}, fmt.Errorf("artifact chunk %d failed checksum verification", index)
		}
		expected, _ := expectedChunkSize(manifest, index)
		if written != expected {
			return Manifest{}, fmt.Errorf("artifact chunk %d has an invalid size", index)
		}
		total += written
	}
	if total != manifest.SizeBytes || hex.EncodeToString(fullHash.Sum(nil)) != manifest.SHA256 {
		return Manifest{}, errors.New("complete artifact checksum does not match the declared digest")
	}
	now := time.Now().UTC()
	manifest.Complete = true
	manifest.CompletedAtUTC = &now
	if err := s.saveManifestLocked(manifest); err != nil {
		return Manifest{}, err
	}
	return manifest, nil
}

func (s *Store) Get(requester, id string) (Manifest, error) {
	if err := validateOwner(requester); err != nil {
		return Manifest{}, err
	}
	if !validDigest(id) {
		return Manifest{}, errors.New("artifact digest is invalid")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	manifest, err := s.loadManifestLocked(id)
	if err != nil {
		return Manifest{}, err
	}
	if manifest.OwnerDeviceID != requester && manifest.Visibility != VisibilityCluster {
		return Manifest{}, os.ErrNotExist
	}
	return manifest, nil
}

func (s *Store) ReadChunk(requester, id string, index int) ([]byte, error) {
	if err := validateOwner(requester); err != nil {
		return nil, err
	}
	if !validDigest(id) {
		return nil, errors.New("artifact digest is invalid")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	manifest, err := s.loadManifestLocked(id)
	if err != nil {
		return nil, err
	}
	if manifest.OwnerDeviceID != requester && manifest.Visibility != VisibilityCluster {
		return nil, os.ErrNotExist
	}
	if !manifest.Complete {
		return nil, errors.New("artifact is not complete and cannot be downloaded")
	}
	if err := ensurePrivateDirectory(filepath.Join(s.root, id, "chunks")); err != nil {
		return nil, err
	}
	if _, err := expectedChunkSize(manifest, index); err != nil {
		return nil, err
	}
	path := s.chunkPath(id, index)
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("artifact chunk path is not a regular file")
	}
	if err := securefile.CheckPrivateFile(path, info); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(data)
	if hex.EncodeToString(digest[:]) != manifest.ChunkSHA256[index] {
		return nil, errors.New("stored artifact chunk failed checksum verification")
	}
	return data, nil
}

func (s *Store) Delete(owner, id string) error {
	if err := validateOwner(owner); err != nil {
		return err
	}
	if !validDigest(id) {
		return errors.New("artifact digest is invalid")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	manifest, err := s.loadManifestLocked(id)
	if err != nil {
		return err
	}
	if manifest.OwnerDeviceID != owner {
		return errors.New("only the artifact owner may delete it")
	}
	return os.RemoveAll(filepath.Join(s.root, id))
}

func (s *Store) List(requester string) ([]Manifest, error) {
	if err := validateOwner(requester); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := os.ReadDir(s.root)
	if err != nil {
		return nil, err
	}
	result := make([]Manifest, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() || !validDigest(entry.Name()) {
			continue
		}
		manifest, err := s.loadManifestLocked(entry.Name())
		if err != nil {
			return nil, fmt.Errorf("artifact metadata is invalid: %w", err)
		}
		if manifest.OwnerDeviceID == requester || manifest.Visibility == VisibilityCluster {
			result = append(result, manifest)
		}
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].CreatedAtUTC.After(result[j].CreatedAtUTC)
	})
	return result, nil
}

func (s *Store) usageLocked() (int, int64, error) {
	entries, err := os.ReadDir(s.root)
	if err != nil {
		return 0, 0, err
	}
	count := 0
	var used int64
	for _, entry := range entries {
		if !entry.IsDir() || !validDigest(entry.Name()) {
			continue
		}
		manifest, err := s.loadManifestLocked(entry.Name())
		if err != nil {
			return 0, 0, fmt.Errorf("artifact metadata is invalid: %w", err)
		}
		count++
		used += manifest.SizeBytes
	}
	return count, used, nil
}

func (s *Store) loadManifestLocked(id string) (Manifest, error) {
	if !validDigest(id) {
		return Manifest{}, errors.New("artifact digest is invalid")
	}
	dir := filepath.Join(s.root, id)
	info, err := os.Lstat(dir)
	if err != nil {
		return Manifest{}, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return Manifest{}, errors.New("artifact path is not a real directory")
	}
	path := filepath.Join(dir, "manifest.json")
	info, err = os.Lstat(path)
	if err != nil {
		return Manifest{}, err
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return Manifest{}, errors.New("artifact manifest is not a regular file")
	}
	if err := securefile.CheckPrivateFile(path, info); err != nil {
		return Manifest{}, err
	}
	if info.Size() > 256<<10 {
		return Manifest{}, errors.New("artifact manifest exceeds its size limit")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return Manifest{}, err
	}
	var manifest Manifest
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&manifest); err != nil {
		return Manifest{}, errors.New("artifact manifest is invalid")
	}
	if manifest.SHA256 != id || manifest.ChunkSize != ChunkSize || validateOwner(manifest.OwnerDeviceID) != nil || validateRequest(manifest.ManifestRequest) != nil {
		return Manifest{}, errors.New("artifact manifest failed validation")
	}
	if manifest.Complete != (manifest.CompletedAtUTC != nil) {
		return Manifest{}, errors.New("artifact completion metadata is inconsistent")
	}
	return manifest, nil
}

func (s *Store) saveManifestLocked(manifest Manifest) error {
	raw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(s.root, manifest.SHA256, "manifest.json"), raw)
}

func (s *Store) chunkPath(id string, index int) string {
	return filepath.Join(s.root, id, "chunks", fmt.Sprintf("%06d.chunk", index))
}


func ensurePrivateDirectory(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.Mkdir(path, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		info, err = os.Lstat(path)
	}
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("artifact chunks path is not a real directory")
	}
	return securefile.CheckPrivateDirectory(path, info)
}

func expectedChunkSize(manifest Manifest, index int) (int64, error) {
	if index < 0 || index >= len(manifest.ChunkSHA256) {
		return 0, errors.New("artifact chunk index is out of range")
	}
	size := ChunkSize
	if index == len(manifest.ChunkSHA256)-1 {
		size = manifest.SizeBytes - int64(index)*ChunkSize
	}
	if size < 1 || size > ChunkSize {
		return 0, errors.New("artifact chunk size is invalid")
	}
	return size, nil
}

func validateRequest(request ManifestRequest) error {
	if !validDigest(request.SHA256) {
		return errors.New("artifact SHA-256 digest must be 64 lowercase hexadecimal characters")
	}
	if request.SizeBytes < 1 || request.SizeBytes > MaxArtifactBytes {
		return fmt.Errorf("artifact size must be between 1 and %d bytes", MaxArtifactBytes)
	}
	if len(request.Name) < 1 || len(request.Name) > MaxNameBytes || strings.TrimSpace(request.Name) != request.Name || request.Name == "." || request.Name == ".." || strings.ContainsAny(request.Name, "/\\\\") {
		return errors.New("artifact name is invalid")
	}
	for _, r := range request.Name {
		if r < 32 || r == 127 {
			return errors.New("artifact name contains unsupported characters")
		}
	}
	switch request.Kind {
	case KindDataset, KindModel, KindCheckpoint:
	default:
		return errors.New("artifact kind must be dataset, model or checkpoint")
	}
	switch request.Visibility {
	case VisibilityPrivate, VisibilityCluster:
	default:
		return errors.New("artifact visibility must be private or cluster")
	}
	expectedCount := int((request.SizeBytes + ChunkSize - 1) / ChunkSize)
	if expectedCount < 1 || expectedCount > MaxChunks || len(request.ChunkSHA256) != expectedCount {
		return errors.New("artifact chunk hash count does not match its size")
	}
	for _, digest := range request.ChunkSHA256 {
		if !validDigest(digest) {
			return errors.New("artifact contains an invalid chunk SHA-256 digest")
		}
	}
	return nil
}

func validateOwner(owner string) error {
	if strings.TrimSpace(owner) != owner || len(owner) < 1 || len(owner) > 128 || strings.ContainsAny(owner, "/\\\\") {
		return errors.New("artifact owner identity is invalid")
	}
	return nil
}

func validDigest(value string) bool {
	if len(value) != sha256.Size*2 || strings.ToLower(value) != value {
		return false
	}
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == sha256.Size
}

func sameRequest(a, b ManifestRequest) bool {
	if a.SHA256 != b.SHA256 || a.Name != b.Name || a.Kind != b.Kind || a.Visibility != b.Visibility || a.SizeBytes != b.SizeBytes || len(a.ChunkSHA256) != len(b.ChunkSHA256) {
		return false
	}
	for i := range a.ChunkSHA256 {
		if a.ChunkSHA256[i] != b.ChunkSHA256[i] {
			return false
		}
	}
	return true
}

func writeAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	temp := path + ".tmp"
	_ = os.Remove(temp)
	file, err := os.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		_ = os.Remove(temp)
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		_ = os.Remove(temp)
		return err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(temp)
		return err
	}
	if err := os.Chmod(temp, 0o600); err != nil {
		_ = os.Remove(temp)
		return err
	}
	if err := os.Rename(temp, path); err != nil {
		_ = os.Remove(temp)
		return err
	}
	return nil
}
