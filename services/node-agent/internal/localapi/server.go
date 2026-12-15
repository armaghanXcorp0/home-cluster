package localapi

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/artifactstore"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/clusterstate"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/discovery"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/inventory"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/pairing"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/pairtransport"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/resources"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/storage"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/trainingcore"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/trainingruntime"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/workload"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/workerprocess"
)

const (
	ListenAddress = "127.0.0.1:38291"
	Protocol      = "homecluster.local.v1"
	trainingRestoreRequestMaxBytes = 128 << 10
)

type Health struct {
	Status        string    `json:"status"`
	Protocol      string    `json:"protocol"`
	AgentVersion  string    `json:"agent_version"`
	ServerTimeUTC time.Time `json:"server_time_utc"`
}

type Server struct {
	token             string
	version           string
	collector         func() (inventory.HostInventory, error)
	resourceCollector func(context.Context) (resources.Snapshot, error)
	clusterStore      *clusterstate.Store
	storageStore      *storage.Store
	artifactStore     *artifactstore.Store
	pairingMu         sync.Mutex
	pairing           *pairing.Authority
	pairingID         string
	http              *http.Server
}

func NewServer(token, version string, collector func() (inventory.HostInventory, error)) (*Server, error) {
	if len(token) != 64 {
		return nil, errors.New("agent token must be a 256-bit hex string")
	}
	if collector == nil {
		return nil, errors.New("inventory collector is required")
	}

	clusterStore, err := clusterstate.NewForCurrentUser()
	if err != nil {
		return nil, fmt.Errorf("initialize local cluster storage: %w", err)
	}
	storageStore, err := storage.NewForCurrentUser()
	if err != nil {
		return nil, fmt.Errorf("initialize private shared-folder storage: %w", err)
	}
	artifactStore, err := artifactstore.NewForCurrentUser()
	if err != nil {
		return nil, fmt.Errorf("initialize private artifact storage: %w", err)
	}
	server := &Server{
		token: token, version: version, collector: collector,
		resourceCollector: resources.Collect, clusterStore: clusterStore, storageStore: storageStore, artifactStore: artifactStore,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/health", server.handleHealth)
	mux.HandleFunc("/v1/inventory", server.handleInventory)
	mux.HandleFunc("/v1/resources", server.handleResources)
	mux.HandleFunc("/v1/resources/sharing", server.handleResourceSharing)
	mux.HandleFunc("/v1/compute/policy", server.handleComputePolicy)
	mux.HandleFunc("/v1/training/runtime", server.handleTrainingRuntime)
	mux.HandleFunc("/v1/training/benchmark", server.handleTrainingBenchmark)
	mux.HandleFunc("/v1/training/steps", server.handleTrainingStep)
	mux.HandleFunc("/v1/training/runs", server.handleTrainingRuns)
	mux.HandleFunc("/v1/training/restore", server.handleTrainingRestore)
	mux.HandleFunc("/v1/training/start", server.handleTrainingStart)
	mux.HandleFunc("/v1/training/control", server.handleTrainingControl)
	mux.HandleFunc("/v1/tasks", server.handleTasks)
	mux.HandleFunc("/v1/tasks/", server.handleTask)
	mux.HandleFunc("/v1/storage/shares", server.handleStorageShares)
	mux.HandleFunc("/v1/storage/shares/", server.handleStorageShare)
	mux.HandleFunc("/v1/backup/export", server.handleControllerBackupExport)
	mux.HandleFunc("/v1/backup/restore", server.handleControllerBackupRestore)
	mux.HandleFunc("/v1/artifacts", server.handleArtifacts)
	mux.HandleFunc("/v1/artifacts/", server.handleArtifact)
	mux.HandleFunc("/v1/cluster", server.handleCluster)
	mux.HandleFunc("/v1/pairing/", server.handlePairing)
	mux.HandleFunc("/v1/join", server.handleJoin)
	mux.HandleFunc("/v1/join/status", server.handleJoinStatus)
	mux.HandleFunc("/v1/join/leave", server.handleLeaveCluster)
	mux.HandleFunc("/v1/discovery", server.handleDiscovery)
	mux.HandleFunc("/v1/join/controller-health", server.handleControllerHealth)
	server.http = &http.Server{
		Addr:              ListenAddress,
		Handler:           server.authenticated(mux),
		ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      25 * time.Minute,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    8 << 10,
	}
	return server, nil
}

func (s *Server) Serve(ctx context.Context) error {
	listener, err := net.Listen("tcp", ListenAddress)
	if err != nil {
		return fmt.Errorf("listen on loopback agent API: %w", err)
	}

	serveCtx, cancelServe := context.WithCancel(ctx)
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-serveCtx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = s.http.Shutdown(shutdownCtx)
	}()

	err = s.http.Serve(listener)
	cancelServe()
	<-shutdownDone
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func (s *Server) authenticated(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isLoopbackRequest(r.RemoteAddr) {
			http.Error(w, "local access only", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodPost {
			w.Header().Set("Allow", "GET, POST")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if r.Header.Get("Origin") != "" {
			http.Error(w, "browser origin is not allowed", http.StatusForbidden)
			return
		}
		provided := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if len(provided) != len(s.token) || subtle.ConstantTimeCompare([]byte(provided), []byte(s.token)) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isLoopbackRequest(remoteAddress string) bool {
	host, _, err := net.SplitHostPort(remoteAddress)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (s *Server) handleDiscovery(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	seconds := 4
	if raw := r.URL.Query().Get("seconds"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > 10 {
			http.Error(w, "discovery seconds must be between 1 and 10", http.StatusBadRequest)
			return
		}
		seconds = value
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(seconds+1)*time.Second)
	defer cancel()
	candidates, err := discovery.Browse(ctx, time.Duration(seconds)*time.Second)
	if err != nil {
		http.Error(w, "LAN discovery could not be started", http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, map[string]any{"candidates": candidates, "scanned_at_utc": time.Now().UTC()})
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, Health{
		Status: "ok", Protocol: Protocol,
		AgentVersion: s.version, ServerTimeUTC: time.Now().UTC(),
	})
}

func (s *Server) handleCluster(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/v1/cluster" {
		http.NotFound(w, r)
		return
	}
	switch r.Method {
	case http.MethodGet:
		cluster, err := s.clusterStore.Load()
		if errors.Is(err, os.ErrNotExist) {
			writeJSON(w, map[string]any{"configured": false})
			return
		}
		if err != nil {
			http.Error(w, "cluster state is unavailable", http.StatusInternalServerError)
			return
		}
		writeJSON(w, map[string]any{"configured": true, "cluster": cluster})
	case http.MethodPost:
		var request struct {
			Name string `json:"name"`
		}
		r.Body = http.MaxBytesReader(w, r.Body, 2048)
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&request); err != nil {
			http.Error(w, "invalid cluster setup request", http.StatusBadRequest)
			return
		}
		if err := decoder.Decode(&struct{}{}); err != io.EOF {
			http.Error(w, "request must contain one JSON object", http.StatusBadRequest)
			return
		}
		cluster, err := s.clusterStore.Create(request.Name)
		if errors.Is(err, clusterstate.ErrAlreadyCreated) {
			http.Error(w, "a cluster is already configured on this computer", http.StatusConflict)
			return
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, map[string]any{"configured": true, "cluster": cluster})
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// handleResources returns live measurements for this computer only. It remains
// behind the authenticated loopback API; this endpoint is not a LAN peer API.
func (s *Server) handleResourceSharing(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		enabled, isMember, err := pairtransport.ResourceSharingState()
		if err != nil { http.Error(w, "could not read resource-sharing preference", http.StatusInternalServerError); return }
		writeJSON(w, map[string]any{"is_member": isMember, "enabled": enabled})
	case http.MethodPost:
		r.Body = http.MaxBytesReader(w, r.Body, 1024)
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		var request struct { Enabled *bool `json:"enabled"` }
		if err := decoder.Decode(&request); err != nil || request.Enabled == nil {
			http.Error(w, "resource-sharing request must include enabled", http.StatusBadRequest)
			return
		}
		if err := decoder.Decode(&struct{}{}); err != io.EOF {
			http.Error(w, "request must contain one JSON object", http.StatusBadRequest)
			return
		}
		if err := pairtransport.SetResourceSharingEnabled(*request.Enabled); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		writeJSON(w, map[string]any{"is_member": true, "enabled": *request.Enabled})
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}


func (s *Server) handleStorageShares(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		shares, err := s.storageStore.List()
		if err != nil { http.Error(w, "could not read shared folders", http.StatusInternalServerError); return }
		writeJSON(w, map[string]any{"shares": shares})
	case http.MethodPost:
		r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		var request struct {
			Path string `json:"path"`
			Name string `json:"name"`
		}
		if err := decoder.Decode(&request); err != nil || strings.TrimSpace(request.Path) == "" {
			http.Error(w, "select a folder to share", http.StatusBadRequest)
			return
		}
		if err := decoder.Decode(&struct{}{}); err != io.EOF {
			http.Error(w, "request must contain one JSON object", http.StatusBadRequest)
			return
		}
		share, err := s.storageStore.AddFolder(request.Path, request.Name)
		if err != nil { http.Error(w, err.Error(), http.StatusBadRequest); return }
		writeJSON(w, share)
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleStorageShare(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/v1/storage/shares/"), "/"), "/")
	if len(parts) == 0 || parts[0] == "" || parts[0] == "." || parts[0] == ".." {
		http.NotFound(w, r)
		return
	}
	shareID := parts[0]
	if len(parts) == 2 && parts[1] == "remove" && r.Method == http.MethodPost {
		if err := s.storageStore.Remove(shareID); err != nil { http.Error(w, err.Error(), http.StatusBadRequest); return }
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if len(parts) != 2 {
		http.NotFound(w, r)
		return
	}
	switch parts[1] {
	case "entries":
		if r.Method != http.MethodGet { w.Header().Set("Allow", http.MethodGet); http.Error(w, "method not allowed", http.StatusMethodNotAllowed); return }
		entries, err := s.storageStore.ListEntries(shareID, r.URL.Query().Get("path"))
		if err != nil { http.Error(w, err.Error(), http.StatusBadRequest); return }
		writeJSON(w, map[string]any{"entries": entries})
	case "file":
		if r.Method != http.MethodGet { w.Header().Set("Allow", http.MethodGet); http.Error(w, "method not allowed", http.StatusMethodNotAllowed); return }
		file, entry, err := s.storageStore.OpenFile(shareID, r.URL.Query().Get("path"))
		if err != nil { http.Error(w, err.Error(), http.StatusBadRequest); return }
		defer file.Close()
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": entry.Name}))
		w.Header().Set("Content-Length", strconv.FormatInt(entry.SizeBytes, 10))
		if _, err := io.Copy(w, file); err != nil {
			// The client may have disconnected; do not write a second response.
			return
		}
	default:
		http.NotFound(w, r)
	}
}


// handleArtifacts exposes the current user's private artifact staging store
// through the authenticated loopback API. Cluster transfer uses separate
// pinned mTLS requests and never exposes the local bearer token to peers.
func (s *Server) handleArtifacts(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		manifests, err := s.artifactStore.List("local")
		if err != nil {
			http.Error(w, "could not list local artifacts", http.StatusInternalServerError)
			return
		}
		writeJSON(w, map[string]any{"artifacts": manifests})
	case http.MethodPost:
		r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		var manifest artifactstore.ManifestRequest
		if err := decoder.Decode(&manifest); err != nil {
			http.Error(w, "invalid artifact manifest", http.StatusBadRequest)
			return
		}
		if err := decoder.Decode(&struct{}{}); err != io.EOF {
			http.Error(w, "artifact manifest must contain one JSON object", http.StatusBadRequest)
			return
		}
		created, err := s.artifactStore.Create("local", manifest)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusCreated)
		writeJSON(w, created)
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleArtifact(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/v1/artifacts/"), "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		http.NotFound(w, r)
		return
	}
	id := parts[0]
	if id == "remote" && len(parts) == 1 && r.Method == http.MethodGet {
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		manifests, err := pairtransport.ListControllerArtifacts(ctx)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, map[string]any{"artifacts": manifests})
		return
	}
	if len(parts) == 1 && r.Method == http.MethodGet {
		manifest, err := s.artifactStore.Get("local", id)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		writeJSON(w, manifest)
		return
	}
	if len(parts) == 2 && parts[1] == "complete" && r.Method == http.MethodPost {
		manifest, err := s.artifactStore.Finalize("local", id)
		if err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		writeJSON(w, manifest)
		return
	}
	if len(parts) == 2 && parts[1] == "publish" && r.Method == http.MethodPost {
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Minute)
		defer cancel()
		manifest, err := pairtransport.PublishArtifact(ctx, id)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, manifest)
		return
	}
	if len(parts) == 2 && parts[1] == "sync" && r.Method == http.MethodPost {
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Minute)
		defer cancel()
		manifest, err := pairtransport.SyncArtifact(ctx, id)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, manifest)
		return
	}
	if len(parts) == 2 && parts[1] == "delete" && r.Method == http.MethodPost {
		if err := s.artifactStore.Delete("local", id); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if len(parts) == 3 && parts[1] == "chunks" {
		index, err := strconv.Atoi(parts[2])
		if err != nil || index < 0 {
			http.NotFound(w, r)
			return
		}
		switch r.Method {
		case http.MethodPost:
			if r.ContentLength < 0 {
				http.Error(w, "artifact chunk upload requires a Content-Length header", http.StatusLengthRequired)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, artifactstore.ChunkSize+1)
			if err := s.artifactStore.PutChunk("local", id, index, r.ContentLength, r.Body); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		case http.MethodGet:
			data, err := s.artifactStore.ReadChunk("local", id, index)
			if err != nil {
				http.Error(w, "artifact chunk is unavailable", http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			w.Header().Set("X-Content-Type-Options", "nosniff")
			_, _ = w.Write(data)
		default:
			w.Header().Set("Allow", "GET, POST")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
		return
	}
	http.NotFound(w, r)
}

func (s *Server) handleResources(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	snapshot, err := s.resourceCollector(r.Context())
	if err != nil {
		http.Error(w, "resource measurements are temporarily unavailable", http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, snapshot)
}


func (s *Server) handleTrainingRuntime(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 21*time.Second)
	defer cancel()
	writeJSON(w, trainingruntime.Probe(ctx))
}

func (s *Server) handleTrainingBenchmark(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var request struct {
		Backend string `json:"backend"`
		Steps int `json:"steps"`
	}
	if err := decoder.Decode(&request); err != nil {
		http.Error(w, "invalid Transformer benchmark request", http.StatusBadRequest)
		return
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		http.Error(w, "Transformer benchmark request must contain one JSON object", http.StatusBadRequest)
		return
	}
	if err := trainingruntime.ValidateBenchmarkRequest(request.Backend, request.Steps); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 46*time.Second)
	defer cancel()
	result, err := trainingruntime.Benchmark(ctx, request.Backend, request.Steps)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			http.Error(w, "Transformer benchmark exceeded its 45-second safety limit", http.StatusGatewayTimeout)
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, result)
}

func (s *Server) handleTrainingStep(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { w.Header().Set("Allow", http.MethodPost); http.Error(w,"method not allowed",http.StatusMethodNotAllowed); return }
	authority, err := s.PairingAuthority()
	if err != nil { http.Error(w,"create a cluster on this computer before starting training",http.StatusConflict); return }
	policy, configured := authority.ControllerComputePolicyState()
	if !configured || !policy.Enabled { http.Error(w,"enable compute sharing on the controller before starting training",http.StatusConflict); return }
	r.Body = http.MaxBytesReader(w,r.Body,1<<20)
	decoder:=json.NewDecoder(r.Body); decoder.DisallowUnknownFields()
	var request struct {
		RunID string `json:"run_id"`
		Seed int64 `json:"seed"`
		WorldSize int `json:"world_size"`
		Text string `json:"text"`
	}
	if err:=decoder.Decode(&request); err!=nil { http.Error(w,"invalid training step request",http.StatusBadRequest); return }
	if err:=decoder.Decode(&struct{}{}); err!=io.EOF { http.Error(w,"training request must contain one JSON object",http.StatusBadRequest); return }
	trainingInput := []byte(request.Text)
	isLegacyRun := false
	for _, existingRun := range authority.ListTrainingRuns() {
		if existingRun.RunID == request.RunID {
			isLegacyRun = existingRun.RunnerVersion == trainingcore.LegacyTinyByteLMRunnerVersion
			break
		}
	}
	if !isLegacyRun {
		corpus, corpusErr := trainingcore.BuildDocumentCorpus(trainingInput)
		if corpusErr != nil {
			http.Error(w, corpusErr.Error(), http.StatusBadRequest)
			return
		}
		trainingInput = corpus
	}
	run, tasks, err := authority.QueueTinyByteLMTrainingStep(request.RunID, request.Seed, trainingInput, request.WorldSize)
	if err != nil { http.Error(w, err.Error(), http.StatusBadRequest); return }
	w.WriteHeader(http.StatusAccepted)
	writeJSON(w,map[string]any{"run":run,"batch_id":run.CurrentBatchID,"shard_count":len(tasks),"tasks":tasks})
}

func (s *Server) handleTrainingRestore(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	authority, err := s.PairingAuthority()
	if err != nil {
		http.Error(w, "create a cluster on this computer before restoring training", http.StatusConflict)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, trainingRestoreRequestMaxBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var request struct {
		RunID string `json:"run_id"`
		CheckpointSHA256 string `json:"checkpoint_sha256"`
		Text string `json:"text"`
	}
	if err := decoder.Decode(&request); err != nil {
		http.Error(w, "invalid training checkpoint restore request", http.StatusBadRequest)
		return
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		http.Error(w, "training restore request must contain one JSON object", http.StatusBadRequest)
		return
	}
	summary, err := authority.RestoreTinyByteLMTrainingRunFromCheckpoint(request.RunID, request.CheckpointSHA256, []byte(request.Text))
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	writeJSON(w, summary)
}

func (s *Server) handleTrainingStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	authority, err := s.PairingAuthority()
	if err != nil {
		http.Error(w, "create a cluster on this computer before starting training", http.StatusConflict)
		return
	}
	policy, configured := authority.ControllerComputePolicyState()
	if !configured || !policy.Enabled {
		http.Error(w, "enable compute sharing on the controller before starting training", http.StatusConflict)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 128<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var request struct {
		RunID string `json:"run_id"`
		Seed int64 `json:"seed"`
		WorldSize int `json:"world_size"`
		Text string `json:"text"`
		TargetSteps uint64 `json:"target_steps"`
	}
	if err := decoder.Decode(&request); err != nil {
		http.Error(w, "invalid automatic training request", http.StatusBadRequest)
		return
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		http.Error(w, "training request must contain one JSON object", http.StatusBadRequest)
		return
	}
	corpus, err := trainingcore.BuildDocumentCorpus([]byte(request.Text))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	run, tasks, err := authority.StartTinyByteLMTrainingRun(request.RunID, request.Seed, corpus, request.WorldSize, request.TargetSteps)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusAccepted)
	writeJSON(w, map[string]any{"run": run, "batch_id": run.CurrentBatchID, "shard_count": len(tasks), "tasks": tasks})
}

func (s *Server) handleTrainingControl(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	authority, err := s.PairingAuthority()
	if err != nil {
		http.Error(w, "create a cluster on this computer before controlling training", http.StatusConflict)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 2<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var request struct {
		RunID string `json:"run_id"`
		Action string `json:"action"`
	}
	if err := decoder.Decode(&request); err != nil {
		http.Error(w, "invalid training control request", http.StatusBadRequest)
		return
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		http.Error(w, "training control request must contain one JSON object", http.StatusBadRequest)
		return
	}
	var summary pairing.TrainingRunSummary
	switch request.Action {
	case "pause":
		summary, err = authority.PauseTinyByteLMTrainingRun(request.RunID)
	case "resume":
		summary, err = authority.ResumeTinyByteLMTrainingRun(request.RunID)
	default:
		http.Error(w, "training action must be pause or resume", http.StatusBadRequest)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	writeJSON(w, summary)
}

func (s *Server) handleTrainingRuns(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet { w.Header().Set("Allow",http.MethodGet); http.Error(w,"method not allowed",http.StatusMethodNotAllowed); return }
	authority, err := s.PairingAuthority()
	if err != nil { http.Error(w,"create a cluster on this computer before viewing training runs",http.StatusConflict); return }
	writeJSON(w,map[string]any{"runs":authority.ListTrainingRuns(),"online_opted_in_workers":authority.TrainingWorkerCount()})
}

func (s *Server) handleComputePolicy(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		policy, isMember, err := pairtransport.ComputePolicyState()
		if err != nil {
			http.Error(w, "could not read compute-sharing policy", http.StatusInternalServerError)
			return
		}
		isController := false
		if !isMember {
			if authority, authorityErr := s.PairingAuthority(); authorityErr == nil {
				policy, _ = authority.ControllerComputePolicyState()
				isController = true
			}
		}
		snapshot, collectErr := s.resourceCollector(r.Context())
		if collectErr != nil {
			http.Error(w, "could not inspect local compute capacity", http.StatusServiceUnavailable)
			return
		}
		limitAvailability := workerprocess.Availability()
		writeJSON(w, map[string]any{
			"is_member": isMember,
			"is_controller": isController,
			"policy": policy,
			"logical_processors": snapshot.CPU.LogicalProcessors,
			"available_memory_bytes": snapshot.Memory.AvailableBytes,
			"minimum_memory_bytes": workload.MinimumMemory,
			"memory_limit_is_advisory": !limitAvailability.Available,
			"hard_resource_limits_available": limitAvailability.Available,
			"resource_limit_backend": limitAvailability.Backend,
			"resource_limit_note": limitAvailability.Note,
		})
	case http.MethodPost:
		r.Body = http.MaxBytesReader(w, r.Body, 2<<10)
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		var request workload.Policy
		if err := decoder.Decode(&request); err != nil {
			http.Error(w, "invalid compute-sharing policy", http.StatusBadRequest)
			return
		}
		if err := decoder.Decode(&struct{}{}); err != io.EOF {
			http.Error(w, "compute policy must contain one JSON object", http.StatusBadRequest)
			return
		}
		snapshot, err := s.resourceCollector(r.Context())
		if err != nil {
			http.Error(w, "could not inspect local compute capacity", http.StatusServiceUnavailable)
			return
		}
		if err := workload.ValidatePolicy(request, snapshot.CPU.LogicalProcessors, snapshot.Memory.AvailableBytes); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		_, isMember, err := pairtransport.ComputePolicyState()
		if err != nil {
			http.Error(w, "could not read current compute-sharing role", http.StatusInternalServerError)
			return
		}
		isController := false
		var saved workload.Policy
		if isMember {
			if err := pairtransport.SetComputePolicy(request); err != nil {
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
			saved, _, err = pairtransport.ComputePolicyState()
		} else {
			authority, authorityErr := s.PairingAuthority()
			if authorityErr != nil {
				http.Error(w, "join a cluster or create one before enabling compute sharing", http.StatusConflict)
				return
			}
			if err := authority.SetControllerComputePolicy(request); err != nil {
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
			saved, _ = authority.ControllerComputePolicyState()
			isController = true
		}
		if err != nil {
			http.Error(w, "compute policy was saved but could not be reloaded", http.StatusInternalServerError)
			return
		}
		limitAvailability := workerprocess.Availability()
		writeJSON(w, map[string]any{
			"is_member": isMember,
			"is_controller": isController,
			"policy": saved,
			"memory_limit_is_advisory": !limitAvailability.Available,
			"hard_resource_limits_available": limitAvailability.Available,
			"resource_limit_backend": limitAvailability.Backend,
			"resource_limit_note": limitAvailability.Note,
		})
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleTasks(w http.ResponseWriter, r *http.Request) {
	authority, err := s.PairingAuthority()
	if err != nil {
		http.Error(w, "create a cluster on this computer before managing workloads", http.StatusConflict)
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, map[string]any{"tasks": authority.ListWorkloadTasks(), "batches": authority.ListWorkloadBatches()})
	case http.MethodPost:
		r.Body = http.MaxBytesReader(w, r.Body, workload.MaxPayloadBytes+(4<<10))
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		var request struct {
			Kind string `json:"kind"`
			Payload json.RawMessage `json:"payload"`
		}
		if err := decoder.Decode(&request); err != nil {
			http.Error(w, "invalid workload request", http.StatusBadRequest)
			return
		}
		if err := decoder.Decode(&struct{}{}); err != io.EOF {
			http.Error(w, "workload request must contain one JSON object", http.StatusBadRequest)
			return
		}
		if request.Kind != workload.KindMatrixMultiply {
			http.Error(w, "unsupported workload kind", http.StatusBadRequest)
			return
		}
		if err := workload.ValidatePayload(request.Kind, request.Payload); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var matrix workload.MatrixMultiplyPayload
		if err := json.Unmarshal(request.Payload, &matrix); err != nil || matrix.RowStart != 0 || matrix.RowEnd != 0 {
			http.Error(w, "matrix batch requests must describe the complete matrix, not an individual row shard", http.StatusBadRequest)
			return
		}
		tasks, err := authority.CreateMatrixBatch(matrix.Size, matrix.Seed)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusAccepted)
		writeJSON(w, map[string]any{
			"batch_id": tasks[0].BatchID,
			"shard_count": len(tasks),
			"tasks": tasks,
		})
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleTask(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/v1/tasks/"), "/"), "/")
	if len(parts) != 2 || parts[1] != "cancel" {
		http.NotFound(w, r)
		return
	}
	if decoded, err := hex.DecodeString(parts[0]); err != nil || len(decoded) != 16 {
		http.NotFound(w, r)
		return
	}
	authority, err := s.PairingAuthority()
	if err != nil {
		http.Error(w, "cluster workload queue is unavailable", http.StatusConflict)
		return
	}
	if err := authority.CancelWorkloadTask(parts[0]); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) PairingAuthority() (*pairing.Authority, error) {
	cluster, err := s.clusterStore.Load()
	if err != nil {
		return nil, errors.New("create a cluster on this computer before configuring device pairing")
	}
	s.pairingMu.Lock()
	defer s.pairingMu.Unlock()
	if s.pairing != nil && s.pairingID == cluster.ID {
		return s.pairing, nil
	}
	authority, err := pairing.LoadAuthority(cluster.ID, s.clusterStore.AuthorityKeyPath())
	if err != nil {
		return nil, err
	}
	s.pairing = authority
	s.pairingID = cluster.ID
	return s.pairing, nil
}

// handlePairing is an owner-only loopback API. Remote join requests use the
// separate TLS enrollment listener in internal/pairtransport; never expose this
// local owner API on a LAN interface.
func (s *Server) handlePairing(w http.ResponseWriter, r *http.Request) {
	authority, err := s.PairingAuthority()
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 3 || parts[0] != "v1" || parts[1] != "pairing" {
		http.NotFound(w, r)
		return
	}

	if len(parts) == 3 && parts[2] == "invitations" && r.Method == http.MethodPost {
		hostname, hostErr := os.Hostname()
		if hostErr != nil {
			http.Error(w, "could not resolve this computer name", http.StatusInternalServerError)
			return
		}
		hostname = strings.TrimSuffix(strings.TrimSpace(hostname), ".")
		if !strings.HasSuffix(strings.ToLower(hostname), ".local") {
			hostname += ".local"
		}
		addresses, addressErr := pairtransport.PrivateLANAddresses()
		if addressErr != nil {
			http.Error(w, "no private LAN address is available", http.StatusServiceUnavailable)
			return
		}
		invitation, err := authority.CreateInvitationWithEndpoints(hostname, addresses, 38292)
		if err != nil {
			http.Error(w, "could not create a pairing invitation", http.StatusInternalServerError)
			return
		}
		writeJSON(w, invitation)
		return
	}
	if len(parts) == 3 && parts[2] == "pending" && r.Method == http.MethodGet {
		writeJSON(w, map[string]any{"pending": authority.ListPendingRequests()})
		return
	}
	if len(parts) == 3 && parts[2] == "devices" && r.Method == http.MethodGet {
		writeJSON(w, map[string]any{"devices": authority.ListMembers()})
		return
	}
	if len(parts) == 5 && parts[2] == "pending" {
		requestID := parts[3]
		if parts[4] == "approve" && r.Method == http.MethodPost {
			certificate, err := authority.ApprovePending(requestID)
			if err != nil {
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
			writeJSON(w, certificate)
			return
		}
		if parts[4] == "reject" && r.Method == http.MethodPost {
			if err := authority.RejectPending(requestID); err != nil {
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
	}
	if len(parts) == 5 && parts[2] == "devices" && parts[4] == "revoke" && r.Method == http.MethodPost {
		if err := authority.RevokeDevice(parts[3]); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.NotFound(w, r)
}

func (s *Server) handleJoin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 20<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var request struct {
		InvitationJSON string `json:"invitation_json"`
		DeviceName     string `json:"device_name"`
	}
	if err := decoder.Decode(&request); err != nil {
		http.Error(w, "invalid join request", http.StatusBadRequest)
		return
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		http.Error(w, "request must contain one JSON object", http.StatusBadRequest)
		return
	}
	result, err := pairtransport.StartJoin(r.Context(), request.InvitationJSON, request.DeviceName)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusAccepted)
	writeJSON(w, result)
}

func (s *Server) handleControllerHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	result, err := pairtransport.CheckControllerConnection(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, result)
}

func (s *Server) handleJoinStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	result, err := pairtransport.CheckJoin(r.Context())
	if err != nil {
		if member, memberErr := pairtransport.LoadMembershipStatus(); memberErr == nil {
			writeJSON(w, member)
			return
		}
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	writeJSON(w, result)
}

func (s *Server) handleLeaveCluster(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if err := pairtransport.LeaveCluster(r.Context()); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	writeJSON(w, map[string]any{"left": true})
}

func (s *Server) handleInventory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	host, err := s.collector()
	if err != nil {
		http.Error(w, "inventory is temporarily unavailable", http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, host)
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_ = json.NewEncoder(w).Encode(value)
}


func (s *Server) handleControllerBackupExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var request struct {
		Passphrase string `json:"passphrase"`
	}
	if err := decoder.Decode(&request); err != nil {
		http.Error(w, "invalid controller backup request", http.StatusBadRequest)
		return
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		http.Error(w, "backup request must contain exactly one JSON object", http.StatusBadRequest)
		return
	}
	cluster, err := s.clusterStore.Load()
	if err != nil {
		http.Error(w, "only a configured controller can create a controller backup", http.StatusConflict)
		return
	}
	authority, err := s.PairingAuthority()
	if err != nil {
		http.Error(w, "controller authority is unavailable", http.StatusConflict)
		return
	}
	backup, err := authority.ExportControllerBackup(cluster, request.Passphrase)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/vnd.homecluster.controller-backup+json")
	w.Header().Set("Content-Disposition", `attachment; filename="homecluster-controller.hcbak"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Length", strconv.Itoa(len(backup)))
	_, _ = w.Write(backup)
}

func (s *Server) handleControllerBackupRestore(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.ContentLength < 0 || r.ContentLength > pairing.MaxRecoveryBackupBytes {
		http.Error(w, "controller backup requires a Content-Length within the supported size limit", http.StatusLengthRequired)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, pairing.MaxRecoveryBackupBytes)
	encoded, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "could not read controller backup file", http.StatusBadRequest)
		return
	}
	material, err := pairing.DecodeControllerBackup(encoded, r.Header.Get("X-HomeCluster-Backup-Passphrase"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if _, memberErr := pairtransport.LoadMembershipStatus(); memberErr == nil {
		http.Error(w, "leave the currently joined cluster before restoring a controller identity on this computer", http.StatusConflict)
		return
	}
	if err := s.clusterStore.Restore(material.Cluster, material.AuthorityPrivateKey, material.StateJSON); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	s.pairingMu.Lock()
	s.pairing = nil
	s.pairingID = ""
	s.pairingMu.Unlock()
	writeJSON(w, map[string]any{
		"restored": true,
		"cluster": material.Cluster,
		"note": "Controller identity and authority state restored. Re-sync content-addressed artifacts from approved cluster members.",
	})
}
