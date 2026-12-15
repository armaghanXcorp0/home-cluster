package clusterstate

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/securefile"
)

const (
	metadataFileName = "cluster.json"
	authorityFileName = "cluster-authority.key"
)

var ErrAlreadyCreated = errors.New("a HomeCluster cluster is already configured on this computer")

type Cluster struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	ControllerID  string    `json:"controller_id"`
	CreatedAtUTC  time.Time `json:"created_at_utc"`
}

type Store struct {
	directory string
}

func New(directory string) (*Store, error) {
	if strings.TrimSpace(directory) == "" {
		return nil, errors.New("cluster configuration directory is required")
	}
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return nil, fmt.Errorf("create cluster configuration directory: %w", err)
	}
	if err := os.Chmod(directory, 0o700); err != nil {
		return nil, fmt.Errorf("restrict cluster configuration directory permissions: %w", err)
	}
	directoryInfo, err := os.Lstat(directory)
	if err != nil {
		return nil, fmt.Errorf("inspect cluster configuration directory: %w", err)
	}
	if err := securefile.CheckPrivateDirectory(directory, directoryInfo); err != nil {
		return nil, fmt.Errorf("cluster configuration directory is not private: %w", err)
	}
	return &Store{directory: directory}, nil
}

func NewForCurrentUser() (*Store, error) {
	root, err := os.UserConfigDir()
	if err != nil {
		return nil, fmt.Errorf("resolve user configuration directory: %w", err)
	}
	return New(filepath.Join(root, "com.homecluster.desktop"))
}

func (s *Store) AuthorityKeyPath() string {
	return filepath.Join(s.directory, authorityFileName)
}

func (s *Store) Load() (Cluster, error) {
	path := filepath.Join(s.directory, metadataFileName)
	info, err := os.Lstat(path)
	if err != nil {
		return Cluster{}, err
	}
	if !info.Mode().IsRegular() {
		return Cluster{}, errors.New("cluster metadata path is not a regular file")
	}
	if err := securefile.CheckPrivateFile(path, info); err != nil {
		return Cluster{}, fmt.Errorf("cluster metadata is not private: %w", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return Cluster{}, fmt.Errorf("read cluster metadata: %w", err)
	}
	var cluster Cluster
	if err := json.Unmarshal(raw, &cluster); err != nil {
		return Cluster{}, fmt.Errorf("decode cluster metadata: %w", err)
	}
	if cluster.ID == "" || cluster.Name == "" || cluster.ControllerID == "" || cluster.CreatedAtUTC.IsZero() {
		return Cluster{}, errors.New("cluster metadata is incomplete")
	}
	if _, err := s.LoadAuthorityPrivateKey(); err != nil {
		return Cluster{}, fmt.Errorf("cluster authority key unavailable: %w", err)
	}
	return cluster, nil
}

func (s *Store) LoadAuthorityPrivateKey() (ed25519.PrivateKey, error) {
	path := s.AuthorityKeyPath()
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("cluster authority key path is not a regular file")
	}
	if err := securefile.CheckPrivateFile(path, info); err != nil { return nil, err }
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read cluster authority key: %w", err)
	}
	if len(raw) != ed25519.PrivateKeySize {
		return nil, errors.New("cluster authority key has an invalid length")
	}
	return ed25519.PrivateKey(append([]byte(nil), raw...)), nil
}

func (s *Store) Create(name string) (Cluster, error) {
	name = strings.TrimSpace(name)
	if len([]byte(name)) < 3 || len([]byte(name)) > 32 {
		return Cluster{}, errors.New("cluster name must contain between 3 and 32 bytes")
	}

	lockPath := filepath.Join(s.directory, ".cluster-create.lock")
	lock, err := os.OpenFile(lockPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return Cluster{}, errors.New("another cluster setup operation is already running")
		}
		return Cluster{}, fmt.Errorf("lock cluster setup: %w", err)
	}
	_ = lock.Close()
	defer os.Remove(lockPath)

	if _, err := os.Lstat(filepath.Join(s.directory, metadataFileName)); err == nil {
		return Cluster{}, ErrAlreadyCreated
	} else if !errors.Is(err, os.ErrNotExist) {
		return Cluster{}, fmt.Errorf("inspect existing cluster state: %w", err)
	}
	if _, err := os.Lstat(s.AuthorityKeyPath()); err == nil {
		return Cluster{}, errors.New("an orphaned cluster authority key exists; manual recovery is required")
	} else if !errors.Is(err, os.ErrNotExist) {
		return Cluster{}, fmt.Errorf("inspect cluster authority key: %w", err)
	}

	id, err := randomID(16)
	if err != nil {
		return Cluster{}, err
	}
	controllerID, err := randomID(16)
	if err != nil {
		return Cluster{}, err
	}
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return Cluster{}, fmt.Errorf("generate cluster authority key: %w", err)
	}
	_ = publicKey

	cluster := Cluster{
		ID:           id,
		Name:         name,
		ControllerID: controllerID,
		CreatedAtUTC: time.Now().UTC(),
	}

	if err := writeExclusive(s.AuthorityKeyPath(), privateKey, 0o600); err != nil {
		return Cluster{}, fmt.Errorf("save cluster authority key: %w", err)
	}
	if err := verifyPrivateFile(s.AuthorityKeyPath()); err != nil {
		_ = os.Remove(s.AuthorityKeyPath())
		return Cluster{}, fmt.Errorf("new cluster authority key is not private: %w", err)
	}
	metadata, err := json.MarshalIndent(cluster, "", "  ")
	if err != nil {
		_ = os.Remove(s.AuthorityKeyPath())
		return Cluster{}, fmt.Errorf("encode cluster metadata: %w", err)
	}
	metadataPath := filepath.Join(s.directory, metadataFileName)
	if err := writeExclusive(metadataPath, metadata, 0o600); err != nil {
		_ = os.Remove(s.AuthorityKeyPath())
		return Cluster{}, fmt.Errorf("save cluster metadata: %w", err)
	}
	if err := verifyPrivateFile(metadataPath); err != nil {
		_ = os.Remove(metadataPath)
		_ = os.Remove(s.AuthorityKeyPath())
		return Cluster{}, fmt.Errorf("new cluster metadata is not private: %w", err)
	}
	return cluster, nil
}

func randomID(bytes int) (string, error) {
	raw := make([]byte, bytes)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate cluster identity: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func writeExclusive(path string, content []byte, mode os.FileMode) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if _, err := file.Write(content); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(path)
		return err
	}
	return os.Chmod(path, mode)
}

func verifyPrivateFile(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("private path is not a regular file")
	}
	return securefile.CheckPrivateFile(path, info)
}


// Restore installs a previously validated controller identity only on a clean
// computer. It creates protected metadata, signing key and authority-state
// files, removing partial files if any write fails.
func (s *Store) Restore(cluster Cluster, privateKey, authorityState []byte) error {
	if cluster.ID == "" || len(cluster.ID) > 128 ||
		len([]byte(cluster.Name)) < 3 || len([]byte(cluster.Name)) > 32 ||
		cluster.ControllerID == "" || len(cluster.ControllerID) > 128 ||
		cluster.CreatedAtUTC.IsZero() {
		return errors.New("recovery cluster metadata is incomplete or invalid")
	}
	if len(privateKey) != ed25519.PrivateKeySize {
		return errors.New("recovery authority key has an invalid length")
	}
	if len(authorityState) == 0 || len(authorityState) > 128<<20 {
		return errors.New("recovery authority state is empty or exceeds the size limit")
	}
	lockPath := filepath.Join(s.directory, ".cluster-create.lock")
	lock, err := os.OpenFile(lockPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return errors.New("another cluster setup or recovery operation is already running")
		}
		return fmt.Errorf("lock controller recovery: %w", err)
	}
	_ = lock.Close()
	defer os.Remove(lockPath)

	metadataPath := filepath.Join(s.directory, metadataFileName)
	keyPath := s.AuthorityKeyPath()
	statePath := keyPath + ".state.json"
	for _, path := range []string{metadataPath, keyPath, statePath} {
		if _, err := os.Lstat(path); err == nil {
			return errors.New("controller recovery requires a clean computer with no existing cluster or authority files")
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("inspect controller recovery destination: %w", err)
		}
	}
	metadata, err := json.MarshalIndent(cluster, "", "  ")
	if err != nil {
		return fmt.Errorf("encode recovered cluster metadata: %w", err)
	}
	if err := writeExclusive(keyPath, privateKey, 0o600); err != nil {
		return fmt.Errorf("write recovered controller key: %w", err)
	}
	cleanup := func() {
		_ = os.Remove(metadataPath)
		_ = os.Remove(keyPath)
		_ = os.Remove(statePath)
	}
	if err := writeExclusive(metadataPath, metadata, 0o600); err != nil {
		cleanup()
		return fmt.Errorf("write recovered cluster metadata: %w", err)
	}
	if err := writeExclusive(statePath, authorityState, 0o600); err != nil {
		cleanup()
		return fmt.Errorf("write recovered controller authority state: %w", err)
	}
	for _, path := range []string{metadataPath, keyPath, statePath} {
		if err := verifyPrivateFile(path); err != nil {
			cleanup()
			return fmt.Errorf("verify recovered private file %s: %w", filepath.Base(path), err)
		}
	}
	return nil
}
