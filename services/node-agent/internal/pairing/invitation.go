package pairing

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"
)

const (
	InvitationLifetime = 5 * time.Minute
	MaxDeviceNameBytes = 96
)

type Invitation struct {
	ID              string    `json:"id"`
	ClusterID       string    `json:"cluster_id"`
	Token           string    `json:"token"`
	CreatedAtUTC    time.Time `json:"created_at_utc"`
	ExpiresAtUTC    time.Time `json:"expires_at_utc"`
	AuthorityKey    []byte    `json:"authority_public_key"`
	Signature       []byte    `json:"signature"`
}

type PairingRequest struct {
	InvitationID   string `json:"invitation_id"`
	ClusterID      string `json:"cluster_id"`
	Token          string `json:"token"`
	DeviceID       string `json:"device_id"`
	DeviceName     string `json:"device_name"`
	DevicePublicKey []byte `json:"device_public_key"`
	ProofSignature []byte `json:"proof_signature"`
}

type MembershipCertificate struct {
	ClusterID      string `json:"cluster_id"`
	DeviceID       string `json:"device_id"`
	CertificateDER []byte `json:"certificate_der"`
	AuthorityDER   []byte `json:"authority_der"`
}

type pendingInvitation struct {
	tokenHash [32]byte
	expires   time.Time
}

type Authority struct {
	mu        sync.Mutex
	clusterID string
	private   ed25519.PrivateKey
	public    ed25519.PublicKey
	pending   map[string]pendingInvitation
	now       func() time.Time
}

func NewAuthority(clusterID string) (*Authority, error) {
	if clusterID == "" || len(clusterID) > 128 {
		return nil, errors.New("cluster ID must contain between 1 and 128 characters")
	}
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate cluster authority key: %w", err)
	}
	return &Authority{
		clusterID: clusterID,
		private:   privateKey,
		public:    publicKey,
		pending:   make(map[string]pendingInvitation),
		now:       time.Now,
	}, nil
}

func (a *Authority) PublicKey() ed25519.PublicKey {
	return append(ed25519.PublicKey(nil), a.public...)
}

// CreateInvitation returns the one-time token exactly once. The caller must
// display it only to the cluster owner and must not write it to logs.
func (a *Authority) CreateInvitation() (Invitation, error) {
	idBytes := make([]byte, 16)
	tokenBytes := make([]byte, 32)
	if _, err := rand.Read(idBytes); err != nil {
		return Invitation{}, fmt.Errorf("generate invitation ID: %w", err)
	}
	if _, err := rand.Read(tokenBytes); err != nil {
		return Invitation{}, fmt.Errorf("generate invitation token: %w", err)
	}
	now := a.now().UTC()
	invitation := Invitation{
		ID:           base64.RawURLEncoding.EncodeToString(idBytes),
		ClusterID:    a.clusterID,
		Token:        base64.RawURLEncoding.EncodeToString(tokenBytes),
		CreatedAtUTC: now,
		ExpiresAtUTC: now.Add(InvitationLifetime),
		AuthorityKey: append([]byte(nil), a.public...),
	}

	payload, err := signingPayload(invitation)
	if err != nil {
		return Invitation{}, err
	}
	invitation.Signature = ed25519.Sign(a.private, payload)

	tokenHash := sha256.Sum256([]byte(invitation.Token))
	a.mu.Lock()
	a.pending[invitation.ID] = pendingInvitation{tokenHash: tokenHash, expires: invitation.ExpiresAtUTC}
	a.mu.Unlock()
	return invitation, nil
}

// BuildProof signs the invitation/device binding using the joining device's
// private key. The private key never leaves the joining computer.
func BuildProof(invitation Invitation, deviceID string, privateKey ed25519.PrivateKey) ([]byte, error) {
	if len(privateKey) != ed25519.PrivateKeySize {
		return nil, errors.New("invalid joining-device private key")
	}
	return ed25519.Sign(privateKey, requestPayload(invitation.ID, invitation.ClusterID, deviceID, invitation.Token)), nil
}

func (a *Authority) Approve(request PairingRequest) (MembershipCertificate, error) {
	if request.ClusterID != a.clusterID {
		return MembershipCertificate{}, errors.New("invitation belongs to another cluster")
	}
	if request.InvitationID == "" || request.DeviceID == "" || len(request.DeviceID) > 128 {
		return MembershipCertificate{}, errors.New("invitation ID and a valid device ID are required")
	}
	if len(request.DeviceName) == 0 || len(request.DeviceName) > MaxDeviceNameBytes {
		return MembershipCertificate{}, errors.New("device name must contain between 1 and 96 bytes")
	}
	if len(request.DevicePublicKey) != ed25519.PublicKeySize {
		return MembershipCertificate{}, errors.New("invalid joining-device public key")
	}
	if len(request.ProofSignature) != ed25519.SignatureSize {
		return MembershipCertificate{}, errors.New("invalid proof of device-key possession")
	}

	a.mu.Lock()
	pending, ok := a.pending[request.InvitationID]
	if !ok {
		a.mu.Unlock()
		return MembershipCertificate{}, errors.New("invitation is unknown, expired, or already used")
	}
	if !a.now().Before(pending.expires) {
		delete(a.pending, request.InvitationID)
		a.mu.Unlock()
		return MembershipCertificate{}, errors.New("invitation has expired")
	}

	tokenHash := sha256.Sum256([]byte(request.Token))
	if tokenHash != pending.tokenHash {
		a.mu.Unlock()
		return MembershipCertificate{}, errors.New("invitation token is invalid")
	}
	if !ed25519.Verify(ed25519.PublicKey(request.DevicePublicKey), requestPayload(request.InvitationID, request.ClusterID, request.DeviceID, request.Token), request.ProofSignature) {
		a.mu.Unlock()
		return MembershipCertificate{}, errors.New("joining device proof is invalid")
	}
	// Consume before certificate issuance to make approval one-time even if
	// another request races with this one.
	delete(a.pending, request.InvitationID)
	a.mu.Unlock()

	certificate, authority, err := issueMembershipCertificate(a.clusterID, request.DeviceID, ed25519.PublicKey(request.DevicePublicKey), a.public, a.private, a.now())
	if err != nil {
		return MembershipCertificate{}, err
	}
	return MembershipCertificate{
		ClusterID:      a.clusterID,
		DeviceID:       request.DeviceID,
		CertificateDER: certificate,
		AuthorityDER:   authority,
	}, nil
}

func signingPayload(invitation Invitation) ([]byte, error) {
	payload := struct {
		ID           string    `json:"id"`
		ClusterID    string    `json:"cluster_id"`
		Token        string    `json:"token"`
		CreatedAtUTC time.Time `json:"created_at_utc"`
		ExpiresAtUTC time.Time `json:"expires_at_utc"`
		AuthorityKey []byte    `json:"authority_public_key"`
	}{
		ID: invitation.ID, ClusterID: invitation.ClusterID, Token: invitation.Token,
		CreatedAtUTC: invitation.CreatedAtUTC, ExpiresAtUTC: invitation.ExpiresAtUTC,
		AuthorityKey: invitation.AuthorityKey,
	}
	return json.Marshal(payload)
}

func requestPayload(invitationID, clusterID, deviceID, token string) []byte {
	return []byte(invitationID + "\n" + clusterID + "\n" + deviceID + "\n" + token)
}
