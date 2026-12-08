package pairing

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/resources"
)

const (
	InvitationLifetime = 5 * time.Minute
	ApprovalLifetime   = 10 * time.Minute
	MaxDeviceNameBytes = 96
)

type Invitation struct {
	ID           string    `json:"id"`
	ClusterID    string    `json:"cluster_id"`
	Token        string    `json:"token"`
	CreatedAtUTC time.Time `json:"created_at_utc"`
	ExpiresAtUTC time.Time `json:"expires_at_utc"`
	AuthorityKey []byte    `json:"authority_public_key"`
	Signature    []byte    `json:"signature"`
	Endpoint     string    `json:"endpoint,omitempty"`
	Port         int       `json:"port,omitempty"`
	Endpoints    []string  `json:"endpoints,omitempty"`
}

type PairingRequest struct {
	InvitationID    string `json:"invitation_id"`
	ClusterID       string `json:"cluster_id"`
	Token           string `json:"token"`
	DeviceID        string `json:"device_id"`
	DeviceName      string `json:"device_name"`
	DevicePublicKey []byte `json:"device_public_key"`
	ProofSignature  []byte `json:"proof_signature"`
}

type MembershipCertificate struct {
	ClusterID      string `json:"cluster_id"`
	DeviceID       string `json:"device_id"`
	CertificateDER []byte `json:"certificate_der"`
	AuthorityDER   []byte `json:"authority_der"`
}

type MemberDevice struct {
	DeviceID string `json:"device_id"`
	DeviceName string `json:"device_name"`
	Status string `json:"status"`
	Online bool `json:"online"`
	LastSeenUTC *time.Time `json:"last_seen_utc,omitempty"`
	ResourceSnapshot *resources.Snapshot `json:"resource_snapshot,omitempty"`
}

type PendingDevice struct {
	RequestID    string    `json:"request_id"`
	DeviceID     string    `json:"device_id"`
	DeviceName   string    `json:"device_name"`
	RequestedUTC time.Time `json:"requested_at_utc"`
	ExpiresAtUTC time.Time `json:"expires_at_utc"`
}

type pendingInvitation struct {
	tokenHash [32]byte
	expires   time.Time
}

type completedRequest struct {
	tokenHash [32]byte
	status string
	certificate *MembershipCertificate
	expires time.Time
}

type pendingDeviceRequest struct {
	deviceID        string
	deviceName      string
	devicePublicKey ed25519.PublicKey
	tokenHash       [32]byte
	requestedAt     time.Time
	expires         time.Time
}

type persistedInvitation struct {
	TokenHash string    `json:"token_hash"`
	Expires   time.Time `json:"expires_at_utc"`
}

type persistedRequest struct {
	DeviceID        string    `json:"device_id"`
	DeviceName      string    `json:"device_name"`
	DevicePublicKey []byte    `json:"device_public_key"`
	TokenHash       string    `json:"token_hash"`
	RequestedAt     time.Time `json:"requested_at_utc"`
	Expires         time.Time `json:"expires_at_utc"`
}

type persistedCompleted struct {
	TokenHash string `json:"token_hash"`
	Status string `json:"status"`
	Certificate *MembershipCertificate `json:"certificate,omitempty"`
	Expires time.Time `json:"expires_at_utc"`
}

type persistedState struct {
	PendingInvitations map[string]persistedInvitation     `json:"pending_invitations"`
	PendingRequests    map[string]persistedRequest        `json:"pending_requests"`
	Members            map[string]MembershipCertificate  `json:"members"`
	Revoked             map[string]bool                    `json:"revoked"`
	Completed           map[string]persistedCompleted      `json:"completed_requests"`
	ResourceSnapshots  map[string]resources.Snapshot     `json:"resource_snapshots,omitempty"`
	MemberNames map[string]string `json:"member_names,omitempty"`
}

type Authority struct {
	mu             sync.Mutex
	clusterID      string
	private        ed25519.PrivateKey
	public         ed25519.PublicKey
	pending        map[string]pendingInvitation
	pendingRequest map[string]pendingDeviceRequest
	completed      map[string]completedRequest
	members        map[string]MembershipCertificate
	revoked        map[string]bool
	lastSeen       map[string]time.Time
	resourceSnapshots map[string]resources.Snapshot
	memberNames map[string]string
	statePath      string
	now            func() time.Time
}

func NewAuthority(clusterID string) (*Authority, error) {
	if clusterID == "" || len(clusterID) > 128 {
		return nil, errors.New("cluster ID must contain between 1 and 128 characters")
	}
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate cluster authority key: %w", err)
	}
	return newAuthority(clusterID, privateKey), nil
}

func newAuthority(clusterID string, privateKey ed25519.PrivateKey) *Authority {
	privateCopy := append(ed25519.PrivateKey(nil), privateKey...)
	public := append(ed25519.PublicKey(nil), privateCopy.Public().(ed25519.PublicKey)...)
	return &Authority{
		clusterID:      clusterID,
		private:        privateCopy,
		public:         public,
		pending:        make(map[string]pendingInvitation),
		pendingRequest: make(map[string]pendingDeviceRequest),
		completed:      make(map[string]completedRequest),
		members:        make(map[string]MembershipCertificate),
		revoked:        make(map[string]bool),
		lastSeen:       make(map[string]time.Time),
		resourceSnapshots: make(map[string]resources.Snapshot),
		memberNames: make(map[string]string),
		now:            time.Now,
	}
}

func (a *Authority) PublicKey() ed25519.PublicKey {
	return append(ed25519.PublicKey(nil), a.public...)
}

// VerifyInvitation confirms the out-of-band invitation was signed by the
// expected cluster authority and is still within its validity window.
func VerifyInvitation(invitation Invitation, expectedAuthority ed25519.PublicKey, now time.Time) error {
	if len(expectedAuthority) != ed25519.PublicKeySize || len(invitation.AuthorityKey) != ed25519.PublicKeySize {
		return errors.New("invitation authority key is invalid")
	}
	if !ed25519.PublicKey(invitation.AuthorityKey).Equal(expectedAuthority) {
		return errors.New("invitation authority does not match the trusted cluster")
	}
	if invitation.ID == "" || invitation.ClusterID == "" || len(invitation.Token) < 32 {
		return errors.New("invitation is incomplete")
	}
	tokenBytes, err := base64.RawURLEncoding.DecodeString(invitation.Token)
	if err != nil || len(tokenBytes) != 32 { return errors.New("invitation token is malformed") }
	if invitation.Endpoint == "" || invitation.Port < 1 || invitation.Port > 65535 || len(invitation.Endpoints) > 16 {
		return errors.New("invitation endpoint is invalid")
	}
	for _, endpoint := range append([]string{invitation.Endpoint}, invitation.Endpoints...) {
		if ip := net.ParseIP(endpoint); ip != nil {
			if !ip.IsPrivate() { return errors.New("invitation contains a non-private IP endpoint") }
		} else if endpoint != strings.TrimSpace(endpoint) || strings.ContainsAny(endpoint, "/\\\\ :") || !strings.HasSuffix(strings.ToLower(endpoint), ".local") {
			return errors.New("invitation contains an invalid local hostname")
		}
	}
	if invitation.CreatedAtUTC.IsZero() || invitation.ExpiresAtUTC.IsZero() || !invitation.CreatedAtUTC.Before(invitation.ExpiresAtUTC) || !now.Before(invitation.ExpiresAtUTC) || invitation.CreatedAtUTC.After(now.Add(time.Minute)) {
		return errors.New("invitation has expired or has an invalid creation time")
	}
	payload, err := signingPayload(invitation)
	if err != nil {
		return err
	}
	if len(invitation.Signature) != ed25519.SignatureSize || !ed25519.Verify(expectedAuthority, payload, invitation.Signature) {
		return errors.New("invitation signature is invalid")
	}
	return nil
}

func GenerateDeviceIdentity() (ed25519.PublicKey, ed25519.PrivateKey, error) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, fmt.Errorf("generate device identity: %w", err)
	}
	return public, private, nil
}

// CreateInvitation returns a short-lived one-time token exactly once. The
// caller must display it to the intended joining user and never log it.
func (a *Authority) CreateInvitation() (Invitation, error) { return a.CreateInvitationAt("controller.local", 38292) }

func (a *Authority) CreateInvitationAt(endpoint string, port int) (Invitation, error) {
	return a.CreateInvitationWithEndpoints(endpoint, nil, port)
}

func (a *Authority) CreateInvitationWithEndpoints(endpoint string, endpoints []string, port int) (Invitation, error) {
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
		Endpoint: endpoint,
		Port: port,
		Endpoints: append([]string(nil), endpoints...),
	}
	payload, err := signingPayload(invitation)
	if err != nil {
		return Invitation{}, err
	}
	invitation.Signature = ed25519.Sign(a.private, payload)

	tokenHash := sha256.Sum256([]byte(invitation.Token))
	a.mu.Lock()
	defer a.mu.Unlock()
	a.pending[invitation.ID] = pendingInvitation{tokenHash: tokenHash, expires: invitation.ExpiresAtUTC}
	if err := a.saveLocked(); err != nil {
		delete(a.pending, invitation.ID)
		return Invitation{}, fmt.Errorf("persist pairing invitation: %w", err)
	}
	return invitation, nil
}

// BuildProof signs the invitation/device binding with the joining device's
// private key. The private key never leaves the joining computer.
func BuildProof(invitation Invitation, deviceID string, privateKey ed25519.PrivateKey) ([]byte, error) {
	if len(privateKey) != ed25519.PrivateKeySize {
		return nil, errors.New("invalid joining-device private key")
	}
	if err := VerifyInvitation(invitation, ed25519.PublicKey(invitation.AuthorityKey), time.Now()); err != nil {
		return nil, err
	}
	if deviceID == "" || len(deviceID) > 128 {
		return nil, errors.New("device ID must contain between 1 and 128 bytes")
	}
	return ed25519.Sign(privateKey, requestPayload(invitation.ID, invitation.ClusterID, deviceID, invitation.Token)), nil
}

// RequestPairing validates the one-time invitation and proof of possession,
// then queues the device for owner approval. It does not issue a certificate.
func (a *Authority) RequestPairing(request PairingRequest) (PendingDevice, error) {
	if request.ClusterID != a.clusterID {
		return PendingDevice{}, errors.New("invitation belongs to another cluster")
	}
	if request.InvitationID == "" || request.DeviceID == "" || len(request.DeviceID) > 128 {
		return PendingDevice{}, errors.New("invitation ID and a valid device ID are required")
	}
	if len(request.DeviceName) == 0 || len(request.DeviceName) > MaxDeviceNameBytes {
		return PendingDevice{}, errors.New("device name must contain between 1 and 96 bytes")
	}
	if len(request.DevicePublicKey) != ed25519.PublicKeySize || len(request.ProofSignature) != ed25519.SignatureSize {
		return PendingDevice{}, errors.New("joining device identity proof is invalid")
	}

	tokenHash := sha256.Sum256([]byte(request.Token))
	a.mu.Lock()
	defer a.mu.Unlock()

	pending, ok := a.pending[request.InvitationID]
	if !ok {
		return PendingDevice{}, errors.New("invitation is unknown, expired, or already used")
	}
	if !a.now().Before(pending.expires) {
		delete(a.pending, request.InvitationID)
		_ = a.saveLocked()
		return PendingDevice{}, errors.New("invitation has expired")
	}
	if tokenHash != pending.tokenHash {
		return PendingDevice{}, errors.New("invitation token is invalid")
	}
	if !ed25519.Verify(ed25519.PublicKey(request.DevicePublicKey), requestPayload(request.InvitationID, request.ClusterID, request.DeviceID, request.Token), request.ProofSignature) {
		return PendingDevice{}, errors.New("joining device proof is invalid")
	}
	if _, exists := a.members[request.DeviceID]; exists && !a.revoked[request.DeviceID] {
		return PendingDevice{}, errors.New("device is already a member of this cluster")
	}
	if a.revoked[request.DeviceID] {
		return PendingDevice{}, errors.New("this device identity was revoked; generate a new device identity before requesting access")
	}

	requestIDBytes := make([]byte, 16)
	if _, err := rand.Read(requestIDBytes); err != nil {
		return PendingDevice{}, fmt.Errorf("generate pairing request ID: %w", err)
	}
	requestID := base64.RawURLEncoding.EncodeToString(requestIDBytes)
	now := a.now().UTC()
	a.pendingRequest[requestID] = pendingDeviceRequest{
		deviceID: request.DeviceID,
		deviceName: request.DeviceName,
		devicePublicKey: append(ed25519.PublicKey(nil), request.DevicePublicKey...),
		tokenHash: tokenHash,
		requestedAt: now,
		expires: now.Add(ApprovalLifetime),
	}
	delete(a.pending, request.InvitationID)
	if err := a.saveLocked(); err != nil {
		delete(a.pendingRequest, requestID)
		a.pending[request.InvitationID] = pending
		return PendingDevice{}, fmt.Errorf("persist pending device approval: %w", err)
	}
	return PendingDevice{
		RequestID: requestID,
		DeviceID: request.DeviceID,
		DeviceName: request.DeviceName,
		RequestedUTC: now,
		ExpiresAtUTC: now.Add(ApprovalLifetime),
	}, nil
}

func (a *Authority) ListPendingRequests() []PendingDevice {
	a.mu.Lock()
	defer a.mu.Unlock()
	result := make([]PendingDevice, 0, len(a.pendingRequest))
	for id, request := range a.pendingRequest {
		if !a.now().Before(request.expires) {
			continue
		}
		result = append(result, PendingDevice{
			RequestID: id,
			DeviceID: request.deviceID,
			DeviceName: request.deviceName,
			RequestedUTC: request.requestedAt,
			ExpiresAtUTC: request.expires,
		})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].RequestedUTC.Before(result[j].RequestedUTC) })
	return result
}

// ApprovePending issues a membership certificate only after a trusted local
// owner explicitly approves the request ID.
func (a *Authority) ApprovePending(requestID string) (MembershipCertificate, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	request, ok := a.pendingRequest[requestID]
	if !ok {
		return MembershipCertificate{}, errors.New("pairing request is unknown or already handled")
	}
	if !a.now().Before(request.expires) {
		delete(a.pendingRequest, requestID)
		_ = a.saveLocked()
		return MembershipCertificate{}, errors.New("pairing request has expired")
	}
	certificate, authorityDER, err := issueMembershipCertificate(a.clusterID, request.deviceID, request.devicePublicKey, a.public, a.private, a.now())
	if err != nil {
		return MembershipCertificate{}, fmt.Errorf("issue membership certificate: %w", err)
	}
	result := MembershipCertificate{
		ClusterID: a.clusterID,
		DeviceID: request.deviceID,
		CertificateDER: certificate,
		AuthorityDER: authorityDER,
	}
	delete(a.pendingRequest, requestID)
	a.completed[requestID] = completedRequest{tokenHash: request.tokenHash, status: "approved", certificate: &result, expires: a.now().Add(ApprovalLifetime)}
	a.members[request.deviceID] = result
	previousName, hadPreviousName := a.memberNames[request.deviceID]
	a.memberNames[request.deviceID] = request.deviceName
	delete(a.revoked, request.deviceID)
	if err := a.saveLocked(); err != nil {
		delete(a.members, request.deviceID)
		if hadPreviousName { a.memberNames[request.deviceID] = previousName } else { delete(a.memberNames, request.deviceID) }
		delete(a.completed, requestID)
		a.pendingRequest[requestID] = request
		return MembershipCertificate{}, fmt.Errorf("persist approved membership: %w", err)
	}
	return result, nil
}

func (a *Authority) RejectPending(requestID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	request, ok := a.pendingRequest[requestID]
	if !ok {
		return errors.New("pairing request is unknown or already handled")
	}
	delete(a.pendingRequest, requestID)
	a.completed[requestID] = completedRequest{tokenHash: request.tokenHash, status: "rejected", expires: a.now().Add(ApprovalLifetime)}
	if err := a.saveLocked(); err != nil {
		delete(a.completed, requestID)
		a.pendingRequest[requestID] = request
		return fmt.Errorf("persist rejected pairing request: %w", err)
	}
	return nil
}

// EnrollmentStatus lets a joining device poll with its one-time invitation
// token. The token is checked with constant-time comparison of its SHA-256 hash.
func (a *Authority) EnrollmentStatus(requestID, token string) (string, *MembershipCertificate, error) {
	hash := sha256.Sum256([]byte(token))
	a.mu.Lock()
	defer a.mu.Unlock()
	if request, ok := a.pendingRequest[requestID]; ok {
		if !a.now().Before(request.expires) {
		delete(a.pendingRequest, requestID)
		_ = a.saveLocked()
		return "expired", nil, nil
	}
		if hash != request.tokenHash { return "", nil, errors.New("enrollment token is invalid") }
		return "pending", nil, nil
	}
	result, ok := a.completed[requestID]
	if !ok || !a.now().Before(result.expires) {
		delete(a.completed, requestID)
		_ = a.saveLocked()
		return "expired", nil, nil
	}
	if hash != result.tokenHash { return "", nil, errors.New("enrollment token is invalid") }
	if result.certificate == nil { return result.status, nil, nil }
	copy := *result.certificate
	copy.CertificateDER = append([]byte(nil), result.certificate.CertificateDER...)
	copy.AuthorityDER = append([]byte(nil), result.certificate.AuthorityDER...)
	return result.status, &copy, nil
}

func (a *Authority) RevokeDevice(deviceID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.members[deviceID]; !ok {
		return errors.New("device is not a current cluster member")
	}
	previous := a.revoked[deviceID]
	lastSeen, hadLastSeen := a.lastSeen[deviceID]
	resourceSnapshot, hadResourceSnapshot := a.resourceSnapshots[deviceID]
	a.revoked[deviceID] = true
	delete(a.lastSeen, deviceID)
	delete(a.resourceSnapshots, deviceID)
	if err := a.saveLocked(); err != nil {
		a.revoked[deviceID] = previous
		if hadLastSeen { a.lastSeen[deviceID] = lastSeen }
		if hadResourceSnapshot { a.resourceSnapshots[deviceID] = resourceSnapshot }
		return fmt.Errorf("persist device revocation: %w", err)
	}
	return nil
}

func (a *Authority) ListMembers() []MemberDevice {
	a.mu.Lock()
	defer a.mu.Unlock()
	result := make([]MemberDevice, 0, len(a.members))
	for id := range a.members {
		status := "active"
		lastSeen, seen := a.lastSeen[id]
		online := seen && a.now().Sub(lastSeen) <= 75*time.Second && !a.revoked[id]
		if a.revoked[id] { status = "revoked" }
		var lastSeenUTC *time.Time
		if seen { value := lastSeen.UTC(); lastSeenUTC = &value }
		deviceName := a.memberNames[id]
		if deviceName == "" { deviceName = id }
		device := MemberDevice{DeviceID: id, DeviceName: deviceName, Status: status, Online: online, LastSeenUTC: lastSeenUTC}
		if snapshot, ok := a.resourceSnapshots[id]; ok && !a.revoked[id] {
			copy := snapshot
			device.ResourceSnapshot = &copy
		}
		result = append(result, device)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].DeviceID < result[j].DeviceID })
	return result
}

func (a *Authority) MarkSeen(deviceID string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, exists := a.members[deviceID]; !exists || a.revoked[deviceID] { return false }
	a.lastSeen[deviceID] = a.now().UTC()
	return true
}

// SaveResourceSnapshot stores fresh telemetry only from an approved, active member.
func (a *Authority) SaveResourceSnapshot(deviceID string, snapshot resources.Snapshot) error {
	if err := resources.ValidateSnapshot(snapshot, a.now()); err != nil {
		return fmt.Errorf("resource report is invalid: %w", err)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, exists := a.members[deviceID]; !exists || a.revoked[deviceID] {
		return errors.New("device membership is not active")
	}
	previous, hadPrevious := a.resourceSnapshots[deviceID]
	a.resourceSnapshots[deviceID] = snapshot
	a.lastSeen[deviceID] = a.now().UTC()
	if err := a.saveLocked(); err != nil {
		if hadPrevious { a.resourceSnapshots[deviceID] = previous } else { delete(a.resourceSnapshots, deviceID) }
		return fmt.Errorf("persist member resource report: %w", err)
	}
	return nil
}

func (a *Authority) IsDeviceActive(deviceID string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	_, exists := a.members[deviceID]
	return exists && !a.revoked[deviceID]
}

// Approve is a trusted in-process convenience for tests and local callers that
// intentionally perform request and approval in one operation. Network APIs
// must use RequestPairing and expose ApprovePending only to the local owner.
func (a *Authority) Approve(request PairingRequest) (MembershipCertificate, error) {
	pending, err := a.RequestPairing(request)
	if err != nil {
		return MembershipCertificate{}, err
	}
	return a.ApprovePending(pending.RequestID)
}

func (a *Authority) saveLocked() error {
	if a.statePath == "" {
		return nil
	}
	state := persistedState{
		PendingInvitations: make(map[string]persistedInvitation, len(a.pending)),
		PendingRequests: make(map[string]persistedRequest, len(a.pendingRequest)),
		Members: make(map[string]MembershipCertificate, len(a.members)),
		Revoked: make(map[string]bool, len(a.revoked)),
		Completed: make(map[string]persistedCompleted, len(a.completed)),
		ResourceSnapshots: make(map[string]resources.Snapshot, len(a.resourceSnapshots)),
		MemberNames: make(map[string]string, len(a.memberNames)),
	}
	for id, invitation := range a.pending {
		state.PendingInvitations[id] = persistedInvitation{
			TokenHash: hex.EncodeToString(invitation.tokenHash[:]),
			Expires: invitation.expires,
		}
	}
	for id, request := range a.pendingRequest {
		state.PendingRequests[id] = persistedRequest{
			DeviceID: request.deviceID,
			DeviceName: request.deviceName,
			DevicePublicKey: append([]byte(nil), request.devicePublicKey...),
			TokenHash: hex.EncodeToString(request.tokenHash[:]),
			RequestedAt: request.requestedAt,
			Expires: request.expires,
		}
	}
	for id, member := range a.members {
		state.Members[id] = member
	}
	for id, name := range a.memberNames {
		if _, exists := a.members[id]; exists { state.MemberNames[id] = name }
	}
	for id, done := range a.completed {
		state.Completed[id] = persistedCompleted{TokenHash: hex.EncodeToString(done.tokenHash[:]), Status: done.status, Certificate: done.certificate, Expires: done.expires}
	}
	for id, revoked := range a.revoked {
		if revoked { state.Revoked[id] = true }
	}
	for id, snapshot := range a.resourceSnapshots {
		if !a.revoked[id] { state.ResourceSnapshots[id] = snapshot }
	}
	raw, err := json.MarshalIndent(state, "", "  ")
	if err != nil { return err }
	if err := os.MkdirAll(filepath.Dir(a.statePath), 0o700); err != nil { return err }
	tmp := a.statePath + ".tmp"
	file, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil { return err }
	if _, err := file.Write(raw); err != nil { _ = file.Close(); _ = os.Remove(tmp); return err }
	if err := file.Sync(); err != nil { _ = file.Close(); _ = os.Remove(tmp); return err }
	if err := file.Close(); err != nil { _ = os.Remove(tmp); return err }
	if err := os.Chmod(tmp, 0o600); err != nil { _ = os.Remove(tmp); return err }
	if err := os.Rename(tmp, a.statePath); err != nil { _ = os.Remove(tmp); return err }
	return nil
}

func signingPayload(invitation Invitation) ([]byte, error) {
	payload := struct {
		ID           string    `json:"id"`
		ClusterID    string    `json:"cluster_id"`
		Token        string    `json:"token"`
		CreatedAtUTC time.Time `json:"created_at_utc"`
		ExpiresAtUTC time.Time `json:"expires_at_utc"`
		AuthorityKey []byte    `json:"authority_public_key"`
		Endpoint     string    `json:"endpoint,omitempty"`
		Port         int       `json:"port,omitempty"`
		Endpoints    []string  `json:"endpoints,omitempty"`
	}{
		ID: invitation.ID,
		ClusterID: invitation.ClusterID,
		Token: invitation.Token,
		CreatedAtUTC: invitation.CreatedAtUTC,
		ExpiresAtUTC: invitation.ExpiresAtUTC,
		AuthorityKey: invitation.AuthorityKey,
		Endpoint: invitation.Endpoint,
		Port: invitation.Port,
		Endpoints: invitation.Endpoints,
	}
	return json.Marshal(payload)
}

func requestPayload(invitationID, clusterID, deviceID, token string) []byte {
	return []byte(invitationID + "\n" + clusterID + "\n" + deviceID + "\n" + token)
}
