package pairing

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"path/filepath"
	"testing"
	"time"
)

func newDevice(t *testing.T, invitation Invitation, deviceID string) (PairingRequest, ed25519.PublicKey) {
	t.Helper()
	public, private, err := GenerateDeviceIdentity()
	if err != nil { t.Fatal(err) }
	proof, err := BuildProof(invitation, deviceID, private)
	if err != nil { t.Fatal(err) }
	return PairingRequest{
		InvitationID: invitation.ID, ClusterID: invitation.ClusterID, Token: invitation.Token,
		DeviceID: deviceID, DeviceName: "Test computer", DevicePublicKey: public, ProofSignature: proof,
	}, public
}

func TestInvitationSignatureAndTrustVerification(t *testing.T) {
	authority, err := NewAuthority("cluster-test")
	if err != nil { t.Fatal(err) }
	invitation, err := authority.CreateInvitation()
	if err != nil { t.Fatal(err) }
	if err := VerifyInvitation(invitation, authority.PublicKey(), time.Now()); err != nil {
		t.Fatalf("VerifyInvitation() error = %v", err)
	}
	wrongAuthority, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil { t.Fatal(err) }
	if err := VerifyInvitation(invitation, wrongAuthority, time.Now()); err == nil {
		t.Fatal("invitation signed by another authority must be rejected")
	}
	tampered := invitation
	tampered.Token = "tampered-token"
	if err := VerifyInvitation(tampered, authority.PublicKey(), time.Now()); err == nil {
		t.Fatal("tampered invitation must be rejected")
	}
}

func TestPairingRequiresExplicitOwnerApproval(t *testing.T) {
	authority, err := NewAuthority("cluster-test")
	if err != nil { t.Fatal(err) }
	invitation, err := authority.CreateInvitation()
	if err != nil { t.Fatal(err) }
	request, devicePublic := newDevice(t, invitation, "device-test")
	pending, err := authority.RequestPairing(request)
	if err != nil { t.Fatalf("RequestPairing() error = %v", err) }
	if authority.IsDeviceActive("device-test") {
		t.Fatal("device must not be trusted before owner approval")
	}
	list := authority.ListPendingRequests()
	if len(list) != 1 || list[0].RequestID != pending.RequestID {
		t.Fatalf("pending requests = %+v", list)
	}

	result, err := authority.ApprovePending(pending.RequestID)
	if err != nil { t.Fatalf("ApprovePending() error = %v", err) }
	if !authority.IsDeviceActive("device-test") {
		t.Fatal("approved device should be active")
	}
	roots := x509.NewCertPool()
	root, err := x509.ParseCertificate(result.AuthorityDER)
	if err != nil { t.Fatal(err) }
	roots.AddCert(root)
	leaf, err := x509.ParseCertificate(result.CertificateDER)
	if err != nil { t.Fatal(err) }
	if err := leaf.CheckSignatureFrom(root); err != nil { t.Fatalf("membership cert is not signed by authority: %v", err) }
	if !devicePublic.Equal(leaf.PublicKey) { t.Fatal("member cert key does not match joining device key") }

	if _, err := authority.ApprovePending(pending.RequestID); err == nil {
		t.Fatal("approval request must be one-time")
	}
	if err := authority.RevokeDevice("device-test"); err != nil { t.Fatalf("RevokeDevice() error = %v", err) }
	if authority.IsDeviceActive("device-test") { t.Fatal("revoked device must no longer be active") }
}

func TestRejectPendingRequest(t *testing.T) {
	authority, err := NewAuthority("cluster-test")
	if err != nil { t.Fatal(err) }
	invitation, err := authority.CreateInvitation()
	if err != nil { t.Fatal(err) }
	request, _ := newDevice(t, invitation, "device-rejected")
	pending, err := authority.RequestPairing(request)
	if err != nil { t.Fatal(err) }
	if err := authority.RejectPending(pending.RequestID); err != nil { t.Fatal(err) }
	if len(authority.ListPendingRequests()) != 0 { t.Fatal("rejected request must be removed") }
	if authority.IsDeviceActive("device-rejected") { t.Fatal("rejected device must not be active") }
}

func TestExpiredInvitationAndPendingRequest(t *testing.T) {
	authority, err := NewAuthority("cluster-test")
	if err != nil { t.Fatal(err) }
	now := time.Now().UTC()
	authority.now = func() time.Time { return now }
	invitation, err := authority.CreateInvitation()
	if err != nil { t.Fatal(err) }
	authority.now = func() time.Time { return invitation.ExpiresAtUTC.Add(time.Second) }
	request, _ := newDevice(t, invitation, "device-expired")
	if _, err := authority.RequestPairing(request); err == nil { t.Fatal("expired invitation must be rejected") }
}

func TestPersistedAuthorityRetainsPendingInvitationsAndMembership(t *testing.T) {
	dir := t.TempDir()
	private, err := filepath.Abs(filepath.Join(dir, "authority.key"))
	if err != nil { t.Fatal(err) }
	authority, err := NewAuthority("cluster-persist")
	if err != nil { t.Fatal(err) }
	if err := os.WriteFile(private, authority.private, 0o600); err != nil { t.Fatal(err) }
	authority.statePath = private + ".state.json"

	invitation, err := authority.CreateInvitation()
	if err != nil { t.Fatal(err) }
	request, _ := newDevice(t, invitation, "persisted-device")
	pending, err := authority.RequestPairing(request)
	if err != nil { t.Fatal(err) }

	reloaded, err := LoadAuthority("cluster-persist", private)
	if err != nil { t.Fatal(err) }
	if len(reloaded.ListPendingRequests()) != 1 { t.Fatal("pending request was not restored") }
	if _, err := reloaded.ApprovePending(pending.RequestID); err != nil { t.Fatal(err) }

	reloadedAgain, err := LoadAuthority("cluster-persist", private)
	if err != nil { t.Fatal(err) }
	if !reloadedAgain.IsDeviceActive("persisted-device") { t.Fatal("approved membership was not restored") }
	if err := reloadedAgain.RevokeDevice("persisted-device"); err != nil { t.Fatal(err) }

	lastLoad, err := LoadAuthority("cluster-persist", private)
	if err != nil { t.Fatal(err) }
	if lastLoad.IsDeviceActive("persisted-device") { t.Fatal("revocation was not restored") }
}

func TestOwnerPairingAPIRequiresOwnerTokenAndSupportsInvitationAndPendingList(t *testing.T) {
	oldConfig := os.Getenv("XDG_CONFIG_HOME")
	configRoot := t.TempDir()
	if err := os.Setenv("XDG_CONFIG_HOME", configRoot); err != nil { t.Fatal(err) }
	defer os.Setenv("XDG_CONFIG_HOME", oldConfig)

	token := strings.Repeat("e", 64)
	server, err := NewServer(token, "test", inventory.Collect)
	if err != nil { t.Fatal(err) }
	store, err := clusterstate.NewForCurrentUser()
	if err != nil { t.Fatal(err) }
	if _, err := store.Create("Pairing Test"); err != nil { t.Fatal(err) }
	handler := server.authenticated(http.HandlerFunc(server.handlePairing))

	unauthorized := httptest.NewRequest(http.MethodPost, "/v1/pairing/invitations", nil)
	unauthorized.RemoteAddr = "127.0.0.1:53200"
	unauthorizedResponse := httptest.NewRecorder()
	handler.ServeHTTP(unauthorizedResponse, unauthorized)
	if unauthorizedResponse.Code != http.StatusUnauthorized { t.Fatalf("unauthorized status = %d", unauthorizedResponse.Code) }

	create := httptest.NewRequest(http.MethodPost, "/v1/pairing/invitations", nil)
	create.RemoteAddr = "127.0.0.1:53200"
	create.Header.Set("Authorization", "Bearer "+token)
	createResponse := httptest.NewRecorder()
	handler.ServeHTTP(createResponse, create)
	if createResponse.Code != http.StatusOK || !strings.Contains(createResponse.Body.String(), "authority_public_key") {
		t.Fatalf("invitation response = %d %s", createResponse.Code, createResponse.Body.String())
	}

	list := httptest.NewRequest(http.MethodGet, "/v1/pairing/pending", nil)
	list.RemoteAddr = "127.0.0.1:53200"
	list.Header.Set("Authorization", "Bearer "+token)
	listResponse := httptest.NewRecorder()
	handler.ServeHTTP(listResponse, list)
	if listResponse.Code != http.StatusOK || !strings.Contains(listResponse.Body.String(), "\"pending\":[]") {
		t.Fatalf("pending list response = %d %s", listResponse.Code, listResponse.Body.String())
	}
}
