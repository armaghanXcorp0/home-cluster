package localapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/inventory"
)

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
