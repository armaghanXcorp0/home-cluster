package pairtransport

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/artifactstore"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/pairing"
)

func artifactTestMember(t *testing.T, authority *pairing.Authority, deviceID string) *x509.Certificate {
	t.Helper()
	invitation, err := authority.CreateInvitation()
	if err != nil { t.Fatal(err) }
	publicKey, privateKey, err := pairing.GenerateDeviceIdentity()
	if err != nil { t.Fatal(err) }
	proof, err := pairing.BuildProof(invitation, deviceID, privateKey)
	if err != nil { t.Fatal(err) }
	pending, err := authority.RequestPairing(pairing.PairingRequest{
		InvitationID: invitation.ID, ClusterID: invitation.ClusterID, Token: invitation.Token,
		DeviceID: deviceID, DeviceName: deviceID,
		DevicePublicKey: publicKey, ProofSignature: proof,
	})
	if err != nil { t.Fatal(err) }
	membership, err := authority.ApprovePending(pending.RequestID)
	if err != nil { t.Fatal(err) }
	leaf, err := x509.ParseCertificate(membership.CertificateDER)
	if err != nil { t.Fatal(err) }
	return leaf
}

func artifactRequest(data []byte, visibility artifactstore.Visibility) artifactstore.ManifestRequest {
	sum := sha256.Sum256(data)
	chunkSum := sha256.Sum256(data)
	return artifactstore.ManifestRequest{
		SHA256: hex.EncodeToString(sum[:]),
		Name: "tiny-model.bin",
		Kind: artifactstore.KindModel,
		Visibility: visibility,
		SizeBytes: int64(len(data)),
		ChunkSHA256: []string{hex.EncodeToString(chunkSum[:])},
	}
}

func TestControllerArtifactTransferRequiresMembershipAndVerifiesChunks(t *testing.T) {
	authority, err := pairing.NewAuthority("artifact-transfer-cluster")
	if err != nil { t.Fatal(err) }
	ownerCert := artifactTestMember(t, authority, "artifact-owner")
	otherCert := artifactTestMember(t, authority, "artifact-reader")
	server, err := NewServer("owner", DefaultPort, func() (*pairing.Authority, error) { return authority, nil })
	if err != nil { t.Fatal(err) }

	data := []byte("verified model data")
	manifestRequest := artifactRequest(data, artifactstore.VisibilityCluster)
	body, err := json.Marshal(manifestRequest)
	if err != nil { t.Fatal(err) }
	request := httptest.NewRequest(http.MethodPost, "/v1/controller/artifacts", bytes.NewReader(body))
	request.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{ownerCert}}
	created := httptest.NewRecorder()
	server.handleControllerArtifacts(created, request)
	if created.Code != http.StatusCreated {
		t.Fatalf("create status=%d body=%s", created.Code, created.Body.String())
	}

	chunkRequest := httptest.NewRequest(http.MethodPut, "/v1/controller/artifacts/"+manifestRequest.SHA256+"/chunks/0", bytes.NewReader(data))
	chunkRequest.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{ownerCert}}
	uploaded := httptest.NewRecorder()
	server.handleControllerArtifact(uploaded, chunkRequest)
	if uploaded.Code != http.StatusNoContent {
		t.Fatalf("chunk upload status=%d body=%s", uploaded.Code, uploaded.Body.String())
	}

	finalizeRequest := httptest.NewRequest(http.MethodPost, "/v1/controller/artifacts/"+manifestRequest.SHA256+"/complete", nil)
	finalizeRequest.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{ownerCert}}
	finalized := httptest.NewRecorder()
	server.handleControllerArtifact(finalized, finalizeRequest)
	if finalized.Code != http.StatusOK {
		t.Fatalf("finalize status=%d body=%s", finalized.Code, finalized.Body.String())
	}

	downloadRequest := httptest.NewRequest(http.MethodGet, "/v1/controller/artifacts/"+manifestRequest.SHA256+"/chunks/0", nil)
	downloadRequest.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{otherCert}}
	downloaded := httptest.NewRecorder()
	server.handleControllerArtifact(downloaded, downloadRequest)
	if downloaded.Code != http.StatusOK || !bytes.Equal(downloaded.Body.Bytes(), data) {
		t.Fatalf("cluster download status=%d body=%q", downloaded.Code, downloaded.Body.Bytes())
	}

	listRequest := httptest.NewRequest(http.MethodGet, "/v1/controller/artifacts", nil)
	listRequest.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{otherCert}}
	listed := httptest.NewRecorder()
	server.handleControllerArtifacts(listed, listRequest)
	if listed.Code != http.StatusOK {
		t.Fatalf("artifact list status=%d body=%s", listed.Code, listed.Body.String())
	}

	if err := authority.RevokeDevice("artifact-reader"); err != nil { t.Fatal(err) }
	revokedRequest := httptest.NewRequest(http.MethodGet, "/v1/controller/artifacts/"+manifestRequest.SHA256, nil)
	revokedRequest.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{otherCert}}
	revoked := httptest.NewRecorder()
	server.handleControllerArtifact(revoked, revokedRequest)
	if revoked.Code != http.StatusForbidden {
		t.Fatalf("revoked member status=%d body=%s", revoked.Code, revoked.Body.String())
	}

	cleanup := httptest.NewRequest(http.MethodDelete, "/v1/controller/artifacts/"+manifestRequest.SHA256, nil)
	cleanup.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{ownerCert}}
	deleted := httptest.NewRecorder()
	server.handleControllerArtifact(deleted, cleanup)
	if deleted.Code != http.StatusNoContent {
		t.Fatalf("owner delete status=%d body=%s", deleted.Code, deleted.Body.String())
	}
}

func TestControllerArtifactEndpointRejectsMissingCertificateAndBadChunk(t *testing.T) {
	authority, err := pairing.NewAuthority("artifact-security-cluster")
	if err != nil { t.Fatal(err) }
	ownerCert := artifactTestMember(t, authority, "artifact-owner")
	server, err := NewServer("owner", DefaultPort, func() (*pairing.Authority, error) { return authority, nil })
	if err != nil { t.Fatal(err) }

	noCertificate := httptest.NewRequest(http.MethodGet, "/v1/controller/artifacts", nil)
	unauthorized := httptest.NewRecorder()
	server.handleControllerArtifacts(unauthorized, noCertificate)
	if unauthorized.Code != http.StatusForbidden {
		t.Fatalf("missing certificate status=%d", unauthorized.Code)
	}

	data := []byte("known bytes")
	manifestRequest := artifactRequest(data, artifactstore.VisibilityPrivate)
	body, _ := json.Marshal(manifestRequest)
	create := httptest.NewRequest(http.MethodPost, "/v1/controller/artifacts", bytes.NewReader(body))
	create.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{ownerCert}}
	created := httptest.NewRecorder()
	server.handleControllerArtifacts(created, create)
	if created.Code != http.StatusCreated { t.Fatalf("create status=%d body=%s", created.Code, created.Body.String()) }

	tampered := httptest.NewRequest(http.MethodPut, "/v1/controller/artifacts/"+manifestRequest.SHA256+"/chunks/0", bytes.NewReader([]byte("tampered bytes")))
	tampered.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{ownerCert}}
	rejected := httptest.NewRecorder()
	server.handleControllerArtifact(rejected, tampered)
	if rejected.Code != http.StatusBadRequest {
		t.Fatalf("tampered chunk status=%d body=%s", rejected.Code, rejected.Body.String())
	}
}
