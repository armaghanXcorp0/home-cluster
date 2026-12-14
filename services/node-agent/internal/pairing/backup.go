package pairing

import (
	"bytes"
	"compress/gzip"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/clusterstate"
)

const (
	RecoveryBackupFormatVersion = 1
	RecoveryBackupKDFIterations = 310000
	MaxRecoveryBackupBytes = 128 << 20
	recoveryBackupSaltBytes = 16
	recoveryBackupKeyBytes = 32
)

type RecoveryMaterial struct {
	Cluster clusterstate.Cluster
	AuthorityPrivateKey []byte
	StateJSON []byte
	CreatedAtUTC time.Time
}

type encryptedRecoveryBackup struct {
	FormatVersion int `json:"format_version"`
	KDF string `json:"kdf"`
	Iterations int `json:"iterations"`
	Cipher string `json:"cipher"`
	Salt []byte `json:"salt"`
	Nonce []byte `json:"nonce"`
	Ciphertext []byte `json:"ciphertext"`
}

type recoveryBackupPayload struct {
	FormatVersion int `json:"format_version"`
	Cluster clusterstate.Cluster `json:"cluster"`
	AuthorityPrivateKey []byte `json:"authority_private_key"`
	StateJSON []byte `json:"authority_state_json"`
	CreatedAtUTC time.Time `json:"created_at_utc"`
}

// ExportControllerBackup captures the authority key and its complete persisted
// control-plane state, then encrypts the bundle using PBKDF2-HMAC-SHA256 and
// AES-256-GCM. Keep the password separate from the resulting backup file.
func (a *Authority) ExportControllerBackup(cluster clusterstate.Cluster, passphrase string) ([]byte, error) {
	if err := validateRecoveryPassphrase(passphrase); err != nil {
		return nil, err
	}
	if cluster.ID == "" || cluster.ID != a.clusterID || cluster.Name == "" ||
		cluster.ControllerID == "" || cluster.CreatedAtUTC.IsZero() {
		return nil, errors.New("cluster metadata does not match this controller authority")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.statePath == "" {
		return nil, errors.New("controller authority state path is not configured")
	}
	if err := a.saveLocked(); err != nil {
		return nil, fmt.Errorf("persist controller state before backup: %w", err)
	}
	info, err := os.Lstat(a.statePath)
	if err != nil {
		return nil, fmt.Errorf("inspect controller authority state: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > MaxRecoveryBackupBytes {
		return nil, errors.New("controller authority state is not a regular file or exceeds the backup size limit")
	}
	stateJSON, err := os.ReadFile(a.statePath)
	if err != nil {
		return nil, fmt.Errorf("read controller authority state: %w", err)
	}
	material := RecoveryMaterial{
		Cluster: cluster,
		AuthorityPrivateKey: append([]byte(nil), a.private...),
		StateJSON: stateJSON,
		CreatedAtUTC: time.Now().UTC(),
	}
	if err := ValidateRecoveryMaterial(material); err != nil {
		return nil, fmt.Errorf("controller state failed backup validation: %w", err)
	}
	payload, err := json.Marshal(recoveryBackupPayload{
		FormatVersion: RecoveryBackupFormatVersion,
		Cluster: material.Cluster,
		AuthorityPrivateKey: material.AuthorityPrivateKey,
		StateJSON: material.StateJSON,
		CreatedAtUTC: material.CreatedAtUTC,
	})
	if err != nil {
		return nil, fmt.Errorf("encode controller recovery payload: %w", err)
	}
	var compressed bytes.Buffer
	gz := gzip.NewWriter(&compressed)
	if _, err := gz.Write(payload); err != nil {
		return nil, fmt.Errorf("compress controller recovery payload: %w", err)
	}
	if err := gz.Close(); err != nil {
		return nil, fmt.Errorf("finish controller recovery payload: %w", err)
	}
	if compressed.Len() > MaxRecoveryBackupBytes {
		return nil, errors.New("compressed controller recovery payload exceeds the backup size limit")
	}
	salt := make([]byte, recoveryBackupSaltBytes)
	if _, err := rand.Read(salt); err != nil {
		return nil, fmt.Errorf("generate recovery backup salt: %w", err)
	}
	key := pbkdf2SHA256([]byte(passphrase), salt, RecoveryBackupKDFIterations, recoveryBackupKeyBytes)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("initialize recovery backup cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("initialize recovery backup authentication: %w", err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("generate recovery backup nonce: %w", err)
	}
	ciphertext := gcm.Seal(nil, nonce, compressed.Bytes(), []byte("homecluster-controller-backup-v1"))
	envelope, err := json.Marshal(encryptedRecoveryBackup{
		FormatVersion: RecoveryBackupFormatVersion,
		KDF: "PBKDF2-HMAC-SHA256",
		Iterations: RecoveryBackupKDFIterations,
		Cipher: "AES-256-GCM",
		Salt: salt,
		Nonce: nonce,
		Ciphertext: ciphertext,
	})
	if err != nil {
		return nil, fmt.Errorf("encode encrypted controller backup: %w", err)
	}
	if len(envelope) > MaxRecoveryBackupBytes {
		return nil, errors.New("encrypted controller backup exceeds the size limit")
	}
	return envelope, nil
}

// DecodeControllerBackup authenticates and decrypts a backup, validates every
// restored authority record using the normal loader, and rejects malformed,
// stale-version or oversized files before any local state is changed.
func DecodeControllerBackup(encoded []byte, passphrase string) (RecoveryMaterial, error) {
	if err := validateRecoveryPassphrase(passphrase); err != nil {
		return RecoveryMaterial{}, err
	}
	if len(encoded) == 0 || len(encoded) > MaxRecoveryBackupBytes {
		return RecoveryMaterial{}, errors.New("controller backup is empty or exceeds the size limit")
	}
	var envelope encryptedRecoveryBackup
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&envelope); err != nil {
		return RecoveryMaterial{}, errors.New("controller backup envelope is invalid")
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return RecoveryMaterial{}, errors.New("controller backup must contain exactly one JSON object")
	}
	if envelope.FormatVersion != RecoveryBackupFormatVersion ||
		envelope.KDF != "PBKDF2-HMAC-SHA256" ||
		envelope.Iterations != RecoveryBackupKDFIterations ||
		envelope.Cipher != "AES-256-GCM" ||
		len(envelope.Salt) != recoveryBackupSaltBytes ||
		len(envelope.Nonce) != 12 ||
		len(envelope.Ciphertext) < 16 ||
		len(envelope.Ciphertext) > MaxRecoveryBackupBytes {
		return RecoveryMaterial{}, errors.New("controller backup format or cryptographic parameters are unsupported")
	}
	key := pbkdf2SHA256([]byte(passphrase), envelope.Salt, envelope.Iterations, recoveryBackupKeyBytes)
	block, err := aes.NewCipher(key)
	if err != nil {
		return RecoveryMaterial{}, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return RecoveryMaterial{}, err
	}
	compressed, err := gcm.Open(nil, envelope.Nonce, envelope.Ciphertext, []byte("homecluster-controller-backup-v1"))
	if err != nil {
		return RecoveryMaterial{}, errors.New("backup password is incorrect or the backup file has been modified")
	}
	gz, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return RecoveryMaterial{}, errors.New("decrypted controller backup payload is malformed")
	}
	payloadBytes, readErr := io.ReadAll(io.LimitReader(gz, MaxRecoveryBackupBytes+1))
	closeErr := gz.Close()
	if readErr != nil {
		return RecoveryMaterial{}, fmt.Errorf("read controller backup payload: %w", readErr)
	}
	if closeErr != nil {
		return RecoveryMaterial{}, fmt.Errorf("verify compressed controller backup: %w", closeErr)
	}
	if len(payloadBytes) == 0 || len(payloadBytes) > MaxRecoveryBackupBytes {
		return RecoveryMaterial{}, errors.New("decrypted controller payload exceeds the size limit")
	}
	var payload recoveryBackupPayload
	payloadDecoder := json.NewDecoder(bytes.NewReader(payloadBytes))
	payloadDecoder.DisallowUnknownFields()
	if err := payloadDecoder.Decode(&payload); err != nil {
		return RecoveryMaterial{}, errors.New("decrypted controller backup data is invalid")
	}
	if err := payloadDecoder.Decode(&struct{}{}); err != io.EOF {
		return RecoveryMaterial{}, errors.New("decrypted controller backup must contain exactly one JSON object")
	}
	material := RecoveryMaterial{
		Cluster: payload.Cluster,
		AuthorityPrivateKey: payload.AuthorityPrivateKey,
		StateJSON: payload.StateJSON,
		CreatedAtUTC: payload.CreatedAtUTC,
	}
	if payload.FormatVersion != RecoveryBackupFormatVersion {
		return RecoveryMaterial{}, errors.New("controller backup payload version is unsupported")
	}
	if err := ValidateRecoveryMaterial(material); err != nil {
		return RecoveryMaterial{}, fmt.Errorf("controller recovery data failed validation: %w", err)
	}
	return material, nil
}

// ValidateRecoveryMaterial loads the key and authority state from a protected
// temporary directory. This runs the same integrity and member-state checks as
// a real controller startup without touching the current computer's cluster.
func ValidateRecoveryMaterial(material RecoveryMaterial) error {
	if material.Cluster.ID == "" || len(material.Cluster.ID) > 128 ||
		len([]byte(material.Cluster.Name)) < 3 || len([]byte(material.Cluster.Name)) > 32 ||
		material.Cluster.ControllerID == "" || len(material.Cluster.ControllerID) > 128 ||
		material.Cluster.CreatedAtUTC.IsZero() {
		return errors.New("controller cluster metadata is incomplete or invalid")
	}
	if len(material.AuthorityPrivateKey) != 64 {
		return errors.New("controller authority private key has an invalid length")
	}
	if len(material.StateJSON) == 0 || len(material.StateJSON) > MaxRecoveryBackupBytes {
		return errors.New("controller authority state is empty or exceeds the size limit")
	}
	var state persistedState
	stateDecoder := json.NewDecoder(bytes.NewReader(material.StateJSON))
	stateDecoder.DisallowUnknownFields()
	if err := stateDecoder.Decode(&state); err != nil {
		return fmt.Errorf("decode controller authority state: %w", err)
	}
	if err := stateDecoder.Decode(&struct{}{}); err != io.EOF {
		return errors.New("controller authority state must contain exactly one JSON object")
	}
	directory, err := os.MkdirTemp("", "homecluster-recovery-")
	if err != nil {
		return fmt.Errorf("create protected recovery validation directory: %w", err)
	}
	defer os.RemoveAll(directory)
	if err := os.Chmod(directory, 0o700); err != nil {
		return err
	}
	keyPath := filepath.Join(directory, "cluster-authority.key")
	if err := os.WriteFile(keyPath, material.AuthorityPrivateKey, 0o600); err != nil {
		return err
	}
	if err := os.Chmod(keyPath, 0o600); err != nil {
		return err
	}
	statePath := keyPath + ".state.json"
	if err := os.WriteFile(statePath, material.StateJSON, 0o600); err != nil {
		return err
	}
	if err := os.Chmod(statePath, 0o600); err != nil {
		return err
	}
	_, err = LoadAuthority(material.Cluster.ID, keyPath)
	if err != nil {
		return fmt.Errorf("validate recovered controller authority: %w", err)
	}
	return nil
}

func validateRecoveryPassphrase(passphrase string) error {
	if len(passphrase) < 12 || len(passphrase) > 1024 {
		return errors.New("backup password must contain between 12 and 1,024 characters")
	}
	for _, value := range []byte(passphrase) {
		if value < 33 || value > 126 {
			return errors.New("backup password must use printable ASCII characters without spaces")
		}
	}
	return nil
}

func pbkdf2SHA256(password, salt []byte, iterations, length int) []byte {
	const hashLength = 32
	blocks := (length + hashLength - 1) / hashLength
	result := make([]byte, 0, blocks*hashLength)
	for block := 1; block <= blocks; block++ {
		mac := hmac.New(sha256.New, password)
		_, _ = mac.Write(salt)
		var counter [4]byte
		binary.BigEndian.PutUint32(counter[:], uint32(block))
		_, _ = mac.Write(counter[:])
		u := mac.Sum(nil)
		combined := append([]byte(nil), u...)
		for iteration := 1; iteration < iterations; iteration++ {
			mac = hmac.New(sha256.New, password)
			_, _ = mac.Write(u)
			u = mac.Sum(nil)
			for index := range combined {
				combined[index] ^= u[index]
			}
		}
		result = append(result, combined...)
	}
	return result[:length]
}
