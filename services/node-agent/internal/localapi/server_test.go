package localapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"runtime"
	"time"

	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/artifactstore"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/inventory"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/pairing"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/clusterstate"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/resources"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/trainingcore"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/workload"
)


func isolateUserConfigDirectory(t *testing.T) {
	t.Helper()
	configRoot := t.TempDir()
	switch runtime.GOOS {
	case "windows":
		t.Setenv("APPDATA", configRoot)
	case "darwin":
		t.Setenv("HOME", configRoot)
	default:
		t.Setenv("XDG_CONFIG_HOME", configRoot)
	}
}

func TestHealthRequiresTokenAndRejectsBrowserOrigin(t *testing.T) {
	token := strings.Repeat("a", 64)
	server, err := NewServer(token, "test", func() (inventory.HostInventory, error) {
		return inventory.HostInventory{Hostname: "test-host"}, nil
	})
	if err != nil {
		t.Fatal(err)
	}

	handler := server.authenticated(http.HandlerFunc(server.handleHealth))

	unauthorizedRequest := httptest.NewRequest(http.MethodGet, "/v1/health", nil)
	unauthorizedRequest.RemoteAddr = "127.0.0.1:50000"
	unauthorized := httptest.NewRecorder()
	handler.ServeHTTP(unauthorized, unauthorizedRequest)
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized status = %d, want %d", unauthorized.Code, http.StatusUnauthorized)
	}

	browser := httptest.NewRequest(http.MethodGet, "/v1/health", nil)
	browser.RemoteAddr = "127.0.0.1:50000"
	browser.Header.Set("Authorization", "Bearer "+token)
	browser.Header.Set("Origin", "http://localhost:3000")
	browserResponse := httptest.NewRecorder()
	handler.ServeHTTP(browserResponse, browser)
	if browserResponse.Code != http.StatusForbidden {
		t.Fatalf("browser-origin status = %d, want %d", browserResponse.Code, http.StatusForbidden)
	}

	valid := httptest.NewRequest(http.MethodGet, "/v1/health", nil)
	valid.RemoteAddr = "127.0.0.1:50000"
	valid.Header.Set("Authorization", "Bearer "+token)
	validResponse := httptest.NewRecorder()
	handler.ServeHTTP(validResponse, valid)
	if validResponse.Code != http.StatusOK {
		t.Fatalf("valid status = %d, want %d", validResponse.Code, http.StatusOK)
	}

	var health Health
	if err := json.Unmarshal(validResponse.Body.Bytes(), &health); err != nil {
		t.Fatalf("decode health response: %v", err)
	}
	if health.Status != "ok" || health.Protocol != Protocol {
		t.Fatalf("unexpected health response: %+v", health)
	}
	if health.ServerTimeUTC.IsZero() || health.ServerTimeUTC.Location() != time.UTC {
		t.Errorf("server time must be UTC: %v", health.ServerTimeUTC)
	}
}

func TestNonLoopbackRequestIsRejected(t *testing.T) {
	token := strings.Repeat("b", 64)
	server, err := NewServer(token, "test", func() (inventory.HostInventory, error) {
		return inventory.HostInventory{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "/v1/health", nil)
	req.RemoteAddr = "192.168.1.50:53000"
	req.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	server.authenticated(http.HandlerFunc(server.handleHealth)).ServeHTTP(response, req)

	if response.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusForbidden)
	}
}

func TestWrongMethodIsRejected(t *testing.T) {
	token := strings.Repeat("c", 64)
	server, err := NewServer(token, "test", func() (inventory.HostInventory, error) {
		return inventory.HostInventory{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/health", nil)
	req.RemoteAddr = "127.0.0.1:53000"
	req.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	server.authenticated(http.HandlerFunc(server.handleHealth)).ServeHTTP(response, req)

	if response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusMethodNotAllowed)
	}
}

func TestClusterEndpointCreatesAndLoadsLocalCluster(t *testing.T) {
	isolateUserConfigDirectory(t)

	token := strings.Repeat("d", 64)
	server, err := NewServer(token, "test", func() (inventory.HostInventory, error) {
		return inventory.HostInventory{Hostname: "node-one"}, nil
	})
	if err != nil { t.Fatal(err) }
	handler := server.authenticated(http.HandlerFunc(server.handleCluster))

	get := httptest.NewRequest(http.MethodGet, "/v1/cluster", nil)
	get.RemoteAddr = "127.0.0.1:12345"
	get.Header.Set("Authorization", "Bearer "+token)
	getResponse := httptest.NewRecorder()
	handler.ServeHTTP(getResponse, get)
	if getResponse.Code != http.StatusOK || !strings.Contains(getResponse.Body.String(), "\"configured\":false") {
		t.Fatalf("initial cluster response = %d %s", getResponse.Code, getResponse.Body.String())
	}

	post := httptest.NewRequest(http.MethodPost, "/v1/cluster", strings.NewReader("{\"name\":\"Lab Cluster\"}"))
	post.RemoteAddr = "127.0.0.1:12345"
	post.Header.Set("Authorization", "Bearer "+token)
	postResponse := httptest.NewRecorder()
	handler.ServeHTTP(postResponse, post)
	if postResponse.Code != http.StatusOK || !strings.Contains(postResponse.Body.String(), "\"configured\":true") {
		t.Fatalf("create cluster response = %d %s", postResponse.Code, postResponse.Body.String())
	}

	repeat := httptest.NewRequest(http.MethodPost, "/v1/cluster", strings.NewReader("{\"name\":\"Second Cluster\"}"))
	repeat.RemoteAddr = "127.0.0.1:12345"
	repeat.Header.Set("Authorization", "Bearer "+token)
	repeatResponse := httptest.NewRecorder()
	handler.ServeHTTP(repeatResponse, repeat)
	if repeatResponse.Code != http.StatusConflict {
		t.Fatalf("second create status = %d, want %d", repeatResponse.Code, http.StatusConflict)
	}
}

func TestOwnerPairingAPIRequiresOwnerTokenAndSupportsInvitationAndPendingList(t *testing.T) {
	isolateUserConfigDirectory(t)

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

func TestControllerComputePolicyCanBeReadAndSavedThroughLocalAPI(t *testing.T) {
	isolateUserConfigDirectory(t)
	token := strings.Repeat("c", 64)
	server, err := NewServer(token, "test", inventory.Collect)
	if err != nil { t.Fatal(err) }
	server.resourceCollector = func(context.Context) (resources.Snapshot, error) {
		return resources.Snapshot{
			CPU: resources.CPUStats{LogicalProcessors: 4},
			Memory: resources.MemoryStats{TotalBytes: 1 << 30, AvailableBytes: 512 << 20},
		}, nil
	}
	store, err := clusterstate.NewForCurrentUser()
	if err != nil { t.Fatal(err) }
	if _, err := store.Create("Controller compute test"); err != nil { t.Fatal(err) }
	handler := server.authenticated(http.HandlerFunc(server.handleComputePolicy))

	request := httptest.NewRequest(http.MethodGet, "/v1/compute/policy", nil)
	request.RemoteAddr = "127.0.0.1:12345"
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "\"is_controller\":true") ||
		!strings.Contains(response.Body.String(), "\"enabled\":false") {
		t.Fatalf("controller initial compute policy = %d %s", response.Code, response.Body.String())
	}

	body := `{"enabled":true,"cpu_workers":2,"memory_limit_bytes":134217728}`
	update := httptest.NewRequest(http.MethodPost, "/v1/compute/policy", strings.NewReader(body))
	update.RemoteAddr = "127.0.0.1:12345"
	update.Header.Set("Authorization", "Bearer "+token)
	updateResponse := httptest.NewRecorder()
	handler.ServeHTTP(updateResponse, update)
	if updateResponse.Code != http.StatusOK || !strings.Contains(updateResponse.Body.String(), "\"is_controller\":true") ||
		!strings.Contains(updateResponse.Body.String(), "\"enabled\":true") {
		t.Fatalf("controller compute policy update = %d %s", updateResponse.Code, updateResponse.Body.String())
	}
}

func TestLocalWorkloadAPIEnqueuesDistributedMatrixRowShards(t *testing.T) {
	isolateUserConfigDirectory(t)
	token := strings.Repeat("b", 64)
	server, err := NewServer(token, "test", inventory.Collect)
	if err != nil { t.Fatal(err) }
	store, err := clusterstate.NewForCurrentUser()
	if err != nil { t.Fatal(err) }
	if _, err := store.Create("Matrix queue test"); err != nil { t.Fatal(err) }
	handler := server.authenticated(http.HandlerFunc(server.handleTasks))

	body := `{"kind":"matrix-multiply","payload":{"size":24,"seed":7}}`
	request := httptest.NewRequest(http.MethodPost, "/v1/tasks", strings.NewReader(body))
	request.RemoteAddr = "127.0.0.1:12345"
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusAccepted {
		t.Fatalf("matrix batch creation = %d %s", response.Code, response.Body.String())
	}
	var batch struct {
		BatchID string `json:"batch_id"`
		ShardCount int `json:"shard_count"`
		Tasks []struct {
			BatchID string `json:"batch_id"`
			Payload workload.MatrixMultiplyPayload `json:"payload"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &batch); err != nil { t.Fatal(err) }
	if batch.BatchID == "" || batch.ShardCount != 3 || len(batch.Tasks) != 3 {
		t.Fatalf("unexpected matrix batch response: %+v", batch)
	}
	nextRow := 0
	for _, task := range batch.Tasks {
		if task.BatchID != batch.BatchID || task.Payload.RowStart != nextRow || task.Payload.RowEnd <= task.Payload.RowStart {
			t.Fatalf("matrix batch returned overlapping or missing rows: %+v", task)
		}
		nextRow = task.Payload.RowEnd
	}
	if nextRow != 24 { t.Fatalf("shards cover rows 0..%d, expected 0..24", nextRow) }
}



func TestLocalArtifactAPIStagesAndVerifiesRawChunks(t *testing.T) {
	isolateUserConfigDirectory(t)
	token := strings.Repeat("e", 64)
	server, err := NewServer(token, "test", func() (inventory.HostInventory, error) {
		return inventory.HostInventory{Hostname: "artifact-host"}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	data := []byte("HomeCluster artifact bytes with a deterministic digest.")
	fullHash := sha256.Sum256(data)
	chunkHash := sha256.Sum256(data)
	manifest := artifactstore.ManifestRequest{
		SHA256: hex.EncodeToString(fullHash[:]),
		Name: "dataset.bin",
		Kind: artifactstore.KindDataset,
		Visibility: artifactstore.VisibilityCluster,
		SizeBytes: int64(len(data)),
		ChunkSHA256: []string{hex.EncodeToString(chunkHash[:])},
	}
	manifestBody, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path string, body []byte, authorized bool) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, bytes.NewReader(body))
		req.RemoteAddr = "127.0.0.1:50000"
		if authorized {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		recorder := httptest.NewRecorder()
		server.http.Handler.ServeHTTP(recorder, req)
		return recorder
	}

	unauthorized := request(http.MethodGet, "/v1/artifacts", nil, false)
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized artifact list status = %d", unauthorized.Code)
	}
	created := request(http.MethodPost, "/v1/artifacts", manifestBody, true)
	if created.Code != http.StatusCreated {
		t.Fatalf("create artifact status = %d, body=%s", created.Code, created.Body.String())
	}
	uploaded := request(http.MethodPost, "/v1/artifacts/"+manifest.SHA256+"/chunks/0", data, true)
	if uploaded.Code != http.StatusNoContent {
		t.Fatalf("upload raw chunk status = %d, body=%s", uploaded.Code, uploaded.Body.String())
	}
	finalized := request(http.MethodPost, "/v1/artifacts/"+manifest.SHA256+"/complete", nil, true)
	if finalized.Code != http.StatusOK {
		t.Fatalf("finalize artifact status = %d, body=%s", finalized.Code, finalized.Body.String())
	}
	var complete artifactstore.Manifest
	if err := json.Unmarshal(finalized.Body.Bytes(), &complete); err != nil || !complete.Complete {
		t.Fatalf("finalized artifact manifest is invalid: %+v, %v", complete, err)
	}
	listed := request(http.MethodGet, "/v1/artifacts", nil, true)
	if listed.Code != http.StatusOK {
		t.Fatalf("list artifacts status = %d, body=%s", listed.Code, listed.Body.String())
	}
	var result struct {
		Artifacts []artifactstore.Manifest `json:"artifacts"`
	}
	if err := json.Unmarshal(listed.Body.Bytes(), &result); err != nil || len(result.Artifacts) != 1 || result.Artifacts[0].SHA256 != manifest.SHA256 {
		t.Fatalf("local artifact list = %+v, %v", result, err)
	}
	downloaded := request(http.MethodGet, "/v1/artifacts/"+manifest.SHA256+"/chunks/0", nil, true)
	if downloaded.Code != http.StatusOK || !bytes.Equal(downloaded.Body.Bytes(), data) {
		t.Fatalf("download local chunk status=%d body=%q", downloaded.Code, downloaded.Body.Bytes())
	}
	deleted := request(http.MethodPost, "/v1/artifacts/"+manifest.SHA256+"/delete", nil, true)
	if deleted.Code != http.StatusNoContent {
		t.Fatalf("delete artifact status = %d, body=%s", deleted.Code, deleted.Body.String())
	}
}


func TestTrainingRestoreAPIRequiresAuthenticatedLocalRequestAndRestoresRun(t *testing.T) {
	isolateUserConfigDirectory(t)
	token := strings.Repeat("a", 64)
	server, err := NewServer(token, "test", inventory.Collect)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := server.clusterStore.Create("Checkpoint restore API test"); err != nil {
		t.Fatal(err)
	}
	if _, err := server.PairingAuthority(); err != nil {
		t.Fatal(err)
	}

	tokens := []byte("the original dataset is required to restore a model")
	model := trainingcore.NewModel(17)
	modelSHA, err := trainingcore.ModelDigest(model)
	if err != nil {
		t.Fatal(err)
	}
	datasetDigest := sha256.Sum256(tokens)
	tokenizerDigest := sha256.Sum256([]byte("homecluster-utf8-byte-tokenizer-v1"))
	checkpoint := trainingcore.Checkpoint{
		FormatVersion: trainingcore.CheckpointFormatVersion,
		RunID: "api-restored-run",
		CommittedStep: 2,
		Model: model,
		ModelSHA256: modelSHA,
		DatasetSHA256: hex.EncodeToString(datasetDigest[:]),
		TokenizerSHA256: hex.EncodeToString(tokenizerDigest[:]),
		RunnerVersion: trainingcore.TinyByteLMRunnerVersion,
		WorldSize: 1,
		RandomSeed: 17,
		DataCursor: 2 * uint64(len(tokens)-1),
		Optimizer: trainingcore.OptimizerState{
			Kind: "sgd",
			LearningRate: 0.12,
			MaxGradientNorm: 1.5,
		},
	}
	store, err := artifactstore.NewForCurrentUser()
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := trainingcore.SaveCheckpointArtifact(store, "local", "api-restore-test.hcc", artifactstore.VisibilityCluster, checkpoint)
	if err != nil {
		t.Fatal(err)
	}

	handler := server.http.Handler
	makeRequest := func(body string, authorized bool) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequest(http.MethodPost, "/v1/training/restore", strings.NewReader(body))
		request.RemoteAddr = "127.0.0.1:43210"
		if authorized {
			request.Header.Set("Authorization", "Bearer "+token)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}

	unauthorized := makeRequest(`{"run_id":"api-restored-run","checkpoint_sha256":"`+manifest.SHA256+`","text":"the original dataset is required to restore a model"}`, false)
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized restore status = %d, want %d", unauthorized.Code, http.StatusUnauthorized)
	}

	restored := makeRequest(`{"run_id":"api-restored-run","checkpoint_sha256":"`+manifest.SHA256+`","text":"the original dataset is required to restore a model"}`, true)
	if restored.Code != http.StatusOK {
		t.Fatalf("restore status = %d, body=%s", restored.Code, restored.Body.String())
	}
	var summary pairing.TrainingRunSummary
	if err := json.Unmarshal(restored.Body.Bytes(), &summary); err != nil {
		t.Fatal(err)
	}
	if summary.RunID != "api-restored-run" || summary.CompletedSteps != 2 ||
		summary.ModelSHA256 != modelSHA || summary.CheckpointSHA256 != manifest.SHA256 ||
		summary.RandomSeed != 17 {
		t.Fatalf("unexpected restored run summary: %+v", summary)
	}

	mismatch := makeRequest(`{"run_id":"other-run","checkpoint_sha256":"`+manifest.SHA256+`","text":"different dataset"}`, true)
	if mismatch.Code != http.StatusConflict {
		t.Fatalf("mismatched checkpoint restore status = %d, want %d; body=%s", mismatch.Code, http.StatusConflict, mismatch.Body.String())
	}
}

func TestAutomaticTrainingAPIStartsAndControlsPersistentRun(t *testing.T) {
	isolateUserConfigDirectory(t)
	token := strings.Repeat("b", 64)
	server, err := NewServer(token, "test", inventory.Collect)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := server.clusterStore.Create("Automatic training API test"); err != nil {
		t.Fatal(err)
	}
	authority, err := server.PairingAuthority()
	if err != nil {
		t.Fatal(err)
	}
	authority.SetControllerWorkerAvailability(true)
	if err := authority.SetControllerComputePolicy(workload.Policy{
		Enabled: true, CPUWorkers: 1, MemoryLimitBytes: 64 << 20,
	}); err != nil {
		t.Fatal(err)
	}

	handler := server.http.Handler
	request := func(method, path, body string, authorized bool) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:43210"
		if authorized {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		return response
	}

	body := `{"run_id":"auto-api-run","seed":31,"world_size":1,"text":"automatic API training sample","target_steps":4}`
	unauthorized := request(http.MethodPost, "/v1/training/start", body, false)
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized training start status = %d, want %d", unauthorized.Code, http.StatusUnauthorized)
	}
	started := request(http.MethodPost, "/v1/training/start", body, true)
	if started.Code != http.StatusAccepted {
		t.Fatalf("training start status = %d, body=%s", started.Code, started.Body.String())
	}
	var startResult struct {
		Run pairing.TrainingRunSummary `json:"run"`
		ShardCount int `json:"shard_count"`
	}
	if err := json.Unmarshal(started.Body.Bytes(), &startResult); err != nil {
		t.Fatal(err)
	}
	if startResult.Run.RunID != "auto-api-run" || !startResult.Run.AutoRun ||
		startResult.Run.TargetSteps != 4 || startResult.ShardCount != 1 {
		t.Fatalf("unexpected automatic training start result: %+v", startResult)
	}

	paused := request(http.MethodPost, "/v1/training/control", `{"run_id":"auto-api-run","action":"pause"}`, true)
	if paused.Code != http.StatusOK {
		t.Fatalf("pause status = %d, body=%s", paused.Code, paused.Body.String())
	}
	var pausedRun pairing.TrainingRunSummary
	if err := json.Unmarshal(paused.Body.Bytes(), &pausedRun); err != nil {
		t.Fatal(err)
	}
	if !pausedRun.Paused || pausedRun.AutoRun || pausedRun.Status != "running" {
		t.Fatalf("pause did not stop after the active step: %+v", pausedRun)
	}

	resumed := request(http.MethodPost, "/v1/training/control", `{"run_id":"auto-api-run","action":"resume"}`, true)
	if resumed.Code != http.StatusOK {
		t.Fatalf("resume status = %d, body=%s", resumed.Code, resumed.Body.String())
	}
	var resumedRun pairing.TrainingRunSummary
	if err := json.Unmarshal(resumed.Body.Bytes(), &resumedRun); err != nil {
		t.Fatal(err)
	}
	if resumedRun.Paused || !resumedRun.AutoRun || resumedRun.TargetSteps != 4 {
		t.Fatalf("resume did not restore automatic scheduling: %+v", resumedRun)
	}

	invalidTarget := request(http.MethodPost, "/v1/training/start",
		`{"run_id":"too-many-steps","seed":1,"world_size":1,"text":"sample text","target_steps":10001}`, true)
	if invalidTarget.Code != http.StatusBadRequest {
		t.Fatalf("out-of-range target status = %d, want %d", invalidTarget.Code, http.StatusBadRequest)
	}
}

func TestTrainingRuntimeAPIRejectsWrongMethod(t *testing.T) {
	token := strings.Repeat("f", 64)
	server, err := NewServer(token, "test", inventory.Collect)
	if err != nil {
		t.Fatal(err)
	}
	handler := server.authenticated(http.HandlerFunc(server.handleTrainingRuntime))
	request := httptest.NewRequest(http.MethodPost, "/v1/training/runtime", nil)
	request.RemoteAddr = "127.0.0.1:12345"
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("training runtime wrong-method status = %d, want %d", response.Code, http.StatusMethodNotAllowed)
	}
}


func TestControllerRecoveryBackupExportAndRestoreThroughLocalAPI(t *testing.T) {
	isolateUserConfigDirectory(t)
	token := strings.Repeat("a", 64)
	server, err := NewServer(token, "backup-test", inventory.Collect)
	if err != nil { t.Fatal(err) }
	cluster, err := server.clusterStore.Create("Recovery API Test")
	if err != nil { t.Fatal(err) }
	authority, err := server.PairingAuthority()
	if err != nil { t.Fatal(err) }
	policy := workload.Policy{Enabled: true, CPUWorkers: 2, MemoryLimitBytes: 256 << 20}
	if err := authority.SetControllerComputePolicy(policy); err != nil { t.Fatal(err) }

	request := func(target *Server, method, path string, body []byte, password string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, bytes.NewReader(body))
		req.RemoteAddr = "127.0.0.1:50000"
		req.Header.Set("Authorization", "Bearer "+token)
		if password != "" { req.Header.Set("X-HomeCluster-Backup-Passphrase", password) }
		recorder := httptest.NewRecorder()
		target.http.Handler.ServeHTTP(recorder, req)
		return recorder
	}

	password := "correct-horse-battery-staple"
	exportBody := []byte(`{"passphrase":"correct-horse-battery-staple"}`)
	exported := request(server, http.MethodPost, "/v1/backup/export", exportBody, "")
	if exported.Code != http.StatusOK || len(exported.Body.Bytes()) == 0 {
		t.Fatalf("backup export status=%d body=%s", exported.Code, exported.Body.String())
	}

	freshRoot := t.TempDir()
	switch runtime.GOOS {
	case "windows":
		t.Setenv("APPDATA", freshRoot)
	case "darwin":
		t.Setenv("HOME", freshRoot)
	default:
		t.Setenv("XDG_CONFIG_HOME", freshRoot)
	}
	freshServer, err := NewServer(token, "backup-restore-test", inventory.Collect)
	if err != nil { t.Fatal(err) }
	wrongPassword := request(freshServer, http.MethodPost, "/v1/backup/restore", exported.Body.Bytes(), "incorrect-password-here")
	if wrongPassword.Code != http.StatusBadRequest {
		t.Fatalf("wrong-password restore status=%d body=%s", wrongPassword.Code, wrongPassword.Body.String())
	}
	if _, err := freshServer.clusterStore.Load(); err == nil {
		t.Fatal("failed restore left a partially configured cluster")
	}

	restored := request(freshServer, http.MethodPost, "/v1/backup/restore", exported.Body.Bytes(), password)
	if restored.Code != http.StatusOK || !strings.Contains(restored.Body.String(), `"restored":true`) {
		t.Fatalf("restore status=%d body=%s", restored.Code, restored.Body.String())
	}
	loadedCluster, err := freshServer.clusterStore.Load()
	if err != nil { t.Fatal(err) }
	if loadedCluster.ID != cluster.ID || loadedCluster.ControllerID != cluster.ControllerID {
		t.Fatalf("restored controller identity changed: %+v vs %+v", loadedCluster, cluster)
	}
	restoredAuthority, err := freshServer.PairingAuthority()
	if err != nil { t.Fatal(err) }
	restoredPolicy, configured := restoredAuthority.ControllerComputePolicyState()
	if !configured || !restoredPolicy.Enabled || restoredPolicy.CPUWorkers != 2 {
		t.Fatalf("restored controller state lost compute policy: %+v configured=%v", restoredPolicy, configured)
	}
	overwrite := request(freshServer, http.MethodPost, "/v1/backup/restore", exported.Body.Bytes(), password)
	if overwrite.Code != http.StatusConflict {
		t.Fatalf("restore must not overwrite an existing cluster: status=%d body=%s", overwrite.Code, overwrite.Body.String())
	}
}


func TestAutomaticTrainingAPIKeepsDocumentBoundariesInWorkerShards(t *testing.T) {
	isolateUserConfigDirectory(t)
	token := strings.Repeat("c", 64)
	server, err := NewServer(token, "document-boundary-test", inventory.Collect)
	if err != nil { t.Fatal(err) }
	if _, err := server.clusterStore.Create("Document Boundary Test"); err != nil { t.Fatal(err) }
	authority, err := server.PairingAuthority()
	if err != nil { t.Fatal(err) }
	authority.SetControllerWorkerAvailability(true)
	if err := authority.SetControllerComputePolicy(workload.Policy{
		Enabled: true, CPUWorkers: 2, MemoryLimitBytes: 128 << 20,
	}); err != nil { t.Fatal(err) }
	request := httptest.NewRequest(http.MethodPost, "/v1/training/start", strings.NewReader(
		`{"run_id":"document-run","seed":9,"world_size":1,"text":"first document alpha\n\nsecond document omega","target_steps":1}`,
	))
	request.RemoteAddr = "127.0.0.1:50000"
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	server.http.Handler.ServeHTTP(response, request)
	if response.Code != http.StatusAccepted {
		t.Fatalf("document training start status=%d body=%s", response.Code, response.Body.String())
	}
	var result struct {
		Tasks []workload.Task `json:"tasks"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil { t.Fatal(err) }
	if len(result.Tasks) != 1 { t.Fatalf("got %d worker tasks, want 1 available controller rank", len(result.Tasks)) }
	for _, task := range result.Tasks {
		var payload workload.TinyByteLMGradientPayload
		if err := json.Unmarshal(task.Payload, &payload); err != nil { t.Fatal(err) }
		if len(payload.Pairs) == 0 || len(payload.Pairs)%2 != 0 {
			t.Fatalf("worker rank %d did not receive packed byte pairs", payload.Rank)
		}
		for index:=0; index<len(payload.Pairs); index++ {
			if payload.Pairs[index] == trainingcore.DocumentBoundaryByte {
				t.Fatalf("document boundary marker leaked into rank %d payload", payload.Rank)
			}
		}
	}
}


func TestTrainingBenchmarkLocalAPIRequiresAuthenticationAndValidatesRequest(t *testing.T) {
	isolateUserConfigDirectory(t)
	token := strings.Repeat("d", 64)
	server, err := NewServer(token, "benchmark-api-test", inventory.Collect)
	if err != nil {
		t.Fatal(err)
	}
	handler := server.http.Handler
	makeRequest := func(method, body string, authorized bool) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequest(method, "/v1/training/benchmark", strings.NewReader(body))
		request.RemoteAddr = "127.0.0.1:43210"
		if authorized {
			request.Header.Set("Authorization", "Bearer "+token)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}

	unauthorized := makeRequest(http.MethodPost, `{"backend":"auto","steps":3}`, false)
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized benchmark status = %d, want %d", unauthorized.Code, http.StatusUnauthorized)
	}

	wrongMethod := makeRequest(http.MethodGet, "", true)
	if wrongMethod.Code != http.StatusMethodNotAllowed {
		t.Fatalf("wrong method benchmark status = %d, want %d", wrongMethod.Code, http.StatusMethodNotAllowed)
	}

	invalidBackend := makeRequest(http.MethodPost, `{"backend":"cuda","steps":3}`, true)
	if invalidBackend.Code != http.StatusBadRequest {
		t.Fatalf("invalid backend status = %d, want %d; body=%s", invalidBackend.Code, http.StatusBadRequest, invalidBackend.Body.String())
	}

	invalidSteps := makeRequest(http.MethodPost, `{"backend":"gpu","steps":21}`, true)
	if invalidSteps.Code != http.StatusBadRequest {
		t.Fatalf("invalid step count status = %d, want %d; body=%s", invalidSteps.Code, http.StatusBadRequest, invalidSteps.Body.String())
	}

	unknownField := makeRequest(http.MethodPost, `{"backend":"auto","steps":3,"python":"evil.py"}`, true)
	if unknownField.Code != http.StatusBadRequest {
		t.Fatalf("unknown benchmark field status = %d, want %d; body=%s", unknownField.Code, http.StatusBadRequest, unknownField.Body.String())
	}
}
