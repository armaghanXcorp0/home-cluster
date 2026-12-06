package pairing

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"testing"
	"time"
)

func TestInvitationApprovalIssuesVerifiableCertificateAndConsumesToken(t *testing.T) {
	authority, err := NewAuthority("cluster-test")
	if err != nil {
		t.Fatal(err)
	}
	invitation, err := authority.CreateInvitation()
	if err != nil {
		t.Fatal(err)
	}
	devicePublic, devicePrivate, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := BuildProof(invitation, "device-test", devicePrivate)
	if err != nil {
		t.Fatal(err)
	}

	result, err := authority.Approve(PairingRequest{
		InvitationID: invitation.ID,
		ClusterID: invitation.ClusterID,
		Token: invitation.Token,
		DeviceID: "device-test",
		DeviceName: "Test computer",
		DevicePublicKey: devicePublic,
		ProofSignature: proof,
	})
	if err != nil {
		t.Fatalf("Approve() error = %v", err)
	}

	roots := x509.NewCertPool()
	root, err := x509.ParseCertificate(result.AuthorityDER)
	if err != nil {
		t.Fatal(err)
	}
	roots.AddCert(root)
	leaf, err := x509.ParseCertificate(result.CertificateDER)
	if err != nil {
		t.Fatal(err)
	}
	if err := leaf.CheckSignatureFrom(root); err != nil {
		t.Fatalf("membership cert is not signed by cluster authority: %v", err)
	}
	if leaf.Subject.CommonName != "device-test" {
		t.Fatalf("certificate device ID = %q", leaf.Subject.CommonName)
	}
	if !devicePublic.Equal(leaf.PublicKey) {
		t.Fatal("certificate public key does not match joining device key")
	}
	if _, err := leaf.Verify(x509.VerifyOptions{
		Roots: roots,
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		CurrentTime: time.Now(),
	}); err != nil {
		t.Fatalf("certificate verification failed: %v", err)
	}

	_, err = authority.Approve(PairingRequest{
		InvitationID: invitation.ID,
		ClusterID: invitation.ClusterID,
		Token: invitation.Token,
		DeviceID: "device-test",
		DeviceName: "Test computer",
		DevicePublicKey: devicePublic,
		ProofSignature: proof,
	})
	if err == nil {
		t.Fatal("replayed invitation must be rejected")
	}
}

func TestInvitationRejectsWrongTokenAndWrongProof(t *testing.T) {
	authority, err := NewAuthority("cluster-test")
	if err != nil {
		t.Fatal(err)
	}
	invitation, err := authority.CreateInvitation()
	if err != nil {
		t.Fatal(err)
	}
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := BuildProof(invitation, "device-1", privateKey)
	if err != nil {
		t.Fatal(err)
	}

	request := PairingRequest{
		InvitationID: invitation.ID,
		ClusterID: invitation.ClusterID,
		Token: "wrong-token",
		DeviceID: "device-1",
		DeviceName: "Computer",
		DevicePublicKey: publicKey,
		ProofSignature: proof,
	}
	if _, err := authority.Approve(request); err == nil {
		t.Fatal("wrong token must be rejected")
	}

	request.Token = invitation.Token
	request.ProofSignature = make([]byte, ed25519.SignatureSize)
	if _, err := authority.Approve(request); err == nil {
		t.Fatal("wrong device proof must be rejected")
	}
}

func TestInvitationExpires(t *testing.T) {
	authority, err := NewAuthority("cluster-test")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	authority.now = func() time.Time { return now }
	invitation, err := authority.CreateInvitation()
	if err != nil {
		t.Fatal(err)
	}
	authority.now = func() time.Time { return invitation.ExpiresAtUTC.Add(time.Second) }

	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := BuildProof(invitation, "device-expired", privateKey)
	if err != nil {
		t.Fatal(err)
	}
	_, err = authority.Approve(PairingRequest{
		InvitationID: invitation.ID,
		ClusterID: invitation.ClusterID,
		Token: invitation.Token,
		DeviceID: "device-expired",
		DeviceName: "Expired computer",
		DevicePublicKey: publicKey,
		ProofSignature: proof,
	})
	if err == nil {
		t.Fatal("expired invitation must be rejected")
	}
}
