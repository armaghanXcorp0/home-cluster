package pairtransport

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/pairing"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/discovery"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/securefile"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/resources"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/workload"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/workerprocess"
)

const (
	joinStateFile = "pending-join.json"
	membershipFile = "device-membership.json"
)

type JoinStatus struct {
	Status string `json:"status"`
	RequestID string `json:"request_id,omitempty"`
	ClusterID string `json:"cluster_id,omitempty"`
	DeviceID string `json:"device_id,omitempty"`
	DeviceName string `json:"device_name,omitempty"`
	Membership *pairing.MembershipCertificate `json:"membership,omitempty"`
}

type joinState struct {
	Invitation pairing.Invitation `json:"invitation"`
	RequestID string `json:"request_id"`
	DeviceID string `json:"device_id"`
	DeviceName string `json:"device_name"`
	PrivateKey []byte `json:"device_private_key"`
	SubmittedAt time.Time `json:"submitted_at_utc"`
}

type memberState struct {
	ClusterID string `json:"cluster_id"`
	ShareResources bool `json:"share_resources"`
	ComputePolicy workload.Policy `json:"compute_policy,omitempty"`
	ControllerEndpoint string `json:"controller_endpoint"`
	ControllerEndpoints []string `json:"controller_endpoints,omitempty"`
	ControllerPort int `json:"controller_port"`
	DeviceID string `json:"device_id"`
	DeviceName string `json:"device_name"`
	PrivateKey []byte `json:"device_private_key"`
	CertificateDER []byte `json:"certificate_der"`
	AuthorityDER []byte `json:"authority_der"`
	JoinedAtUTC time.Time `json:"joined_at_utc"`
}

var memberStateMu sync.Mutex

func localConfigDirectory() (string, error) {
	root, err := os.UserConfigDir()
	if err != nil { return "", fmt.Errorf("resolve user configuration directory: %w", err) }
	path := filepath.Join(root, "com.homecluster.desktop")
	if err := os.MkdirAll(path, 0o700); err != nil { return "", fmt.Errorf("create HomeCluster configuration directory: %w", err) }
	return path, nil
}


func readMemberStateFile() (string, string, memberState, error) {
	configDir, err := localConfigDirectory()
	if err != nil { return "", "", memberState{}, err }
	path := filepath.Join(configDir, membershipFile)
	memberStateMu.Lock()
	defer memberStateMu.Unlock()
	info, err := os.Lstat(path)
	if err != nil { return configDir, path, memberState{}, err }
	if !info.Mode().IsRegular() { return configDir, path, memberState{}, errors.New("membership file is not a regular file") }
	if err := securefile.CheckPrivateFile(path, info); err != nil { return configDir, path, memberState{}, err }
	raw, err := os.ReadFile(path)
	if err != nil { return configDir, path, memberState{}, err }
	var member memberState
	if err := json.Unmarshal(raw, &member); err != nil { return configDir, path, memberState{}, errors.New("saved membership file is invalid") }
	if member.ClusterID == "" || member.DeviceID == "" || len(member.PrivateKey) != ed25519.PrivateKeySize {
		return configDir, path, memberState{}, errors.New("saved membership information is incomplete")
	}
	return configDir, path, member, nil
}

func updateMemberStateFile(update func(*memberState) error) (memberState, error) {
	configDir, err := localConfigDirectory()
	if err != nil { return memberState{}, err }
	path := filepath.Join(configDir, membershipFile)

	memberStateMu.Lock()
	defer memberStateMu.Unlock()

	info, err := os.Lstat(path)
	if err != nil { return memberState{}, err }
	if !info.Mode().IsRegular() { return memberState{}, errors.New("membership file is not a regular file") }
	if err := securefile.CheckPrivateFile(path, info); err != nil { return memberState{}, err }
	raw, err := os.ReadFile(path)
	if err != nil { return memberState{}, err }

	var member memberState
	if err := json.Unmarshal(raw, &member); err != nil { return memberState{}, errors.New("saved membership file is invalid") }
	if member.ClusterID == "" || member.DeviceID == "" || len(member.PrivateKey) != ed25519.PrivateKeySize {
		return memberState{}, errors.New("saved membership information is incomplete")
	}
	if err := update(&member); err != nil { return memberState{}, err }
	updated, err := json.MarshalIndent(member, "", "  ")
	if err != nil { return memberState{}, err }
	if err := secureWrite(path, updated); err != nil { return memberState{}, err }
	return member, nil
}

func ResourceSharingState() (enabled bool, isMember bool, err error) {
	_, _, member, err := readMemberStateFile()
	if errors.Is(err, os.ErrNotExist) { return false, false, nil }
	if err != nil { return false, false, err }
	return member.ShareResources, true, nil
}

func SetResourceSharingEnabled(enabled bool) error {
	_, err := updateMemberStateFile(func(member *memberState) error {
		member.ShareResources = enabled
		return nil
	})
	if errors.Is(err, os.ErrNotExist) {
		return errors.New("join a HomeCluster before sharing computer resources")
	}
	return err
}


func ComputePolicyState() (workload.Policy, bool, error) {
	_, _, member, err := readMemberStateFile()
	if errors.Is(err, os.ErrNotExist) {
		return workload.DefaultPolicy(), false, nil
	}
	if err != nil {
		return workload.Policy{}, false, err
	}
	policy := member.ComputePolicy
	if policy.CPUWorkers == 0 {
		policy.CPUWorkers = 1
	}
	if policy.MemoryLimitBytes == 0 {
		policy.MemoryLimitBytes = workload.MinimumMemory
	}
	return policy, true, nil
}

func SetComputePolicy(policy workload.Policy) error {
	if policy.Enabled {
		availability := workerprocess.Availability()
		if !availability.Available {
			return fmt.Errorf("compute sharing cannot be enabled because OS CPU/memory enforcement is unavailable: %s",availability.Note)
		}
	}
	_, err := updateMemberStateFile(func(member *memberState) error {
		if policy.Enabled && (policy.CPUWorkers < 1 || policy.CPUWorkers > 64 || policy.MemoryLimitBytes < workload.MinimumMemory) {
			return errors.New("compute policy is outside the supported CPU or memory limits")
		}
		policy.UpdatedAtUTC = time.Now().UTC()
		member.ComputePolicy = policy
		return nil
	})
	if errors.Is(err, os.ErrNotExist) {
		return errors.New("join a HomeCluster before enabling compute sharing")
	}
	return err
}

type controllerMemberClient struct {
	client *http.Client
	member memberState
	endpoint string
}

func newControllerMemberClient(ctx context.Context) (*controllerMemberClient, error) {
	connection, err := CheckControllerConnection(ctx)
	if err != nil {
		return nil, err
	}
	_, _, member, err := readMemberStateFile()
	if err != nil {
		return nil, err
	}
	root, err := x509.ParseCertificate(member.AuthorityDER)
	if err != nil {
		return nil, errors.New("saved cluster authority certificate is invalid")
	}
	authorityPublic, ok := root.PublicKey.(ed25519.PublicKey)
	if !ok {
		return nil, errors.New("saved cluster authority key is invalid")
	}
	leaf, err := x509.ParseCertificate(member.CertificateDER)
	if err != nil {
		return nil, errors.New("saved membership certificate is invalid")
	}
	if len(member.PrivateKey) != ed25519.PrivateKeySize {
		return nil, errors.New("saved device private key is invalid")
	}
	invitation := pairing.Invitation{
		Endpoint: connection.Endpoint,
		Port: member.ControllerPort,
		AuthorityKey: authorityPublic,
	}
	client, err := newPinnedClient(invitation, connection.Endpoint)
	if err != nil {
		return nil, err
	}
	transport, ok := client.Transport.(*http.Transport)
	if !ok {
		client.CloseIdleConnections()
		return nil, errors.New("pinned controller transport is unavailable")
	}
	transport.TLSClientConfig.Certificates = []tls.Certificate{{
		Certificate: [][]byte{member.CertificateDER, member.AuthorityDER},
		PrivateKey: ed25519.PrivateKey(member.PrivateKey),
		Leaf: leaf,
	}}
	client.Timeout = 20 * time.Second
	return &controllerMemberClient{client: client, member: member, endpoint: connection.Endpoint}, nil
}

func (c *controllerMemberClient) close() {
	if c != nil && c.client != nil {
		c.client.CloseIdleConnections()
	}
}

func (c *controllerMemberClient) request(ctx context.Context, method, path string, body []byte) (*http.Response, error) {
	if c == nil || c.client == nil || !strings.HasPrefix(path, "/v1/controller/") {
		return nil, errors.New("invalid controller workload request")
	}
	target := url.URL{
		Scheme: "https",
		Host: net.JoinHostPort(c.endpoint, fmt.Sprint(c.member.ControllerPort)),
		Path: path,
	}
	request, err := http.NewRequestWithContext(ctx, method, target.String(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if body != nil {
		if strings.Contains(path, "/chunks/") {
			request.Header.Set("Content-Type", "application/octet-stream")
		} else {
			request.Header.Set("Content-Type", "application/json")
		}
	}
	return c.client.Do(request)
}

// RunWorkerOnce claims and executes at most one allow-listed task. It is a
// no-op until the member explicitly enables compute sharing in the desktop UI.
func RunWorkerOnce(ctx context.Context) error {
	policy, isMember, err := ComputePolicyState()
	if err != nil {
		return err
	}
	if !isMember {
		return nil
	}
	controller, err := newControllerMemberClient(ctx)
	if err != nil {
		return err
	}
	defer controller.close()

	// The controller records the opt-in policy itself. It does not trust a
	// member merely because that member possesses an otherwise valid mTLS cert.
	policyBody, err := json.Marshal(policy)
	if err != nil {
		return err
	}
	policyResponse, err := controller.request(ctx, http.MethodPut, "/v1/controller/compute/policy", policyBody)
	if err != nil {
		return fmt.Errorf("synchronize compute contribution policy: %w", err)
	}
	defer policyResponse.Body.Close()
	if policyResponse.StatusCode == http.StatusUnauthorized || policyResponse.StatusCode == http.StatusForbidden {
		return ErrControllerRejected
	}
	if policyResponse.StatusCode != http.StatusNoContent {
		detail, _ := io.ReadAll(io.LimitReader(policyResponse.Body, 2048))
		return fmt.Errorf("controller rejected compute policy (%s): %s", policyResponse.Status, strings.TrimSpace(string(detail)))
	}
	if !policy.Enabled {
		return nil
	}
	if availability := workerprocess.Availability(); !availability.Available {
		return fmt.Errorf("compute worker is paused because OS resource enforcement is unavailable: %s", availability.Note)
	}

	snapshot, err := resources.Collect(ctx)
	if err != nil {
		return fmt.Errorf("inspect worker capacity: %w", err)
	}
	if err := workload.ValidatePolicy(policy, snapshot.CPU.LogicalProcessors, snapshot.Memory.AvailableBytes); err != nil {
		return fmt.Errorf("worker capacity no longer meets its contribution policy: %w", err)
	}

	claimBody, err := json.Marshal(workload.ClaimRequest{
		CPUWorkers: policy.CPUWorkers,
		MemoryLimitBytes: policy.MemoryLimitBytes,
	})
	if err != nil {
		return err
	}
	response, err := controller.request(ctx, http.MethodPost, "/v1/controller/tasks/claim", claimBody)
	if err != nil {
		return fmt.Errorf("claim workload from controller: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
		return ErrControllerRejected
	}
	if response.StatusCode != http.StatusOK {
		detail, _ := io.ReadAll(io.LimitReader(response.Body, 2048))
		return fmt.Errorf("controller rejected workload claim (%s): %s", response.Status, strings.TrimSpace(string(detail)))
	}
	var claim struct {
		Task *workload.Task `json:"task"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, workload.MaxPayloadBytes+(32<<10))).Decode(&claim); err != nil {
		return errors.New("controller returned an invalid workload claim")
	}
	if claim.Task == nil {
		return nil
	}

	result, runErr := workerprocess.Execute(ctx, *claim.Task, policy)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	completion := workload.Completion{Result: result}
	if runErr != nil {
		completion.Error = runErr.Error()
	}
	completionBody, err := json.Marshal(completion)
	if err != nil {
		return err
	}
	completePath := "/v1/controller/tasks/" + url.PathEscape(claim.Task.ID) + "/complete"
	completeResponse, err := controller.request(ctx, http.MethodPost, completePath, completionBody)
	if err != nil {
		return fmt.Errorf("report workload completion: %w", err)
	}
	defer completeResponse.Body.Close()
	if completeResponse.StatusCode == http.StatusUnauthorized || completeResponse.StatusCode == http.StatusForbidden {
		return ErrControllerRejected
	}
	if completeResponse.StatusCode != http.StatusNoContent {
		detail, _ := io.ReadAll(io.LimitReader(completeResponse.Body, 2048))
		return fmt.Errorf("controller rejected workload completion (%s): %s", completeResponse.Status, strings.TrimSpace(string(detail)))
	}
	return nil
}


func RunControllerWorkerOnce(ctx context.Context, authority *pairing.Authority) error {
	if authority == nil {
		return errors.New("controller cluster authority is unavailable")
	}
	policy, configured := authority.ControllerComputePolicyState()
	if !configured || !policy.Enabled {
		return nil
	}
	availability := workerprocess.Availability()
	authority.SetControllerWorkerAvailability(availability.Available)
	if !availability.Available {
		return fmt.Errorf("controller worker is paused because OS resource enforcement is unavailable: %s", availability.Note)
	}
	snapshot, err := resources.Collect(ctx)
	if err != nil {
		return fmt.Errorf("inspect controller worker capacity: %w", err)
	}
	if err := workload.ValidatePolicy(policy, snapshot.CPU.LogicalProcessors, snapshot.Memory.AvailableBytes); err != nil {
		return fmt.Errorf("controller capacity no longer meets its compute policy: %w", err)
	}
	task, err := authority.ClaimControllerWorkloadTask(workload.ClaimRequest{
		CPUWorkers: policy.CPUWorkers,
		MemoryLimitBytes: policy.MemoryLimitBytes,
	})
	if err != nil || task == nil {
		return err
	}
	result, runErr := workerprocess.Execute(ctx, *task, policy)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	completion := workload.Completion{Result: result}
	if runErr != nil {
		completion.Error = runErr.Error()
	}
	return authority.CompleteControllerWorkloadTask(task.ID, completion)
}

func ReportResourcesToController(ctx context.Context) error {
	enabled, isMember, err := ResourceSharingState()
	if err != nil { return err }
	if !isMember || !enabled { return nil }
	_, _, member, err := readMemberStateFile()
	if err != nil { return err }
	if member.ControllerEndpoint == "" || member.ControllerPort < 1 || member.ControllerPort > 65535 {
		return errors.New("saved controller endpoint is incomplete")
	}
	snapshot, err := resources.Collect(ctx)
	if err != nil { return fmt.Errorf("collect local resources: %w", err) }
	body, err := json.Marshal(snapshot)
	if err != nil { return err }
	root, err := x509.ParseCertificate(member.AuthorityDER)
	if err != nil { return errors.New("saved cluster authority certificate is invalid") }
	authorityPublic, ok := root.PublicKey.(ed25519.PublicKey)
	if !ok { return errors.New("saved cluster authority key is invalid") }
	endpoint := member.ControllerEndpoint
	invitation := pairing.Invitation{Endpoint: endpoint, Port: member.ControllerPort, AuthorityKey: authorityPublic}
	client, err := newPinnedClient(invitation, endpoint)
	if err != nil { return err }
	defer client.CloseIdleConnections()
	client.Timeout = 8 * time.Second
	leaf, err := x509.ParseCertificate(member.CertificateDER)
	if err != nil { return errors.New("saved membership certificate is invalid") }
	if len(member.PrivateKey) != ed25519.PrivateKeySize { return errors.New("saved device private key is invalid") }
	clientCertificate := tls.Certificate{
		Certificate: [][]byte{member.CertificateDER, member.AuthorityDER},
		PrivateKey: ed25519.PrivateKey(member.PrivateKey),
		Leaf: leaf,
	}
	client.Transport.(*http.Transport).TLSClientConfig.Certificates = []tls.Certificate{clientCertificate}
	target := url.URL{Scheme: "https", Host: net.JoinHostPort(endpoint, fmt.Sprint(member.ControllerPort)), Path: "/v1/controller/resources"}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, target.String(), bytes.NewReader(body))
	if err != nil { return err }
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil { return fmt.Errorf("send resource report to controller: %w", err) }
	defer response.Body.Close()
	if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden { return ErrControllerRejected }
	if response.StatusCode != http.StatusNoContent { return fmt.Errorf("controller rejected resource report (%s)", response.Status) }
	return nil
}

func secureWrite(path string, raw []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil { return err }
	if _, err := file.Write(raw); err != nil { _ = file.Close(); return err }
	if err := file.Sync(); err != nil { _ = file.Close(); return err }
	if err := file.Close(); err != nil { return err }
	return os.Chmod(path, 0o600)
}

func newPinnedClient(invitation pairing.Invitation, endpoint string) (*http.Client, error) {
	if endpoint == "" || invitation.Port < 1 || invitation.Port > 65535 {
		return nil, errors.New("invitation does not contain a valid enrollment endpoint")
	}
	if ip := net.ParseIP(endpoint); ip != nil {
		if !ip.IsPrivate() { return nil, errors.New("invitation IP endpoint must be private") }
	} else if strings.ContainsAny(endpoint, ":[]/\\ ") || !strings.HasSuffix(strings.ToLower(endpoint), ".local") {
		return nil, errors.New("invitation endpoint must be a private IP or .local hostname")
	}
	expectedAuthority := append(ed25519.PublicKey(nil), invitation.AuthorityKey...)
	tlsConfig := &tls.Config{
		MinVersion: tls.VersionTLS12,
		ServerName: endpoint,
		InsecureSkipVerify: true, // custom verifier pins the chain to the signed invitation key
		VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			return pairing.VerifyServerCertificate(rawCerts, expectedAuthority, endpoint, time.Now())
		},
	}
	transport := &http.Transport{
		TLSClientConfig: tlsConfig,
		Proxy: nil,
		MaxIdleConns: 2,
		IdleConnTimeout: 10 * time.Second,
		TLSHandshakeTimeout: 5 * time.Second,
		ResponseHeaderTimeout: 8 * time.Second,
	}
	return &http.Client{
		Transport: transport,
		Timeout: 10 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
	}, nil
}

func StartJoin(ctx context.Context, invitationJSON, deviceName string) (JoinStatus, error) {
	deviceName = strings.TrimSpace(deviceName)
	if len([]byte(deviceName)) == 0 || len([]byte(deviceName)) > pairing.MaxDeviceNameBytes {
		return JoinStatus{}, errors.New("computer name must contain between 1 and 96 bytes")
	}
	if len(invitationJSON) == 0 || len(invitationJSON) > 16<<10 {
		return JoinStatus{}, errors.New("invitation data is missing or too large")
	}
	var invitation pairing.Invitation
	if err := json.Unmarshal([]byte(invitationJSON), &invitation); err != nil {
		return JoinStatus{}, errors.New("invitation data is not valid HomeCluster JSON")
	}
	if err := pairing.VerifyInvitation(invitation, ed25519.PublicKey(invitation.AuthorityKey), time.Now()); err != nil {
		return JoinStatus{}, fmt.Errorf("invitation verification failed: %w", err)
	}

	configDir, err := localConfigDirectory()
	if err != nil { return JoinStatus{}, err }
	pendingPath := filepath.Join(configDir, joinStateFile)
	if _, err := os.Lstat(pendingPath); err == nil {
		return JoinStatus{}, errors.New("this computer already has a pending HomeCluster join request")
	} else if !errors.Is(err, os.ErrNotExist) {
		return JoinStatus{}, fmt.Errorf("inspect pending join state: %w", err)
	}
	if _, err := os.Lstat(filepath.Join(configDir, membershipFile)); err == nil {
		return JoinStatus{}, errors.New("this computer is already registered as a HomeCluster member")
	} else if !errors.Is(err, os.ErrNotExist) {
		return JoinStatus{}, fmt.Errorf("inspect existing membership: %w", err)
	}

	publicKey, privateKey, err := pairing.GenerateDeviceIdentity()
	if err != nil { return JoinStatus{}, err }
	deviceIDBytes := make([]byte, 16)
	if _, err := rand.Read(deviceIDBytes); err != nil {
		return JoinStatus{}, fmt.Errorf("generate device identity: %w", err)
	}
	deviceID := base64.RawURLEncoding.EncodeToString(deviceIDBytes)
	proof, err := pairing.BuildProof(invitation, deviceID, privateKey)
	if err != nil { return JoinStatus{}, err }

	requestBody, err := json.Marshal(pairing.PairingRequest{
		InvitationID: invitation.ID,
		ClusterID: invitation.ClusterID,
		Token: invitation.Token,
		DeviceID: deviceID,
		DeviceName: deviceName,
		DevicePublicKey: publicKey,
		ProofSignature: proof,
	})
	if err != nil { return JoinStatus{}, err }

	endpoints := append([]string{invitation.Endpoint}, invitation.Endpoints...)
	var response *http.Response
	var client *http.Client
	var usedEndpoint string
	var lastErr error
	for _, candidate := range endpoints {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" { continue }
		client, err = newPinnedClient(invitation, candidate)
		if err != nil { lastErr = err; continue }
		endpointURL := url.URL{
			Scheme: "https",
			Host: net.JoinHostPort(candidate, fmt.Sprint(invitation.Port)),
			Path: "/v1/enroll/request",
		}
		req, requestErr := http.NewRequestWithContext(ctx, http.MethodPost, endpointURL.String(), bytes.NewReader(requestBody))
		if requestErr != nil { client.CloseIdleConnections(); lastErr = requestErr; continue }
		req.Header.Set("Content-Type", "application/json")
		response, err = client.Do(req)
		if err == nil { usedEndpoint = candidate; break }
		client.CloseIdleConnections()
		lastErr = err
	}
	if response == nil {
		if lastErr == nil { lastErr = errors.New("invitation contains no usable LAN endpoints") }
		return JoinStatus{}, fmt.Errorf("could not connect to the invited HomeCluster controller: %w", lastErr)
	}
	defer client.CloseIdleConnections()
	defer response.Body.Close()
	if response.StatusCode != http.StatusAccepted {
		detail, _ := io.ReadAll(io.LimitReader(response.Body, 2048))
		return JoinStatus{}, fmt.Errorf("controller rejected the join request (%s): %s", response.Status, strings.TrimSpace(string(detail)))
	}
	var pending pairing.PendingDevice
	if err := json.NewDecoder(io.LimitReader(response.Body, 8<<10)).Decode(&pending); err != nil {
		return JoinStatus{}, fmt.Errorf("decode join request response: %w", err)
	}
	if pending.RequestID == "" || pending.DeviceID != deviceID {
		return JoinStatus{}, errors.New("controller returned an invalid join request reference")
	}

	state := joinState{
		Invitation: func() pairing.Invitation { invitation.Endpoint = usedEndpoint; return invitation }(),
		RequestID: pending.RequestID,
		DeviceID: deviceID,
		DeviceName: deviceName,
		PrivateKey: append([]byte(nil), privateKey...),
		SubmittedAt: time.Now().UTC(),
	}
	rawState, err := json.MarshalIndent(state, "", "  ")
	if err != nil { return JoinStatus{}, err }
	if err := secureWrite(pendingPath, rawState); err != nil {
		return JoinStatus{}, fmt.Errorf("save pending join state: %w", err)
	}
	return JoinStatus{
		Status: "pending",
		RequestID: pending.RequestID,
		ClusterID: invitation.ClusterID,
		DeviceID: deviceID,
		DeviceName: deviceName,
	}, nil
}

type enrollmentStatusResponse struct {
	Status string `json:"status"`
	Membership *pairing.MembershipCertificate `json:"membership"`
}

func CheckJoin(ctx context.Context) (JoinStatus, error) {
	configDir, err := localConfigDirectory()
	if err != nil { return JoinStatus{}, err }
	pendingPath := filepath.Join(configDir, joinStateFile)
	info, err := os.Lstat(pendingPath)
	if err != nil { return JoinStatus{}, errors.New("there is no pending HomeCluster join request on this computer") }
	if !info.Mode().IsRegular() { return JoinStatus{}, errors.New("pending join state is not a regular file") }
	if err := securefile.CheckPrivateFile(pendingPath, info); err != nil { return JoinStatus{}, err }
	raw, err := os.ReadFile(pendingPath)
	if err != nil { return JoinStatus{}, fmt.Errorf("read pending join state: %w", err) }
	var state joinState
	if err := json.Unmarshal(raw, &state); err != nil { return JoinStatus{}, errors.New("pending join state is invalid") }

	client, err := newPinnedClient(state.Invitation, state.Invitation.Endpoint)
	if err != nil { return JoinStatus{}, err }
	defer client.CloseIdleConnections()
	endpoint := url.URL{
		Scheme: "https",
		Host: net.JoinHostPort(state.Invitation.Endpoint, fmt.Sprint(state.Invitation.Port)),
		Path: "/v1/enroll/status/" + url.PathEscape(state.RequestID),
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil { return JoinStatus{}, err }
	req.Header.Set("Authorization", "Bearer "+state.Invitation.Token)
	response, err := client.Do(req)
	if err != nil { return JoinStatus{}, fmt.Errorf("check owner approval: %w", err) }
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		detail, _ := io.ReadAll(io.LimitReader(response.Body, 2048))
		return JoinStatus{}, fmt.Errorf("controller could not return the join status (%s): %s", response.Status, strings.TrimSpace(string(detail)))
	}
	var result enrollmentStatusResponse
	if err := json.NewDecoder(io.LimitReader(response.Body, 16<<10)).Decode(&result); err != nil {
		return JoinStatus{}, errors.New("controller returned an invalid join status")
	}
	status := JoinStatus{
		Status: result.Status,
		RequestID: state.RequestID,
		ClusterID: state.Invitation.ClusterID,
		DeviceID: state.DeviceID,
		DeviceName: state.DeviceName,
	}
	switch result.Status {
	case "pending":
		return status, nil
	case "approved":
		if result.Membership == nil { return JoinStatus{}, errors.New("controller approval response did not include a membership certificate") }
		if err := persistMembership(configDir, state, *result.Membership); err != nil { return JoinStatus{}, err }
		status.Membership = result.Membership
		status.Status = "joined"
		_ = os.Remove(pendingPath)
		return status, nil
	case "rejected", "expired":
		_ = os.Remove(pendingPath)
		return status, nil
	default:
		return JoinStatus{}, fmt.Errorf("controller returned unknown join status %q", result.Status)
	}
}

func persistMembership(configDir string, state joinState, membership pairing.MembershipCertificate) error {
	if membership.ClusterID != state.Invitation.ClusterID || membership.DeviceID != state.DeviceID {
		return errors.New("membership certificate does not match this join request")
	}
	if len(state.PrivateKey) != ed25519.PrivateKeySize {
		return errors.New("saved device private key is invalid")
	}
	root, err := x509.ParseCertificate(membership.AuthorityDER)
	if err != nil { return fmt.Errorf("parse membership authority certificate: %w", err) }
	rootPublic, ok := root.PublicKey.(ed25519.PublicKey)
	if !ok || !rootPublic.Equal(ed25519.PublicKey(state.Invitation.AuthorityKey)) {
		return errors.New("membership authority does not match the invitation authority")
	}
	leaf, err := x509.ParseCertificate(membership.CertificateDER)
	if err != nil { return fmt.Errorf("parse membership certificate: %w", err) }
	if err := leaf.CheckSignatureFrom(root); err != nil { return fmt.Errorf("verify membership certificate signature: %w", err) }
	if leaf.Subject.CommonName != state.DeviceID {
		return errors.New("membership certificate belongs to another device")
	}
	devicePublic := ed25519.PrivateKey(state.PrivateKey).Public().(ed25519.PublicKey)
	if !devicePublic.Equal(leaf.PublicKey) {
		return errors.New("membership certificate public key does not match this device")
	}
	roots := x509.NewCertPool()
	roots.AddCert(root)
	if _, err := leaf.Verify(x509.VerifyOptions{
		Roots: roots,
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		CurrentTime: time.Now(),
	}); err != nil {
		return fmt.Errorf("verify issued membership certificate: %w", err)
	}
	member := memberState{
		ClusterID: state.Invitation.ClusterID,
		ControllerEndpoint: state.Invitation.Endpoint,
		ControllerEndpoints: append([]string(nil), state.Invitation.Endpoints...),
		ControllerPort: state.Invitation.Port,
		DeviceID: state.DeviceID,
		DeviceName: state.DeviceName,
		PrivateKey: append([]byte(nil), state.PrivateKey...),
		CertificateDER: append([]byte(nil), membership.CertificateDER...),
		AuthorityDER: append([]byte(nil), membership.AuthorityDER...),
		JoinedAtUTC: time.Now().UTC(),
	}
	raw, err := json.MarshalIndent(member, "", "  ")
	if err != nil { return err }
	path := filepath.Join(configDir, membershipFile)
	if err := secureWrite(path, raw); err != nil { return fmt.Errorf("save device membership: %w", err) }
	return nil
}

func LoadMembershipStatus() (JoinStatus, error) {
	configDir, err := localConfigDirectory()
	if err != nil { return JoinStatus{}, err }
	path := filepath.Join(configDir, membershipFile)
	info, err := os.Lstat(path)
	if err != nil { return JoinStatus{}, err }
	if !info.Mode().IsRegular() { return JoinStatus{}, errors.New("membership file is not a regular file") }
	if err := securefile.CheckPrivateFile(path, info); err != nil { return JoinStatus{}, err }
	raw, err := os.ReadFile(path)
	if err != nil { return JoinStatus{}, err }
	var member memberState
	if err := json.Unmarshal(raw, &member); err != nil { return JoinStatus{}, errors.New("saved membership file is invalid") }
	if member.ClusterID == "" || member.DeviceID == "" || len(member.PrivateKey) != ed25519.PrivateKeySize {
		return JoinStatus{}, errors.New("saved membership information is incomplete")
	}
	cert, err := x509.ParseCertificate(member.CertificateDER)
	if err != nil { return JoinStatus{}, errors.New("saved membership certificate is invalid") }
	root, err := x509.ParseCertificate(member.AuthorityDER)
	if err != nil { return JoinStatus{}, errors.New("saved cluster authority certificate is invalid") }
	rootPublic, ok := root.PublicKey.(ed25519.PublicKey)
	if !ok || !ed25519.Verify(rootPublic, cert.RawTBSCertificate, cert.Signature) {
		return JoinStatus{}, errors.New("saved membership certificate signature is invalid")
	}
	devicePublic := ed25519.PrivateKey(member.PrivateKey).Public().(ed25519.PublicKey)
	if !devicePublic.Equal(cert.PublicKey) || cert.Subject.CommonName != member.DeviceID {
		return JoinStatus{}, errors.New("saved membership does not match this device identity")
	}
	return JoinStatus{
		Status: "joined",
		ClusterID: member.ClusterID,
		DeviceID: member.DeviceID,
		DeviceName: member.DeviceName,
	}, nil
}

type ControllerConnection struct {
	Status string `json:"status"`
	ClusterID string `json:"cluster_id"`
	Endpoint string `json:"endpoint"`
	CheckedAtUTC time.Time `json:"checked_at_utc"`
}

var ErrControllerRejected = errors.New("controller rejected this device certificate; the device may have been revoked")

func CheckControllerConnection(ctx context.Context) (ControllerConnection, error) {
	_, path, member, err := readMemberStateFile()
	if err != nil {
		if errors.Is(err, os.ErrNotExist) { return ControllerConnection{}, errors.New("this computer has not joined a HomeCluster") }
		return ControllerConnection{}, err
	}
	if member.ControllerEndpoint == "" || member.ControllerPort < 1 || member.ControllerPort > 65535 {
		return ControllerConnection{}, errors.New("saved controller connection information is incomplete")
	}

	endpoints := make([]string, 0, 12)
	seen := make(map[string]bool)
	addEndpoint := func(value string) {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] || len(endpoints) >= 12 { return }
		if ip := net.ParseIP(value); ip != nil {
			if !ip.IsPrivate() { return }
		} else if !strings.HasSuffix(strings.ToLower(value), ".local") || strings.ContainsAny(value, ":[]/\\ ") {
			return
		}
		seen[value] = true
		endpoints = append(endpoints, value)
	}
	addEndpoint(member.ControllerEndpoint)
	for _, endpoint := range member.ControllerEndpoints { addEndpoint(endpoint) }

	var lastErr error
	for _, endpoint := range endpoints {
		checkCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		result, checkErr := checkControllerAtEndpoint(checkCtx, member, endpoint)
		cancel()
		if checkErr == nil {
			if err := saveControllerEndpoint(path, &member, endpoint); err != nil {
				return ControllerConnection{}, err
			}
			return result, nil
		}
		if errors.Is(checkErr, ErrControllerRejected) {
			if forgetErr := forgetRevokedMembership(path, member); forgetErr != nil {
				return ControllerConnection{}, fmt.Errorf("controller revoked this computer, but its saved membership could not be cleared: %w", forgetErr)
			}
			return ControllerConnection{}, ErrControllerRejected
		}
		lastErr = checkErr
	}

	// DHCP or interface changes can invalidate the old address. Discover
	// candidates again, but only try records advertising this exact cluster ID.
	discoveryCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	candidates, discoverErr := discovery.Browse(discoveryCtx, 2*time.Second)
	cancel()
	if discoverErr == nil {
		for _, candidate := range candidates {
			if candidate.ClusterID != member.ClusterID { continue }
			host := strings.TrimSuffix(strings.TrimSpace(candidate.HostName), ".")
			if host != "" && !strings.HasSuffix(strings.ToLower(host), ".local") { host += ".local" }
			try := []string{host}
			try = append(try, candidate.Addresses...)
			for _, endpoint := range try {
				if endpoint == "" { continue }
				checkCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
				result, checkErr := checkControllerAtEndpoint(checkCtx, member, endpoint)
				cancel()
				if checkErr == nil {
					member.ControllerEndpoints = append([]string(nil), candidate.Addresses...)
					if err := saveControllerEndpoint(path, &member, endpoint); err != nil {
						return ControllerConnection{}, err
					}
					return result, nil
				}
				if errors.Is(checkErr, ErrControllerRejected) {
			if forgetErr := forgetRevokedMembership(path, member); forgetErr != nil {
				return ControllerConnection{}, fmt.Errorf("controller revoked this computer, but its saved membership could not be cleared: %w", forgetErr)
			}
			return ControllerConnection{}, ErrControllerRejected
		}
				lastErr = checkErr
			}
		}
	} else if lastErr == nil {
		lastErr = discoverErr
	}
	if lastErr == nil { lastErr = errors.New("no reachable controller endpoint for this cluster was found") }
	return ControllerConnection{}, fmt.Errorf("controller connection check failed: %w", lastErr)
}

// forgetRevokedMembership removes only the exact protected membership that
// the pinned cluster controller has rejected. A stale local identity must not
// block the user from accepting a fresh invitation.
func forgetRevokedMembership(path string, expected memberState) error {
	memberStateMu.Lock()
	defer memberStateMu.Unlock()

	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) { return nil }
		return err
	}
	if !info.Mode().IsRegular() { return errors.New("membership path is not a regular file") }
	if err := securefile.CheckPrivateFile(path, info); err != nil { return err }

	raw, err := os.ReadFile(path)
	if err != nil { return err }
	var current memberState
	if err := json.Unmarshal(raw, &current); err != nil { return errors.New("saved membership file is invalid") }
	if current.ClusterID != expected.ClusterID || current.DeviceID != expected.DeviceID {
		return errors.New("membership identity changed; refusing to remove another cluster's credentials")
	}
	if len(current.PrivateKey) != ed25519.PrivateKeySize {
		return errors.New("saved membership private key is invalid")
	}
	if err := os.Remove(path); err != nil { return fmt.Errorf("remove revoked membership: %w", err) }
	if directory, openErr := os.Open(filepath.Dir(path)); openErr == nil {
		_ = directory.Sync()
		_ = directory.Close()
	}
	return nil
}

// LeaveCluster asks the pinned controller to revoke this member before local
// membership credentials are removed. Network failure keeps local state intact.
func LeaveCluster(ctx context.Context) error {
	connection, err := CheckControllerConnection(ctx)
	if err != nil { return err }

	_, path, member, err := readMemberStateFile()
	if err != nil { return err }
	root, err := x509.ParseCertificate(member.AuthorityDER)
	if err != nil { return errors.New("saved cluster authority certificate is invalid") }
	authorityPublic, ok := root.PublicKey.(ed25519.PublicKey)
	if !ok { return errors.New("saved cluster authority key is invalid") }
	invitation := pairing.Invitation{Endpoint: connection.Endpoint, Port: member.ControllerPort, AuthorityKey: authorityPublic}
	client, err := newPinnedClient(invitation, connection.Endpoint)
	if err != nil { return err }
	defer client.CloseIdleConnections()

	leaf, err := x509.ParseCertificate(member.CertificateDER)
	if err != nil { return errors.New("saved membership certificate is invalid") }
	if len(member.PrivateKey) != ed25519.PrivateKeySize { return errors.New("saved device private key is invalid") }
	client.Transport.(*http.Transport).TLSClientConfig.Certificates = []tls.Certificate{{
		Certificate: [][]byte{member.CertificateDER, member.AuthorityDER},
		PrivateKey: ed25519.PrivateKey(member.PrivateKey),
		Leaf: leaf,
	}}

	target := url.URL{
		Scheme: "https",
		Host: net.JoinHostPort(connection.Endpoint, fmt.Sprint(member.ControllerPort)),
		Path: "/v1/member/leave",
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, target.String(), nil)
	if err != nil { return err }
	response, err := client.Do(request)
	if err != nil { return fmt.Errorf("ask cluster controller to revoke this membership: %w", err) }
	defer response.Body.Close()
	if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
		if forgetErr := forgetRevokedMembership(path, member); forgetErr != nil { return forgetErr }
		return ErrControllerRejected
	}
	if response.StatusCode != http.StatusNoContent {
		return fmt.Errorf("cluster controller rejected the leave request (%s)", response.Status)
	}
	return forgetRevokedMembership(path, member)
}

func checkControllerAtEndpoint(ctx context.Context, member memberState, endpoint string) (ControllerConnection, error) {
	root, err := x509.ParseCertificate(member.AuthorityDER)
	if err != nil { return ControllerConnection{}, errors.New("saved cluster authority certificate is invalid") }
	authorityPublic, ok := root.PublicKey.(ed25519.PublicKey)
	if !ok { return ControllerConnection{}, errors.New("saved cluster authority key is invalid") }
	invitation := pairing.Invitation{Endpoint: endpoint, Port: member.ControllerPort, AuthorityKey: authorityPublic}
	client, err := newPinnedClient(invitation, endpoint)
	if err != nil { return ControllerConnection{}, err }
	defer client.CloseIdleConnections()

	leaf, err := x509.ParseCertificate(member.CertificateDER)
	if err != nil { return ControllerConnection{}, errors.New("saved membership certificate is invalid") }
	if len(member.PrivateKey) != ed25519.PrivateKeySize { return ControllerConnection{}, errors.New("saved device private key is invalid") }
	clientCert := tls.Certificate{
		Certificate: [][]byte{member.CertificateDER, member.AuthorityDER},
		PrivateKey: ed25519.PrivateKey(member.PrivateKey),
		Leaf: leaf,
	}
	transport := client.Transport.(*http.Transport)
	transport.TLSClientConfig.Certificates = []tls.Certificate{clientCert}
	target := url.URL{
		Scheme: "https",
		Host: net.JoinHostPort(endpoint, fmt.Sprint(member.ControllerPort)),
		Path: "/v1/controller/health",
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil { return ControllerConnection{}, err }
	response, err := client.Do(req)
	if err != nil { return ControllerConnection{}, err }
	defer response.Body.Close()
	if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
		return ControllerConnection{}, fmt.Errorf("%w (%s)", ErrControllerRejected, response.Status)
	}
	if response.StatusCode != http.StatusOK {
		return ControllerConnection{}, fmt.Errorf("controller returned %s", response.Status)
	}
	var result struct { Status string `json:"status"`; ClusterID string `json:"cluster_id"` }
	if err := json.NewDecoder(io.LimitReader(response.Body, 4096)).Decode(&result); err != nil {
		return ControllerConnection{}, errors.New("controller returned invalid health data")
	}
	if result.Status != "ok" || result.ClusterID != member.ClusterID {
		return ControllerConnection{}, errors.New("connected controller identity does not match the saved cluster")
	}
	return ControllerConnection{
		Status: "connected",
		ClusterID: result.ClusterID,
		Endpoint: endpoint,
		CheckedAtUTC: time.Now().UTC(),
	}, nil
}

func saveControllerEndpoint(path string, member *memberState, endpoint string) error {
	if member.ControllerEndpoint == endpoint { return nil }
	configDir, err := localConfigDirectory()
	if err != nil { return err }
	if filepath.Clean(path) != filepath.Join(configDir, membershipFile) {
		return errors.New("membership configuration path changed during reconnect")
	}
	updated, err := updateMemberStateFile(func(current *memberState) error {
		if current.ClusterID != member.ClusterID || current.DeviceID != member.DeviceID {
			return errors.New("membership identity changed during controller reconnect")
		}
		current.ControllerEndpoint = endpoint
		return nil
	})
	if err != nil { return fmt.Errorf("save updated controller address: %w", err) }
	*member = updated
	return nil
}
