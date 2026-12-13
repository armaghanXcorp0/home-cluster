package localapi

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/securefile"
)

const (
	configDirectoryName = "com.homecluster.desktop"
	tokenFileName       = "agent.token"
)

// LoadOrCreateToken returns the per-user secret used by the desktop's native
// bridge to authenticate to the loopback-only agent API.
func LoadOrCreateToken() (string, error) {
	configRoot, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolve user configuration directory: %w", err)
	}

	configDir := filepath.Join(configRoot, configDirectoryName)
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		return "", fmt.Errorf("create HomeCluster configuration directory: %w", err)
	}
	if err := os.Chmod(configDir, 0o700); err != nil {
		return "", fmt.Errorf("restrict HomeCluster configuration directory permissions: %w", err)
	}
	directoryInfo, err := os.Lstat(configDir)
	if err != nil {
		return "", fmt.Errorf("inspect HomeCluster configuration directory: %w", err)
	}
	if err := securefile.CheckPrivateDirectory(configDir, directoryInfo); err != nil {
		return "", fmt.Errorf("HomeCluster configuration directory is not private: %w", err)
	}

	tokenPath := filepath.Join(configDir, tokenFileName)
	if info, err := os.Lstat(tokenPath); err == nil {
		if !info.Mode().IsRegular() {
			return "", errors.New("agent token path is not a regular file")
		}
		if err := securefile.CheckPrivateFile(tokenPath, info); err != nil { return "", err }
		raw, err := os.ReadFile(tokenPath)
		if err != nil {
			return "", fmt.Errorf("read agent token: %w", err)
		}
		token := strings.TrimSpace(string(raw))
		decoded, err := hex.DecodeString(token)
		if err != nil || len(decoded) != 32 {
			return "", errors.New("agent token file is invalid; remove it only after stopping the agent and desktop")
		}
		return token, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("inspect agent token: %w", err)
	}

	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return "", fmt.Errorf("generate agent token: %w", err)
	}
	token := hex.EncodeToString(secret)

	file, err := os.OpenFile(tokenPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", fmt.Errorf("create agent token: %w", err)
	}
	if _, err := file.WriteString(token + "\n"); err != nil {
		_ = file.Close()
		_ = os.Remove(tokenPath)
		return "", fmt.Errorf("write agent token: %w", err)
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		_ = os.Remove(tokenPath)
		return "", fmt.Errorf("sync agent token: %w", err)
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(tokenPath)
		return "", fmt.Errorf("close agent token: %w", err)
	}
	if err := os.Chmod(tokenPath, 0o600); err != nil {
		_ = os.Remove(tokenPath)
		return "", fmt.Errorf("restrict agent token permissions: %w", err)
	}
	createdInfo, err := os.Lstat(tokenPath)
	if err != nil {
		_ = os.Remove(tokenPath)
		return "", fmt.Errorf("inspect newly created agent token: %w", err)
	}
	if err := securefile.CheckPrivateFile(tokenPath, createdInfo); err != nil {
		_ = os.Remove(tokenPath)
		return "", fmt.Errorf("new agent token is not private: %w", err)
	}

	return token, nil
}
