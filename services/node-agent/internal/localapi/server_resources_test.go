package localapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/inventory"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/resources"
)

func TestResourcesEndpointRequiresLocalTokenAndReturnsRealSnapshot(t *testing.T) {
	isolateUserConfigDirectory(t)
	token := strings.Repeat("f", 64)
	server, err := NewServer(token, "test", inventory.Collect)
	if err != nil {
		t.Fatal(err)
	}
	handler := server.authenticated(http.HandlerFunc(server.handleResources))

	unauthorized := httptest.NewRequest(http.MethodGet, "/v1/resources", nil)
	unauthorized.RemoteAddr = "127.0.0.1:53001"
	unauthorizedResponse := httptest.NewRecorder()
	handler.ServeHTTP(unauthorizedResponse, unauthorized)
	if unauthorizedResponse.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized status = %d, want %d", unauthorizedResponse.Code, http.StatusUnauthorized)
	}

	valid := httptest.NewRequest(http.MethodGet, "/v1/resources", nil)
	valid.RemoteAddr = "127.0.0.1:53001"
	valid.Header.Set("Authorization", "Bearer "+token)
	validResponse := httptest.NewRecorder()
	handler.ServeHTTP(validResponse, valid)
	if validResponse.Code != http.StatusOK {
		t.Fatalf("resources status = %d, body = %s", validResponse.Code, validResponse.Body.String())
	}
	var snapshot resources.Snapshot
	if err := json.Unmarshal(validResponse.Body.Bytes(), &snapshot); err != nil {
		t.Fatalf("decode resource snapshot: %v", err)
	}
	if snapshot.CPU.LogicalProcessors < 1 || snapshot.Memory.TotalBytes == 0 {
		t.Fatalf("resource response is missing real host measurements: %+v", snapshot)
	}
}

func TestResourcesEndpointRejectsNonGetMethod(t *testing.T) {
	isolateUserConfigDirectory(t)
	token := strings.Repeat("1", 64)
	server, err := NewServer(token, "test", inventory.Collect)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/v1/resources", nil)
	request.RemoteAddr = "127.0.0.1:53002"
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	server.authenticated(http.HandlerFunc(server.handleResources)).ServeHTTP(response, request)
	if response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("resources POST status = %d, want %d", response.Code, http.StatusMethodNotAllowed)
	}
}
