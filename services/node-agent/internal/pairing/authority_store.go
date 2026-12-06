package pairing

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"os"
	"time"
)

func NewAuthorityFromPrivateKey(clusterID string, privateKey ed25519.PrivateKey) (*Authority, error) {
	if clusterID == "" || len(clusterID) > 128 {
		return nil, errors.New("cluster ID must contain between 1 and 128 characters")
	}
	if len(privateKey) != ed25519.PrivateKeySize {
		return nil, errors.New("cluster authority private key has an invalid length")
	}
	privateCopy := append(ed25519.PrivateKey(nil), privateKey...)
	public := append(ed25519.PublicKey(nil), privateCopy.Public().(ed25519.PublicKey)...)
	return &Authority{
		clusterID: clusterID,
		private:   privateCopy,
		public:    public,
		pending:   make(map[string]pendingInvitation),
		now:       time.Now,
	}, nil
}

func LoadAuthority(clusterID, privateKeyPath string) (*Authority, error) {
	privateKey, err := os.ReadFile(privateKeyPath)
	if err != nil {
		return nil, fmt.Errorf("read persisted cluster authority: %w", err)
	}
	authority, err := NewAuthorityFromPrivateKey(clusterID, ed25519.PrivateKey(privateKey))
	if err != nil {
		return nil, err
	}
	return authority, nil
}
