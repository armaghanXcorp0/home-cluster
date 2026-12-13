package pairing

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/workload"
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
	members := authority.ListMembers()
	if len(members) != 1 || members[0].DeviceName != "Test computer" {
		t.Fatalf("approved member display name was not retained: %+v", members)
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
	savedTask, err := reloadedAgain.CreateWorkloadTask(workload.KindMatrixMultiply, json.RawMessage(`{"size":8,"seed":17}`))
	if err != nil { t.Fatalf("create persisted workload: %v", err) }
	persistedMembers := reloadedAgain.ListMembers()
	if len(persistedMembers) != 1 || persistedMembers[0].DeviceName != "Test computer" {
		t.Fatalf("persisted member name was not restored: %+v", persistedMembers)
	}
	if err := reloadedAgain.RevokeDevice("persisted-device"); err != nil { t.Fatal(err) }

	lastLoad, err := LoadAuthority("cluster-persist", private)
	if err != nil { t.Fatal(err) }
	if lastLoad.IsDeviceActive("persisted-device") { t.Fatal("revocation was not restored") }
	persistedTasks := lastLoad.ListWorkloadTasks()
	foundTask := false
	for _, item := range persistedTasks {
		if item.ID == savedTask.ID && item.Status == workload.StatusQueued { foundTask = true }
	}
	if !foundTask { t.Fatalf("persisted workload was not restored: %+v", persistedTasks) }
}


func TestEnrollmentServerCertificateIsPinnedToClusterAuthority(t *testing.T) {
	authority, err := NewAuthority("tls-cluster")
	if err != nil { t.Fatal(err) }

	certificate, err := authority.ServerCertificate([]string{"host-one", "host-one.local"})
	if err != nil { t.Fatalf("ServerCertificate() error = %v", err) }
	rawCerts := certificate.Certificate
	if err := VerifyServerCertificate(rawCerts, authority.PublicKey(), "host-one.local", time.Now()); err != nil {
		t.Fatalf("VerifyServerCertificate() error = %v", err)
	}
	if err := VerifyServerCertificate(rawCerts, authority.PublicKey(), "attacker.local", time.Now()); err == nil {
		t.Fatal("certificate must not authenticate for a different hostname")
	}

	other, err := NewAuthority("other-cluster")
	if err != nil { t.Fatal(err) }
	if err := VerifyServerCertificate(rawCerts, other.PublicKey(), "host-one.local", time.Now()); err == nil {
		t.Fatal("certificate signed by another cluster authority must be rejected")
	}
}

func TestInvitationCarriesSignedEnrollmentEndpoint(t *testing.T) {
	authority, err := NewAuthority("endpoint-cluster")
	if err != nil { t.Fatal(err) }
	invitation, err := authority.CreateInvitationWithEndpoints("host-one.local", []string{"192.168.1.15", "10.0.0.8"}, 38292)
	if err != nil { t.Fatal(err) }
	if invitation.Endpoint != "host-one.local" || invitation.Port != 38292 || len(invitation.Endpoints) != 2 {
		t.Fatalf("unexpected invitation endpoint: %+v", invitation)
	}
	if err := VerifyInvitation(invitation, authority.PublicKey(), time.Now()); err != nil {
		t.Fatalf("signed endpoints should verify: %v", err)
	}
	tampered := invitation
	tampered.Endpoints = []string{"192.168.1.99"}
	if err := VerifyInvitation(tampered, authority.PublicKey(), time.Now()); err == nil {
		t.Fatal("modified invitation fallback address must invalidate signature")
	}
	tampered = invitation
	tampered.Endpoints = []string{"8.8.8.8"}
	if err := VerifyInvitation(tampered, authority.PublicKey(), time.Now()); err == nil {
		t.Fatal("public IP must not be accepted as a private LAN fallback")
	}
	tampered = invitation
	tampered.ExpiresAtUTC = tampered.CreatedAtUTC
	if err := VerifyInvitation(tampered, authority.PublicKey(), time.Now()); err == nil {
		t.Fatal("invitation with a non-positive validity period must be rejected")
	}
}

func TestEnrollmentServerCertificateIncludesPrivateLANIPAddresses(t *testing.T) {
	authority, err := NewAuthority("ip-san-cluster")
	if err != nil { t.Fatal(err) }
	certificate, err := authority.ServerCertificate([]string{"controller.local", "192.168.10.25", "10.0.0.8"})
	if err != nil { t.Fatal(err) }
	if err := VerifyServerCertificate(certificate.Certificate, authority.PublicKey(), "192.168.10.25", time.Now()); err != nil {
		t.Fatalf("private IPv4 SAN should verify: %v", err)
	}
	if err := VerifyServerCertificate(certificate.Certificate, authority.PublicKey(), "10.0.0.8", time.Now()); err != nil {
		t.Fatalf("additional interface IP SAN should verify: %v", err)
	}
	if err := VerifyServerCertificate(certificate.Certificate, authority.PublicKey(), "192.168.10.99", time.Now()); err == nil {
		t.Fatal("unlisted private IP must not verify")
	}
}

func TestMemberHeartbeatOnlineStateAndRevocation(t *testing.T) {
	authority, err := NewAuthority("heartbeat-cluster")
	if err != nil { t.Fatal(err) }
	invitation, err := authority.CreateInvitation()
	if err != nil { t.Fatal(err) }
	publicKey, privateKey, err := GenerateDeviceIdentity()
	if err != nil { t.Fatal(err) }
	proof, err := BuildProof(invitation, "heartbeat-device", privateKey)
	if err != nil { t.Fatal(err) }
	pending, err := authority.RequestPairing(PairingRequest{
		InvitationID: invitation.ID,
		ClusterID: invitation.ClusterID,
		Token: invitation.Token,
		DeviceID: "heartbeat-device",
		DeviceName: "Heartbeat computer",
		DevicePublicKey: publicKey,
		ProofSignature: proof,
	})
	if err != nil { t.Fatal(err) }
	if _, err := authority.ApprovePending(pending.RequestID); err != nil { t.Fatal(err) }

	if !authority.MarkSeen("heartbeat-device") { t.Fatal("approved member heartbeat should be accepted") }
	members := authority.ListMembers()
	if len(members) != 1 || !members[0].Online || members[0].LastSeenUTC == nil {
		t.Fatalf("member should be online after heartbeat: %+v", members)
	}
	if err := authority.RevokeDevice("heartbeat-device"); err != nil { t.Fatal(err) }
	if authority.MarkSeen("heartbeat-device") { t.Fatal("revoked member heartbeat must be rejected") }
	members = authority.ListMembers()
	if len(members) != 1 || members[0].Online || members[0].Status != "revoked" {
		t.Fatalf("revoked member should be offline: %+v", members)
	}
}

func approveWorkloadTestDevice(t *testing.T, authority *Authority, deviceID string) {
	t.Helper()
	invitation, err := authority.CreateInvitation()
	if err != nil { t.Fatal(err) }
	request, _ := newDevice(t, invitation, deviceID)
	pending, err := authority.RequestPairing(request)
	if err != nil { t.Fatal(err) }
	if _, err := authority.ApprovePending(pending.RequestID); err != nil { t.Fatal(err) }
	if err := authority.SetMemberComputePolicy(deviceID, workload.Policy{
		Enabled: true, CPUWorkers: 2, MemoryLimitBytes: 64 << 20,
	}); err != nil { t.Fatal(err) }
}

func TestWorkloadQueueClaimsVerifiesAndCancelsTasks(t *testing.T) {
	authority, err := NewAuthority("workload-cluster")
	if err != nil { t.Fatal(err) }
	approveWorkloadTestDevice(t, authority, "worker-one")

	task, err := authority.CreateWorkloadTask(workload.KindMatrixMultiply, json.RawMessage(`{"size":16,"seed":42}`))
	if err != nil { t.Fatal(err) }
	claimed, err := authority.ClaimWorkloadTask("worker-one", workload.ClaimRequest{
		CPUWorkers: 2, MemoryLimitBytes: 64 << 20,
	})
	if err != nil { t.Fatal(err) }
	if claimed == nil || claimed.ID != task.ID || claimed.Status != workload.StatusRunning || claimed.Attempts != 1 {
		t.Fatalf("unexpected claimed workload: %+v", claimed)
	}

	result, err := workload.Execute(context.Background(), *claimed, workload.Policy{
		Enabled: true, CPUWorkers: 2, MemoryLimitBytes: 64 << 20,
	})
	if err != nil { t.Fatal(err) }
	if err := authority.CompleteWorkloadTask("worker-one", task.ID, workload.Completion{Result: result}); err != nil {
		t.Fatalf("complete verified workload: %v", err)
	}

	tasks := authority.ListWorkloadTasks()
	var completed *workload.Task
	for i := range tasks {
		if tasks[i].ID == task.ID { completed = &tasks[i] }
	}
	if completed == nil || completed.Status != workload.StatusCompleted || len(completed.Result) == 0 {
		t.Fatalf("completed workload was not persisted: %+v", completed)
	}
	var matrixResult workload.MatrixMultiplyResult
	if err := json.Unmarshal(completed.Result, &matrixResult); err != nil { t.Fatal(err) }
	if !matrixResult.Verified { t.Fatal("controller did not preserve verified result") }

	queued, err := authority.CreateWorkloadTask(workload.KindMatrixMultiply, json.RawMessage(`{"size":8,"seed":1}`))
	if err != nil { t.Fatal(err) }
	if err := authority.CancelWorkloadTask(queued.ID); err != nil { t.Fatal(err) }
	for _, item := range authority.ListWorkloadTasks() {
		if item.ID == queued.ID && item.Status != workload.StatusCancelled {
			t.Fatalf("queued task cancellation status = %q", item.Status)
		}
	}
}

func TestWorkloadTaskIsRequeuedAfterLeaseExpires(t *testing.T) {
	authority, err := NewAuthority("lease-cluster")
	if err != nil { t.Fatal(err) }
	now := time.Now().UTC()
	authority.now = func() time.Time { return now }
	approveWorkloadTestDevice(t, authority, "worker-one")
	approveWorkloadTestDevice(t, authority, "worker-two")

	task, err := authority.CreateWorkloadTask(workload.KindMatrixMultiply, json.RawMessage(`{"size":8,"seed":3}`))
	if err != nil { t.Fatal(err) }
	first, err := authority.ClaimWorkloadTask("worker-one", workload.ClaimRequest{CPUWorkers: 1, MemoryLimitBytes: 64 << 20})
	if err != nil || first == nil { t.Fatalf("first claim = %+v, err=%v", first, err) }
	now = now.Add(workload.LeaseDuration + time.Second)
	second, err := authority.ClaimWorkloadTask("worker-two", workload.ClaimRequest{CPUWorkers: 1, MemoryLimitBytes: 64 << 20})
	if err != nil { t.Fatal(err) }
	if second == nil || second.ID != task.ID || second.AssignedDeviceID != "worker-two" || second.Attempts != 2 {
		t.Fatalf("expired task was not safely reclaimed: %+v", second)
	}
}

func TestRevokingWorkerRequeuesItsActiveTask(t *testing.T) {
	authority, err := NewAuthority("revoke-workload-cluster")
	if err != nil { t.Fatal(err) }
	approveWorkloadTestDevice(t, authority, "worker-one")
	approveWorkloadTestDevice(t, authority, "worker-two")
	task, err := authority.CreateWorkloadTask(workload.KindMatrixMultiply, json.RawMessage(`{"size":8,"seed":9}`))
	if err != nil { t.Fatal(err) }
	claimed, err := authority.ClaimWorkloadTask("worker-one", workload.ClaimRequest{CPUWorkers: 1, MemoryLimitBytes: 64 << 20})
	if err != nil || claimed == nil { t.Fatalf("claim = %+v, err=%v", claimed, err) }
	if err := authority.RevokeDevice("worker-one"); err != nil { t.Fatal(err) }
	reclaimed, err := authority.ClaimWorkloadTask("worker-two", workload.ClaimRequest{CPUWorkers: 1, MemoryLimitBytes: 64 << 20})
	if err != nil { t.Fatal(err) }
	if reclaimed == nil || reclaimed.ID != task.ID || reclaimed.AssignedDeviceID != "worker-two" {
		t.Fatalf("active task was not requeued after revocation: %+v", reclaimed)
	}
}


func TestApprovedMemberCannotClaimWithoutComputeOptIn(t *testing.T) {
	authority, err := NewAuthority("opt-in-cluster")
	if err != nil { t.Fatal(err) }
	invitation, err := authority.CreateInvitation()
	if err != nil { t.Fatal(err) }
	request, _ := newDevice(t, invitation, "not-opted-in")
	pending, err := authority.RequestPairing(request)
	if err != nil { t.Fatal(err) }
	if _, err := authority.ApprovePending(pending.RequestID); err != nil { t.Fatal(err) }
	_, err = authority.ClaimWorkloadTask("not-opted-in", workload.ClaimRequest{
		CPUWorkers: 1, MemoryLimitBytes: 64 << 20,
	})
	if err == nil {
		t.Fatal("approved but non-opted-in member claimed compute work")
	}
}

func TestControllerComputePolicyPersistence(t *testing.T) {
	dir := t.TempDir()
	private := filepath.Join(dir, "authority.key")
	authority, err := NewAuthority("policy-persist-cluster")
	if err != nil { t.Fatal(err) }
	if err := os.WriteFile(private, authority.private, 0o600); err != nil { t.Fatal(err) }
	authority.statePath = private + ".state.json"
	approveWorkloadTestDevice(t, authority, "policy-worker")

	reloaded, err := LoadAuthority("policy-persist-cluster", private)
	if err != nil { t.Fatal(err) }
	task, err := reloaded.CreateWorkloadTask(workload.KindMatrixMultiply, json.RawMessage(`{"size":8,"seed":2}`))
	if err != nil { t.Fatal(err) }
	claimed, err := reloaded.ClaimWorkloadTask("policy-worker", workload.ClaimRequest{
		CPUWorkers: 2, MemoryLimitBytes: 64 << 20,
	})
	if err != nil { t.Fatal(err) }
	if claimed == nil || claimed.ID != task.ID {
		t.Fatalf("persisted compute opt-in was not restored: %+v", claimed)
	}
}


func TestMatrixBatchShardsCanBeClaimedBySeparateWorkers(t *testing.T) {
	authority, err := NewAuthority("distributed-matrix-cluster")
	if err != nil { t.Fatal(err) }
	approveWorkloadTestDevice(t, authority, "matrix-worker-one")
	approveWorkloadTestDevice(t, authority, "matrix-worker-two")
	tasks, err := authority.CreateMatrixBatch(32, 99)
	if err != nil { t.Fatal(err) }
	if len(tasks) != 4 { t.Fatalf("expected four row shards, got %d", len(tasks)) }

	capacity := workload.ClaimRequest{CPUWorkers: 2, MemoryLimitBytes: 64 << 20}
	first, err := authority.ClaimWorkloadTask("matrix-worker-one", capacity)
	if err != nil { t.Fatal(err) }
	second, err := authority.ClaimWorkloadTask("matrix-worker-two", capacity)
	if err != nil { t.Fatal(err) }
	if first == nil || second == nil { t.Fatalf("expected two workers to claim a shard: first=%+v second=%+v", first, second) }
	if first.BatchID != second.BatchID || first.ID == second.ID {
		t.Fatalf("workers did not claim separate tasks from the same batch: %+v / %+v", first, second)
	}
	var firstPayload, secondPayload workload.MatrixMultiplyPayload
	_ = json.Unmarshal(first.Payload, &firstPayload)
	_ = json.Unmarshal(second.Payload, &secondPayload)
	if firstPayload.RowStart == secondPayload.RowStart || firstPayload.RowEnd == secondPayload.RowEnd {
		t.Fatalf("workers were assigned overlapping row ranges: %+v / %+v", firstPayload, secondPayload)
	}
}


func TestControllerHostCanContributeToItsOwnCluster(t *testing.T) {
	authority, err := NewAuthority("controller-worker-cluster")
	if err != nil { t.Fatal(err) }
	policy := workload.Policy{Enabled: true, CPUWorkers: 2, MemoryLimitBytes: 64 << 20}
	if err := authority.SetControllerComputePolicy(policy); err != nil { t.Fatal(err) }

	tasks, err := authority.CreateMatrixBatch(16, 55)
	if err != nil { t.Fatal(err) }
	claimed, err := authority.ClaimControllerWorkloadTask(workload.ClaimRequest{
		CPUWorkers: 2, MemoryLimitBytes: 64 << 20,
	})
	if err != nil || claimed == nil { t.Fatalf("controller failed to claim local work: %+v, %v", claimed, err) }
	if claimed.BatchID != tasks[0].BatchID || !claimed.AssignedController || claimed.AssignedDeviceID != "" {
		t.Fatalf("unexpected controller task assignment: %+v", claimed)
	}
	result, err := workload.Execute(context.Background(), *claimed, policy)
	if err != nil { t.Fatal(err) }
	if err := authority.CompleteControllerWorkloadTask(claimed.ID, workload.Completion{Result: result}); err != nil {
		t.Fatalf("controller host could not complete its task: %v", err)
	}
}

func TestDisablingControllerComputePolicyCancelsRunningTask(t *testing.T) {
	authority, err := NewAuthority("controller-policy-cancel-cluster")
	if err != nil { t.Fatal(err) }
	enabled := workload.Policy{Enabled: true, CPUWorkers: 2, MemoryLimitBytes: 64 << 20}
	disabled := workload.Policy{Enabled: false, CPUWorkers: 2, MemoryLimitBytes: 64 << 20}
	if err := authority.SetControllerComputePolicy(enabled); err != nil { t.Fatal(err) }
	tasks, err := authority.CreateMatrixBatch(16, 56)
	if err != nil { t.Fatal(err) }
	claimed, err := authority.ClaimControllerWorkloadTask(workload.ClaimRequest{CPUWorkers: 2, MemoryLimitBytes: 64 << 20})
	if err != nil || claimed == nil { t.Fatalf("claim = %+v, err=%v", claimed, err) }
	if err := authority.SetControllerComputePolicy(disabled); err != nil { t.Fatal(err) }
	result, err := workload.Execute(context.Background(), *claimed, enabled)
	if err != nil { t.Fatal(err) }
	if err := authority.CompleteWorkloadTask(ControllerWorkerID, claimed.ID, workload.Completion{Result: result}); err != nil { t.Fatal(err) }

	var cancelled *workload.Task
	for _, item := range authority.ListWorkloadTasks() {
		if item.ID == tasks[0].ID || item.ID == claimed.ID {
			if item.ID == claimed.ID { copy := item; cancelled = &copy }
		}
	}
	if cancelled == nil || cancelled.Status != workload.StatusCancelled {
		t.Fatalf("controller policy disable did not cancel its assigned task: %+v", cancelled)
	}
}

func TestControllerComputePolicySurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	private := filepath.Join(dir, "authority.key")
	authority, err := NewAuthority("controller-worker-persistence")
	if err != nil { t.Fatal(err) }
	if err := os.WriteFile(private, authority.private, 0o600); err != nil { t.Fatal(err) }
	authority.statePath = private + ".state.json"
	policy := workload.Policy{Enabled: true, CPUWorkers: 3, MemoryLimitBytes: 128 << 20}
	if err := authority.SetControllerComputePolicy(policy); err != nil { t.Fatal(err) }

	reloaded, err := LoadAuthority("controller-worker-persistence", private)
	if err != nil { t.Fatal(err) }
	restored, configured := reloaded.ControllerComputePolicyState()
	if !configured || !restored.Enabled || restored.CPUWorkers != 3 || restored.MemoryLimitBytes != 128<<20 {
		t.Fatalf("controller worker policy was not restored: %+v (configured=%v)", restored, configured)
	}
}


func TestControllerLikeDeviceIDCannotBypassMemberComputeOptIn(t *testing.T) {
	authority, err := NewAuthority("controller-id-not-privileged")
	if err != nil { t.Fatal(err) }
	invitation, err := authority.CreateInvitation()
	if err != nil { t.Fatal(err) }
	deviceID := "__homecluster_controller__"
	request, _ := newDevice(t, invitation, deviceID)
	pending, err := authority.RequestPairing(request)
	if err != nil { t.Fatal(err) }
	if _, err := authority.ApprovePending(pending.RequestID); err != nil { t.Fatal(err) }
	_, err = authority.ClaimWorkloadTask(deviceID, workload.ClaimRequest{
		CPUWorkers: 1, MemoryLimitBytes: 64 << 20,
	})
	if err == nil {
		t.Fatal("member with controller-like device ID bypassed its own compute opt-in")
	}
}


