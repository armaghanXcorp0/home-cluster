package localapi

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/inventory"
)

const (
	ListenAddress = "127.0.0.1:38291"
	Protocol      = "homecluster.local.v1"
)

type Health struct {
	Status        string    `json:"status"`
	Protocol      string    `json:"protocol"`
	AgentVersion  string    `json:"agent_version"`
	ServerTimeUTC time.Time `json:"server_time_utc"`
}

type Server struct {
	token     string
	version   string
	collector func() (inventory.HostInventory, error)
	http      *http.Server
}

func NewServer(token, version string, collector func() (inventory.HostInventory, error)) (*Server, error) {
	if len(token) != 64 {
		return nil, errors.New("agent token must be a 256-bit hex string")
	}
	if collector == nil {
		return nil, errors.New("inventory collector is required")
	}

	server := &Server{token: token, version: version, collector: collector}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/health", server.handleHealth)
	mux.HandleFunc("/v1/inventory", server.handleInventory)
	server.http = &http.Server{
		Addr:              ListenAddress,
		Handler:           server.authenticated(mux),
		ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      5 * time.Second,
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
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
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

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, Health{
		Status:        "ok",
		Protocol:      Protocol,
		AgentVersion:  s.version,
		ServerTimeUTC: time.Now().UTC(),
	})
}

func (s *Server) handleInventory(w http.ResponseWriter, _ *http.Request) {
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
