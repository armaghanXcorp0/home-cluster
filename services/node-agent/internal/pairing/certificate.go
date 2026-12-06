package pairing

import (
	"crypto/ed25519"
	"crypto/tls"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"net"
	"strings"
	"math/big"
	"time"
)

func issueMembershipCertificate(
	clusterID string,
	deviceID string,
	deviceKey ed25519.PublicKey,
	authorityKey ed25519.PublicKey,
	authorityPrivate ed25519.PrivateKey,
	now time.Time,
) ([]byte, []byte, error) {
	serialLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return nil, nil, err
	}

	authorityTemplate := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "HomeCluster " + clusterID},
		NotBefore:             now.Add(-time.Minute),
		NotAfter:              now.AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	authorityDER, err := x509.CreateCertificate(rand.Reader, authorityTemplate, authorityTemplate, authorityKey, authorityPrivate)
	if err != nil {
		return nil, nil, err
	}
	authorityCert, err := x509.ParseCertificate(authorityDER)
	if err != nil {
		return nil, nil, err
	}

	leafSerial, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return nil, nil, err
	}
	leafTemplate := &x509.Certificate{
		SerialNumber: leafSerial,
		Subject:      pkix.Name{CommonName: deviceID},
		NotBefore:    now.Add(-time.Minute),
		NotAfter:     now.AddDate(1, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTemplate, authorityCert, deviceKey, authorityPrivate)
	if err != nil {
		return nil, nil, err
	}
	return leafDER, authorityDER, nil
}

func (a *Authority) ServerCertificate(hostnames []string) (tls.Certificate, error) {
	serverPublic, serverPrivate, err := ed25519.GenerateKey(rand.Reader)
	if err != nil { return tls.Certificate{}, fmt.Errorf("generate enrollment server key: %w", err) }
	now := time.Now().UTC()
	serialLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	caSerial, err := rand.Int(rand.Reader, serialLimit)
	if err != nil { return tls.Certificate{}, err }
	caTemplate := &x509.Certificate{
		SerialNumber: caSerial,
		Subject: pkix.Name{CommonName: "HomeCluster " + a.clusterID},
		NotBefore: now.Add(-time.Minute),
		NotAfter: now.AddDate(5, 0, 0),
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA: true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, a.public, a.private)
	if err != nil { return tls.Certificate{}, fmt.Errorf("create enrollment authority certificate: %w", err) }
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil { return tls.Certificate{}, err }

	dnsNames := make([]string, 0, len(hostnames)*2)
	for _, host := range hostnames {
		host = strings.TrimSuffix(strings.TrimSpace(host), ".")
		if host == "" { continue }
		if ip := net.ParseIP(host); ip == nil {
			dnsNames = append(dnsNames, host)
			if !strings.HasSuffix(strings.ToLower(host), ".local") { dnsNames = append(dnsNames, host+".local") }
		}
	}
	leafSerial, err := rand.Int(rand.Reader, serialLimit)
	if err != nil { return tls.Certificate{}, err }
	leafTemplate := &x509.Certificate{
		SerialNumber: leafSerial,
		Subject: pkix.Name{CommonName: "HomeCluster Enrollment " + a.clusterID},
		NotBefore: now.Add(-time.Minute),
		NotAfter: now.Add(24*time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames: dnsNames,
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTemplate, caCert, serverPublic, a.private)
	if err != nil { return tls.Certificate{}, fmt.Errorf("create enrollment server certificate: %w", err) }
	leafCert, err := x509.ParseCertificate(leafDER)
	if err != nil { return tls.Certificate{}, err }
	return tls.Certificate{Certificate: [][]byte{leafDER, caDER}, PrivateKey: serverPrivate, Leaf: leafCert}, nil
}

// VerifyServerCertificate pins the TLS leaf certificate to the public key
// carried by a separately verified, signed HomeCluster invitation.
func VerifyServerCertificate(rawCerts [][]byte, authorityPublic ed25519.PublicKey, serverName string, now time.Time) error {
	if len(rawCerts) < 2 || len(authorityPublic) != ed25519.PublicKeySize {
		return errors.New("server certificate chain or trusted authority key is missing")
	}
	leaf, err := x509.ParseCertificate(rawCerts[0])
	if err != nil {
		return fmt.Errorf("parse enrollment server certificate: %w", err)
	}
	root, err := x509.ParseCertificate(rawCerts[1])
	if err != nil {
		return fmt.Errorf("parse cluster authority certificate: %w", err)
	}
	rootPublic, ok := root.PublicKey.(ed25519.PublicKey)
	if !ok || !rootPublic.Equal(authorityPublic) {
		return errors.New("enrollment authority certificate does not match the trusted invitation key")
	}
	if !root.IsCA || !root.BasicConstraintsValid {
		return errors.New("enrollment authority certificate is not a valid CA")
	}
	if err := root.CheckSignatureFrom(root); err != nil {
		return errors.New("enrollment authority certificate is not self-signed")
	}
	roots := x509.NewCertPool()
	roots.AddCert(root)
	if _, err := leaf.Verify(x509.VerifyOptions{
		Roots: roots,
		DNSName: serverName,
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		CurrentTime: now,
	}); err != nil {
		return fmt.Errorf("enrollment server certificate verification failed: %w", err)
	}
	return nil
}

func (a *Authority) ClusterID() string { return a.clusterID }

func (a *Authority) VerifyMemberCertificate(raw []byte, now time.Time) (string, error) {
	cert, err := x509.ParseCertificate(raw)
	if err != nil { return "", fmt.Errorf("parse member certificate: %w", err) }
	parent := &x509.Certificate{
		PublicKey: a.public,
		IsCA: true,
		BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	if err := x509.CheckSignature(cert.SignatureAlgorithm, cert.RawTBSCertificate, cert.Signature, a.public); err != nil { return "", errors.New("member certificate is not signed by this cluster authority") }
	if now.Before(cert.NotBefore) || now.After(cert.NotAfter) { return "", errors.New("member certificate has expired or is not yet valid") }
	deviceID := cert.Subject.CommonName
	if deviceID == "" || !a.IsDeviceActive(deviceID) { return "", errors.New("device membership is not active") }
	clientAuth := false
	for _, usage := range cert.ExtKeyUsage { if usage == x509.ExtKeyUsageClientAuth { clientAuth = true; break } }
	if !clientAuth { return "", errors.New("member certificate is not valid for client authentication") }
	return deviceID, nil
}
