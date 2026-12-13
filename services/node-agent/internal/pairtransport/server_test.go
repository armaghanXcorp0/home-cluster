package pairtransport

import (
	"bytes"
	"crypto/ed25519"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/pairing"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/resources"
)

func TestEnrollmentRequestWaitsForOwnerApproval(t *testing.T) {
	authority, err := pairing.NewAuthority("transport-cluster")
	if err != nil { t.Fatal(err) }
	invitation, err := authority.CreateInvitationAt("owner.local", DefaultPort)
	if err != nil { t.Fatal(err) }
	publicKey, privateKey, err := pairing.GenerateDeviceIdentity()
	if err != nil { t.Fatal(err) }
	proof, err := pairing.BuildProof(invitation, "joining-device", privateKey)
	if err != nil { t.Fatal(err) }

	server, err := NewServer("owner", DefaultPort, func() (*pairing.Authority, error) { return authority, nil })
	if err != nil { t.Fatal(err) }

	requestBody, err := json.Marshal(pairing.PairingRequest{
		InvitationID: invitation.ID, ClusterID: invitation.ClusterID, Token: invitation.Token,
		DeviceID: "joining-device", DeviceName: "Joining computer",
		DevicePublicKey: publicKey, ProofSignature: proof,
	})
	if err != nil { t.Fatal(err) }

	req := httptest.NewRequest(http.MethodPost, "/v1/enroll/request", bytes.NewReader(requestBody))
	req.TLS = &tls.ConnectionState{Version: tls.VersionTLS13}
	response := httptest.NewRecorder()
	server.handleEnrollmentRequest(response, req)
	if response.Code != http.StatusAccepted {
		t.Fatalf("enrollment request status = %d, body %s", response.Code, response.Body.String())
	}

	var pending pairing.PendingDevice
	if err := json.Unmarshal(response.Body.Bytes(), &pending); err != nil { t.Fatal(err) }
	if pending.RequestID == "" || pending.DeviceID != "joining-device" {
		t.Fatalf("unexpected pending request: %+v", pending)
	}
	if authority.IsDeviceActive("joining-device") {
		t.Fatal("joining device must remain untrusted until owner approval")
	}

	status, certificate, err := authority.EnrollmentStatus(pending.RequestID, invitation.Token)
	if err != nil { t.Fatal(err) }
	if status != "pending" || certificate != nil {
		t.Fatalf("pre-approval status = %q, certificate = %v", status, certificate)
	}

	if _, err := authority.ApprovePending(pending.RequestID); err != nil { t.Fatal(err) }
	status, certificate, err = authority.EnrollmentStatus(pending.RequestID, invitation.Token)
	if err != nil { t.Fatal(err) }
	if status != "approved" || certificate == nil || len(certificate.CertificateDER) == 0 {
		t.Fatalf("post-approval status = %q, certificate = %+v", status, certificate)
	}
	if !authority.IsDeviceActive("joining-device") {
		t.Fatal("approved device should become active")
	}
	if _, _, err := authority.EnrollmentStatus(pending.RequestID, "wrong-token"); err == nil {
		t.Fatal("wrong enrollment token must not retrieve issued membership certificate")
	}
}

func TestEnrollmentRequestRequiresTLSAndRejectsBadDeviceProof(t *testing.T) {
	authority, err := pairing.NewAuthority("transport-cluster")
	if err != nil { t.Fatal(err) }
	invitation, err := authority.CreateInvitation()
	if err != nil { t.Fatal(err) }
	server, err := NewServer("owner", DefaultPort, func() (*pairing.Authority, error) { return authority, nil })
	if err != nil { t.Fatal(err) }

	plain := httptest.NewRequest(http.MethodPost, "/v1/enroll/request", bytes.NewReader([]byte("{}")))
	plainResponse := httptest.NewRecorder()
	server.handleEnrollmentRequest(plainResponse, plain)
	if plainResponse.Code != http.StatusUpgradeRequired {
		t.Fatalf("plain HTTP status = %d, want %d", plainResponse.Code, http.StatusUpgradeRequired)
	}

	publicKey, _, err := pairing.GenerateDeviceIdentity()
	if err != nil { t.Fatal(err) }
	badBody, err := json.Marshal(pairing.PairingRequest{
		InvitationID: invitation.ID, ClusterID: invitation.ClusterID, Token: invitation.Token,
		DeviceID: "bad-device", DeviceName: "Bad computer", DevicePublicKey: publicKey,
		ProofSignature: make([]byte, ed25519.SignatureSize),
	})
	if err != nil { t.Fatal(err) }
	req := httptest.NewRequest(http.MethodPost, "/v1/enroll/request", bytes.NewReader(badBody))
	req.TLS = &tls.ConnectionState{Version: tls.VersionTLS13}
	response := httptest.NewRecorder()
	server.handleEnrollmentRequest(response, req)
	if response.Code != http.StatusForbidden {
		t.Fatalf("bad proof status = %d, want %d", response.Code, http.StatusForbidden)
	}
}

func TestMemberHealthRequiresApprovedAndNonRevokedCertificate(t *testing.T) {
	authority, err := pairing.NewAuthority("transport-cluster")
	if err != nil { t.Fatal(err) }
	invitation, err := authority.CreateInvitation()
	if err != nil { t.Fatal(err) }
	publicKey, privateKey, err := pairing.GenerateDeviceIdentity()
	if err != nil { t.Fatal(err) }
	proof, err := pairing.BuildProof(invitation, "health-device", privateKey)
	if err != nil { t.Fatal(err) }
	pending, err := authority.RequestPairing(pairing.PairingRequest{
		InvitationID: invitation.ID, ClusterID: invitation.ClusterID, Token: invitation.Token,
		DeviceID: "health-device", DeviceName: "Health computer",
		DevicePublicKey: publicKey, ProofSignature: proof,
	})
	if err != nil { t.Fatal(err) }
	membership, err := authority.ApprovePending(pending.RequestID)
	if err != nil { t.Fatal(err) }

	server, err := NewServer("owner", DefaultPort, func() (*pairing.Authority, error) { return authority, nil })
	if err != nil { t.Fatal(err) }

	req := httptest.NewRequest(http.MethodGet, "/v1/peer/health", nil)
	req.TLS = &tls.ConnectionState{Version: tls.VersionTLS13}
	unauthorized := httptest.NewRecorder()
	server.handlePeerHealth(unauthorized, req)
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("no-client-cert status = %d", unauthorized.Code)
	}

	cert, err := x509.ParseCertificate(membership.CertificateDER)
	if err != nil { t.Fatal(err) }
	req.TLS.PeerCertificates = []*x509.Certificate{cert}
	authorized := httptest.NewRecorder()
	server.handlePeerHealth(authorized, req)
	if authorized.Code != http.StatusOK {
		t.Fatalf("approved member status = %d, body %s", authorized.Code, authorized.Body.String())
	}

	if err := authority.RevokeDevice("health-device"); err != nil { t.Fatal(err) }
	revoked := httptest.NewRecorder()
	server.handlePeerHealth(revoked, req)
	if revoked.Code != http.StatusForbidden {
		t.Fatalf("revoked member status = %d, body %s", revoked.Code, revoked.Body.String())
	}
}

func TestControllerHealthRequiresApprovedMemberAndRejectsRevokedMember(t *testing.T) {
	authority, err := pairing.NewAuthority("controller-health-cluster")
	if err != nil { t.Fatal(err) }
	invitation, err := authority.CreateInvitation()
	if err != nil { t.Fatal(err) }
	publicKey, privateKey, err := pairing.GenerateDeviceIdentity()
	if err != nil { t.Fatal(err) }
	proof, err := pairing.BuildProof(invitation, "controller-health-device", privateKey)
	if err != nil { t.Fatal(err) }
	pending, err := authority.RequestPairing(pairing.PairingRequest{
		InvitationID: invitation.ID,
		ClusterID: invitation.ClusterID,
		Token: invitation.Token,
		DeviceID: "controller-health-device",
		DeviceName: "Controller health test",
		DevicePublicKey: publicKey,
		ProofSignature: proof,
	})
	if err != nil { t.Fatal(err) }
	membership, err := authority.ApprovePending(pending.RequestID)
	if err != nil { t.Fatal(err) }

	server, err := NewServer("owner", DefaultPort, func() (*pairing.Authority, error) { return authority, nil })
	if err != nil { t.Fatal(err) }
	request := httptest.NewRequest(http.MethodGet, "/v1/controller/health", nil)
	request.TLS = &tls.ConnectionState{Version: tls.VersionTLS13}
	withoutCert := httptest.NewRecorder()
	server.handleControllerHealth(withoutCert, request)
	if withoutCert.Code != http.StatusUnauthorized { t.Fatalf("missing certificate status = %d", withoutCert.Code) }

	leaf, err := x509.ParseCertificate(membership.CertificateDER)
	if err != nil { t.Fatal(err) }
	request.TLS.PeerCertificates = []*x509.Certificate{leaf}
	approved := httptest.NewRecorder()
	server.handleControllerHealth(approved, request)
	if approved.Code != http.StatusOK { t.Fatalf("approved member status = %d, body=%s", approved.Code, approved.Body.String()) }

	if err := authority.RevokeDevice("controller-health-device"); err != nil { t.Fatal(err) }
	revoked := httptest.NewRecorder()
	server.handleControllerHealth(revoked, request)
	if revoked.Code != http.StatusForbidden { t.Fatalf("revoked member status = %d, body=%s", revoked.Code, revoked.Body.String()) }
}

func TestControllerResourceReportRequiresApprovedMemberAndPersistsSnapshot(t *testing.T) {
	authority, err := pairing.NewAuthority("resource-report-cluster")
	if err != nil { t.Fatal(err) }
	invitation, err := authority.CreateInvitation()
	if err != nil { t.Fatal(err) }
	publicKey, privateKey, err := pairing.GenerateDeviceIdentity()
	if err != nil { t.Fatal(err) }
	proof, err := pairing.BuildProof(invitation, "resource-report-device", privateKey)
	if err != nil { t.Fatal(err) }
	pending, err := authority.RequestPairing(pairing.PairingRequest{
		InvitationID: invitation.ID, ClusterID: invitation.ClusterID, Token: invitation.Token,
		DeviceID: "resource-report-device", DeviceName: "Telemetry computer",
		DevicePublicKey: publicKey, ProofSignature: proof,
	})
	if err != nil { t.Fatal(err) }
	membership, err := authority.ApprovePending(pending.RequestID)
	if err != nil { t.Fatal(err) }
	leaf, err := x509.ParseCertificate(membership.CertificateDER)
	if err != nil { t.Fatal(err) }

	server, err := NewServer("owner", DefaultPort, func() (*pairing.Authority, error) { return authority, nil })
	if err != nil { t.Fatal(err) }
	snapshot := resources.Snapshot{
		CollectedAtUTC: time.Now().UTC(),
		CPU: resources.CPUStats{UtilizationPercent: 24.5, LogicalProcessors: 8},
		Memory: resources.MemoryStats{TotalBytes: 16 << 30, AvailableBytes: 10 << 30, UsedBytes: 6 << 30, UsedPercent: 37.5},
		Disks: []resources.DiskStats{{Name: "System", MountPoint: "/", TotalBytes: 1000, FreeBytes: 400, AvailableBytes: 350, UsedBytes: 600, UsedPercent: 60}},
		Network: &resources.NetworkStats{Available: true, InterfaceCount: 1, ReceivedBytes: 1024, SentBytes: 2048},
	}
	body, err := json.Marshal(snapshot)
	if err != nil { t.Fatal(err) }

	noCert := httptest.NewRequest(http.MethodPost, "/v1/controller/resources", bytes.NewReader(body))
	noCert.TLS = &tls.ConnectionState{Version: tls.VersionTLS13}
	noCertResponse := httptest.NewRecorder()
	server.handleControllerResources(noCertResponse, noCert)
	if noCertResponse.Code != http.StatusUnauthorized { t.Fatalf("missing certificate status = %d", noCertResponse.Code) }

	request := httptest.NewRequest(http.MethodPost, "/v1/controller/resources", bytes.NewReader(body))
	request.TLS = &tls.ConnectionState{Version: tls.VersionTLS13, PeerCertificates: []*x509.Certificate{leaf}}
	response := httptest.NewRecorder()
	server.handleControllerResources(response, request)
	if response.Code != http.StatusNoContent { t.Fatalf("resource report status = %d, body = %s", response.Code, response.Body.String()) }

	members := authority.ListMembers()
	if len(members) != 1 || members[0].ResourceSnapshot == nil {
		t.Fatalf("controller did not persist the member resource report: %+v", members)
	}
	if members[0].ResourceSnapshot.Memory.TotalBytes != snapshot.Memory.TotalBytes {
		t.Fatalf("persisted memory total = %d, want %d", members[0].ResourceSnapshot.Memory.TotalBytes, snapshot.Memory.TotalBytes)
	}

	if err := authority.RevokeDevice("resource-report-device"); err != nil { t.Fatal(err) }
	revoked := httptest.NewRecorder()
	server.handleControllerResources(revoked, request)
	if revoked.Code != http.StatusForbidden { t.Fatalf("revoked report status = %d, want %d", revoked.Code, http.StatusForbidden) }
	if members = authority.ListMembers(); len(members) != 1 || members[0].ResourceSnapshot != nil {
		t.Fatalf("revocation must clear stored resource telemetry: %+v", members)
	}
}


func TestMemberLeaveRequiresApprovedCertificateAndRevokesMembership(t *testing.T) {
	authority, err := pairing.NewAuthority("member-leave-cluster")
	if err != nil { t.Fatal(err) }
	invitation, err := authority.CreateInvitation()
	if err != nil { t.Fatal(err) }
	publicKey, privateKey, err := pairing.GenerateDeviceIdentity()
	if err != nil { t.Fatal(err) }
	proof, err := pairing.BuildProof(invitation, "leave-device", privateKey)
	if err != nil { t.Fatal(err) }
	pending, err := authority.RequestPairing(pairing.PairingRequest{
		InvitationID: invitation.ID,
		ClusterID: invitation.ClusterID,
		Token: invitation.Token,
		DeviceID: "leave-device",
		DeviceName: "Leaving computer",
		DevicePublicKey: publicKey,
		ProofSignature: proof,
	})
	if err != nil { t.Fatal(err) }
	membership, err := authority.ApprovePending(pending.RequestID)
	if err != nil { t.Fatal(err) }
	leaf, err := x509.ParseCertificate(membership.CertificateDER)
	if err != nil { t.Fatal(err) }

	server, err := NewServer("owner", DefaultPort, func() (*pairing.Authority, error) { return authority, nil })
	if err != nil { t.Fatal(err) }

	unauthorized := httptest.NewRequest(http.MethodPost, "/v1/member/leave", nil)
	unauthorized.TLS = &tls.ConnectionState{Version: tls.VersionTLS13}
	unauthorizedResponse := httptest.NewRecorder()
	server.handleMemberLeave(unauthorizedResponse, unauthorized)
	if unauthorizedResponse.Code != http.StatusUnauthorized {
		t.Fatalf("missing client certificate status = %d, want %d", unauthorizedResponse.Code, http.StatusUnauthorized)
	}
	if !authority.IsDeviceActive("leave-device") {
		t.Fatal("missing certificate must not revoke a member")
	}

	request := httptest.NewRequest(http.MethodPost, "/v1/member/leave", nil)
	request.TLS = &tls.ConnectionState{Version: tls.VersionTLS13, PeerCertificates: []*x509.Certificate{leaf}}
	response := httptest.NewRecorder()
	server.handleMemberLeave(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("approved member leave status = %d, body = %s", response.Code, response.Body.String())
	}
	if authority.IsDeviceActive("leave-device") {
		t.Fatal("successful leave must revoke the member at the controller")
	}

	replay := httptest.NewRecorder()
	server.handleMemberLeave(replay, request)
	if replay.Code != http.StatusForbidden {
		t.Fatalf("revoked member leave retry status = %d, want %d", replay.Code, http.StatusForbidden)
	}
}
