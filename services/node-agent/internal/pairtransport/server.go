package pairtransport

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/artifactstore"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/discovery"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/pairing"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/resources"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/workload"
)

const DefaultPort = 38292

type AuthorityProvider func() (*pairing.Authority, error)

type Server struct {
	hostname string
	port int
	authority AuthorityProvider
	artifacts *artifactstore.Store
	http *http.Server
}

func NewServer(hostname string, port int, authority AuthorityProvider) (*Server, error) {
	hostname = strings.TrimSuffix(strings.TrimSpace(hostname), ".")
	if hostname == "" { return nil, errors.New("hostname is required for the enrollment server") }
	if port < 1 || port > 65535 { return nil, errors.New("enrollment port is invalid") }
	if authority == nil { return nil, errors.New("cluster authority provider is required") }

	artifacts, err := artifactstore.NewForCurrentUser()
	if err != nil { return nil, fmt.Errorf("initialize private artifact storage: %w", err) }
	s := &Server{hostname: hostname, port: port, authority: authority, artifacts: artifacts}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/enroll/request", s.handleEnrollmentRequest)
	mux.HandleFunc("/v1/enroll/status/", s.handleEnrollmentStatus)
	mux.HandleFunc("/v1/peer/health", s.handlePeerHealth)
	mux.HandleFunc("/v1/controller/health", s.handleControllerHealth)
	mux.HandleFunc("/v1/controller/resources", s.handleControllerResources)
	mux.HandleFunc("/v1/controller/compute/policy", s.handleControllerComputePolicy)
	mux.HandleFunc("/v1/controller/tasks/claim", s.handleControllerTaskClaim)
	mux.HandleFunc("/v1/controller/tasks/", s.handleControllerTaskComplete)
	mux.HandleFunc("/v1/controller/artifacts", s.handleControllerArtifacts)
	mux.HandleFunc("/v1/controller/artifacts/", s.handleControllerArtifact)
	mux.HandleFunc("/v1/member/leave", s.handleMemberLeave)
	s.http = &http.Server{
		Handler: mux,
		ReadHeaderTimeout: 4 * time.Second,
		ReadTimeout: 8 * time.Second,
		WriteTimeout: 8 * time.Second,
		IdleTimeout: 30 * time.Second,
		MaxHeaderBytes: 8 << 10,
	}
	return s, nil
}

func (s *Server) tlsConfig() *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		ClientAuth: tls.RequestClientCert,
		GetCertificate: func(_ *tls.ClientHelloInfo) (*tls.Certificate, error) {
			authority, err := s.authority()
			if err != nil { return nil, fmt.Errorf("cluster has not been initialized on this computer") }
			names := []string{s.hostname}
			if !strings.HasSuffix(strings.ToLower(s.hostname), ".local") { names = append(names, s.hostname+".local") }
			if addresses, addressErr := PrivateLANAddresses(); addressErr == nil { names = append(names, addresses...) }
			certificate, err := authority.ServerCertificate(names)
			if err != nil { return nil, err }
			return &certificate, nil
		},
	}
}

func (s *Server) Serve(ctx context.Context) error {
	listeners, addresses, err := listenOnPrivateInterfaces(s.port)
	if err != nil {
		return err
	}
	defer func() {
		for _, listener := range listeners { _ = listener.Close() }
	}()

	clusterID := ""
	if authority, authorityErr := s.authority(); authorityErr == nil {
		clusterID = authority.ClusterID()
	}
	advertisement, advertErr := discovery.Advertise(s.hostname, s.port, clusterID)
	if advertErr == nil {
		defer advertisement.Shutdown()
	}

	errs := make(chan error, len(listeners))
	var wg sync.WaitGroup
	config := s.tlsConfig()
	for _, listener := range listeners {
		wg.Add(1)
		go func(listener net.Listener) {
			defer wg.Done()
			err := s.http.Serve(tls.NewListener(listener, config))
			if errors.Is(err, http.ErrServerClosed) { errs <- nil; return }
			errs <- err
		}(listener)
	}

	var serveErr error
	select {
	case <-ctx.Done():
	case serveErr = <-errs:
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	_ = s.http.Shutdown(shutdownCtx)
	cancel()
	wg.Wait()

	for len(errs) > 0 {
		err := <-errs
		if serveErr == nil && err != nil { serveErr = err }
	}
	if serveErr != nil {
		return serveErr
	}
	if ctx.Err() != nil {
		return nil
	}
	if advertErr != nil {
		fmt.Fprintf(os.Stderr, "HomeCluster: mDNS advertisement unavailable: %v\n", advertErr)
	}
	return fmt.Errorf("HomeCluster enrollment listener stopped unexpectedly on %s", strings.Join(addresses, ", "))
}

func PrivateLANAddresses() ([]string, error) {
	interfaces, err := net.Interfaces()
	if err != nil { return nil, fmt.Errorf("list network interfaces: %w", err) }
	seen := make(map[string]bool)
	addresses := make([]string, 0)
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 { continue }
		ifaceAddresses, err := iface.Addrs()
		if err != nil { continue }
		for _, address := range ifaceAddresses {
			ip, _, err := net.ParseCIDR(address.String())
			if err != nil || ip == nil || !ip.IsPrivate() || ip.IsLinkLocalUnicast() { continue }
			value := ip.String()
			if !seen[value] { seen[value] = true; addresses = append(addresses, value) }
		}
	}
	sort.Slice(addresses, func(i, j int) bool {
		a, b := net.ParseIP(addresses[i]), net.ParseIP(addresses[j])
		if a.To4() != nil && b.To4() == nil { return true }
		if a.To4() == nil && b.To4() != nil { return false }
		return addresses[i] < addresses[j]
	})
	if len(addresses) == 0 { return nil, errors.New("no private LAN address is available") }
	return addresses, nil
}

func listenOnPrivateInterfaces(port int) ([]net.Listener, []string, error) {
	interfaces, err := net.Interfaces()
	if err != nil { return nil, nil, fmt.Errorf("list network interfaces: %w", err) }
	addresses := make([]string, 0)
	seen := make(map[string]bool)
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 { continue }
		ifaceAddresses, err := iface.Addrs()
		if err != nil { continue }
		for _, address := range ifaceAddresses {
			ip, _, err := net.ParseCIDR(address.String())
			if err != nil || ip == nil || !ip.IsPrivate() { continue }
			endpoint := net.JoinHostPort(ip.String(), fmt.Sprint(port))
			if !seen[endpoint] { seen[endpoint] = true; addresses = append(addresses, endpoint) }
		}
	}
	sort.Strings(addresses)
	if len(addresses) == 0 { return nil, nil, errors.New("no private LAN address is available for device pairing") }
	listeners := make([]net.Listener, 0, len(addresses))
	for _, address := range addresses {
		listener, err := net.Listen("tcp", address)
		if err != nil {
			for _, open := range listeners { _ = open.Close() }
			return nil, nil, fmt.Errorf("listen on private LAN address %s: %w", address, err)
		}
		listeners = append(listeners, listener)
	}
	return listeners, addresses, nil
}

func (s *Server) handleEnrollmentRequest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { w.Header().Set("Allow", http.MethodPost); http.Error(w, "method not allowed", http.StatusMethodNotAllowed); return }
	if r.TLS == nil { http.Error(w, "TLS is required", http.StatusUpgradeRequired); return }
	r.Body = http.MaxBytesReader(w, r.Body, 12<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var request pairing.PairingRequest
	if err := decoder.Decode(&request); err != nil { http.Error(w, "invalid pairing request", http.StatusBadRequest); return }
	if err := decoder.Decode(&struct{}{}); err != io.EOF { http.Error(w, "request must contain one JSON object", http.StatusBadRequest); return }
	authority, err := s.authority()
	if err != nil { http.Error(w, "cluster is not initialized on this computer", http.StatusServiceUnavailable); return }
	pending, err := authority.RequestPairing(request)
	if err != nil { http.Error(w, err.Error(), http.StatusForbidden); return }
	w.WriteHeader(http.StatusAccepted)
	writeJSON(w, pending)
}

func (s *Server) handleEnrollmentStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet { w.Header().Set("Allow", http.MethodGet); http.Error(w, "method not allowed", http.StatusMethodNotAllowed); return }
	if r.TLS == nil { http.Error(w, "TLS is required", http.StatusUpgradeRequired); return }
	requestID := strings.TrimPrefix(r.URL.Path, "/v1/enroll/status/")
	if requestID == "" || strings.Contains(requestID, "/") { http.NotFound(w, r); return }
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if token == "" { http.Error(w, "enrollment token required", http.StatusUnauthorized); return }
	authority, err := s.authority()
	if err != nil { http.Error(w, "cluster is not initialized on this computer", http.StatusServiceUnavailable); return }
	status, certificate, err := authority.EnrollmentStatus(requestID, token)
	if err != nil { http.Error(w, err.Error(), http.StatusForbidden); return }
	writeJSON(w, map[string]any{"status": status, "membership": certificate})
}

func (s *Server) handleControllerHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet { w.Header().Set("Allow", http.MethodGet); http.Error(w, "method not allowed", http.StatusMethodNotAllowed); return }
	if r.TLS == nil { http.Error(w, "TLS is required", http.StatusUpgradeRequired); return }
	authority, err := s.authority()
	if err != nil { http.Error(w, "cluster is not initialized on this computer", http.StatusServiceUnavailable); return }
	if len(r.TLS.PeerCertificates) == 0 { http.Error(w, "approved device certificate required", http.StatusUnauthorized); return }
	deviceID, err := authority.VerifyMemberCertificate(r.TLS.PeerCertificates[0].Raw, time.Now())
	if err != nil || !authority.MarkSeen(deviceID) { http.Error(w, "device membership is not active", http.StatusForbidden); return }
	writeJSON(w, map[string]any{"status": "ok", "cluster_id": authority.ClusterID(), "device_id": deviceID, "server_time_utc": time.Now().UTC()})
}


func (s *Server) handleControllerResources(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
		http.Error(w, "approved device certificate required", http.StatusUnauthorized)
		return
	}
	authority, err := s.authority()
	if err != nil {
		http.Error(w, "cluster is not initialized on this computer", http.StatusServiceUnavailable)
		return
	}
	deviceID, err := authority.VerifyMemberCertificate(r.TLS.PeerCertificates[0].Raw, time.Now())
	if err != nil || !authority.MarkSeen(deviceID) {
		http.Error(w, "device membership is not active", http.StatusForbidden)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var snapshot resources.Snapshot
	if err := decoder.Decode(&snapshot); err != nil {
		http.Error(w, "invalid resource report", http.StatusBadRequest)
		return
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		http.Error(w, "resource report must contain one JSON object", http.StatusBadRequest)
		return
	}
	if err := authority.SaveResourceSnapshot(deviceID, snapshot); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}



func (s *Server) handleControllerComputePolicy(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		w.Header().Set("Allow", http.MethodPut)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
		http.Error(w, "approved device certificate required", http.StatusUnauthorized)
		return
	}
	authority, err := s.authority()
	if err != nil {
		http.Error(w, "cluster is not initialized on this computer", http.StatusServiceUnavailable)
		return
	}
	deviceID, err := authority.VerifyMemberCertificate(r.TLS.PeerCertificates[0].Raw, time.Now())
	if err != nil || !authority.MarkSeen(deviceID) {
		http.Error(w, "device membership is not active", http.StatusForbidden)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 2<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var policy workload.Policy
	if err := decoder.Decode(&policy); err != nil {
		http.Error(w, "invalid member compute policy", http.StatusBadRequest)
		return
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		http.Error(w, "compute policy must contain one JSON object", http.StatusBadRequest)
		return
	}
	if err := authority.SetMemberComputePolicy(deviceID, policy); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleControllerTaskClaim(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
		http.Error(w, "approved device certificate required", http.StatusUnauthorized)
		return
	}
	authority, err := s.authority()
	if err != nil {
		http.Error(w, "cluster is not initialized on this computer", http.StatusServiceUnavailable)
		return
	}
	deviceID, err := authority.VerifyMemberCertificate(r.TLS.PeerCertificates[0].Raw, time.Now())
	if err != nil || !authority.MarkSeen(deviceID) {
		http.Error(w, "device membership is not active", http.StatusForbidden)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 2<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var capacity workload.ClaimRequest
	if err := decoder.Decode(&capacity); err != nil {
		http.Error(w, "invalid worker capacity", http.StatusBadRequest)
		return
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		http.Error(w, "worker capacity must contain one JSON object", http.StatusBadRequest)
		return
	}
	task, err := authority.ClaimWorkloadTask(deviceID, capacity)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]any{"task": task})
}

func (s *Server) handleControllerTaskComplete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
		http.Error(w, "approved device certificate required", http.StatusUnauthorized)
		return
	}
	authority, err := s.authority()
	if err != nil {
		http.Error(w, "cluster is not initialized on this computer", http.StatusServiceUnavailable)
		return
	}
	deviceID, err := authority.VerifyMemberCertificate(r.TLS.PeerCertificates[0].Raw, time.Now())
	if err != nil || !authority.MarkSeen(deviceID) {
		http.Error(w, "device membership is not active", http.StatusForbidden)
		return
	}

	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/v1/controller/tasks/"), "/"), "/")
	if len(parts) != 2 || parts[1] != "complete" {
		http.NotFound(w, r)
		return
	}
	if decoded, decodeErr := hex.DecodeString(parts[0]); decodeErr != nil || len(decoded) != 16 {
		http.NotFound(w, r)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, workload.MaxResultBytes+(2<<10))
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var completion workload.Completion
	if err := decoder.Decode(&completion); err != nil {
		http.Error(w, "invalid workload completion", http.StatusBadRequest)
		return
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		http.Error(w, "workload completion must contain one JSON object", http.StatusBadRequest)
		return
	}
	if err := authority.CompleteWorkloadTask(deviceID, parts[0], completion); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}


func (s *Server) authenticatedArtifactMember(r *http.Request) (string, error) {
	if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
		return "", errors.New("approved device certificate required")
	}
	authority, err := s.authority()
	if err != nil {
		return "", errors.New("cluster is not initialized on this computer")
	}
	deviceID, err := authority.VerifyMemberCertificate(r.TLS.PeerCertificates[0].Raw, time.Now())
	if err != nil || !authority.MarkSeen(deviceID) {
		return "", errors.New("device membership is not active")
	}
	return deviceID, nil
}

// handleControllerArtifacts creates manifests and lists artifacts visible to
// the authenticated cluster member. Artifact bytes are uploaded as bounded,
// independently checksummed chunks through handleControllerArtifact.
func (s *Server) handleControllerArtifacts(w http.ResponseWriter, r *http.Request) {
	deviceID, err := s.authenticatedArtifactMember(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodGet:
		manifests, err := s.artifacts.List(deviceID)
		if err != nil {
			http.Error(w, "could not list artifacts", http.StatusInternalServerError)
			return
		}
		complete := make([]artifactstore.Manifest, 0, len(manifests))
		for _, manifest := range manifests {
			if manifest.Complete {
				complete = append(complete, manifest)
			}
		}
		writeJSON(w, map[string]any{"artifacts": complete})
	case http.MethodPost:
		r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		var request artifactstore.ManifestRequest
		if err := decoder.Decode(&request); err != nil {
			http.Error(w, "invalid artifact manifest", http.StatusBadRequest)
			return
		}
		if err := decoder.Decode(&struct{}{}); err != io.EOF {
			http.Error(w, "artifact manifest must contain one JSON object", http.StatusBadRequest)
			return
		}
		manifest, err := s.artifacts.Create(deviceID, request)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusCreated)
		writeJSON(w, manifest)
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleControllerArtifact(w http.ResponseWriter, r *http.Request) {
	deviceID, err := s.authenticatedArtifactMember(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/v1/controller/artifacts/"), "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		http.NotFound(w, r)
		return
	}
	id := parts[0]
	if len(parts) == 1 {
		switch r.Method {
		case http.MethodGet:
			manifest, err := s.artifacts.Get(deviceID, id)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			writeJSON(w, manifest)
		case http.MethodDelete:
			if err := s.artifacts.Delete(deviceID, id); err != nil {
				http.Error(w, err.Error(), http.StatusForbidden)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			w.Header().Set("Allow", "GET, DELETE")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
		return
	}
	if len(parts) == 2 && parts[1] == "complete" {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		manifest, err := s.artifacts.Finalize(deviceID, id)
		if err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		writeJSON(w, manifest)
		return
	}
	if len(parts) != 3 || parts[1] != "chunks" {
		http.NotFound(w, r)
		return
	}
	index, err := strconv.Atoi(parts[2])
	if err != nil || index < 0 {
		http.NotFound(w, r)
		return
	}
	switch r.Method {
	case http.MethodPut:
		if r.ContentLength < 0 {
			http.Error(w, "chunk uploads require a Content-Length header", http.StatusLengthRequired)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, artifactstore.ChunkSize+1)
		if err := s.artifacts.PutChunk(deviceID, id, index, r.ContentLength, r.Body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case http.MethodGet:
		chunk, err := s.artifacts.ReadChunk(deviceID, id, index)
		if err != nil {
			http.Error(w, "artifact chunk is unavailable", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", strconv.Itoa(len(chunk)))
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(chunk)
	default:
		w.Header().Set("Allow", "GET, PUT")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleMemberLeave(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
		http.Error(w, "approved device certificate required", http.StatusUnauthorized)
		return
	}
	authority, err := s.authority()
	if err != nil {
		http.Error(w, "cluster is not initialized on this computer", http.StatusServiceUnavailable)
		return
	}
	deviceID, err := authority.VerifyMemberCertificate(r.TLS.PeerCertificates[0].Raw, time.Now())
	if err != nil {
		http.Error(w, "device membership is not active", http.StatusForbidden)
		return
	}
	if err := authority.RevokeDevice(deviceID); err != nil {
		http.Error(w, "could not revoke device membership", http.StatusConflict)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handlePeerHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet { w.Header().Set("Allow", http.MethodGet); http.Error(w, "method not allowed", http.StatusMethodNotAllowed); return }
	if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 { http.Error(w, "approved device certificate required", http.StatusUnauthorized); return }
	authority, err := s.authority()
	if err != nil { http.Error(w, "cluster is not initialized on this computer", http.StatusServiceUnavailable); return }
	deviceID, err := authority.VerifyMemberCertificate(r.TLS.PeerCertificates[0].Raw, time.Now())
	if err != nil || !authority.MarkSeen(deviceID) { http.Error(w, "device membership is not trusted", http.StatusForbidden); return }
	writeJSON(w, map[string]any{"status": "ok", "device_id": deviceID, "cluster_id": authority.ClusterID()})
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_ = json.NewEncoder(w).Encode(value)
}
