package localapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"os"
	"time"

	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/inventory"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/clusterstate"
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

func TestClusterEndpointCreatesAndLoadsLocalCluster(t *testing.T) {
	oldConfig := os.Getenv("XDG_CONFIG_HOME")
	configRoot := t.TempDir()
	if err := os.Setenv("XDG_CONFIG_HOME", configRoot); err != nil { t.Fatal(err) }
	defer os.Setenv("XDG_CONFIG_HOME", oldConfig)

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
	oldConfig := os.Getenv("XDG_CONFIG_HOME")
	configRoot := t.TempDir()
	if err := os.Setenv("XDG_CONFIG_HOME", configRoot); err != nil { t.Fatal(err) }
	defer os.Setenv("XDG_CONFIG_HOME", oldConfig)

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
