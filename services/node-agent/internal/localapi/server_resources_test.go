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


func TestResourceSharingEndpointIsOptInForPairedMembers(t *testing.T) {
	isolateUserConfigDirectory(t)
	token := strings.Repeat("2", 64)
	server, err := NewServer(token, "test", inventory.Collect)
	if err != nil { t.Fatal(err) }
	handler := server.authenticated(http.HandlerFunc(server.handleResourceSharing))

	get := httptest.NewRequest(http.MethodGet, "/v1/resources/sharing", nil)
	get.RemoteAddr = "127.0.0.1:53003"
	get.Header.Set("Authorization", "Bearer "+token)
	getResponse := httptest.NewRecorder()
	handler.ServeHTTP(getResponse, get)
	if getResponse.Code != http.StatusOK { t.Fatalf("sharing GET status = %d", getResponse.Code) }
	var current map[string]any
	if err := json.Unmarshal(getResponse.Body.Bytes(), &current); err != nil { t.Fatal(err) }
	if current["is_member"] != false || current["enabled"] != false {
		t.Fatalf("unpaired computer should report sharing disabled: %+v", current)
	}

	post := httptest.NewRequest(http.MethodPost, "/v1/resources/sharing", strings.NewReader(`{"enabled":true}`))
	post.RemoteAddr = "127.0.0.1:53003"
	post.Header.Set("Authorization", "Bearer "+token)
	post.Header.Set("Content-Type", "application/json")
	postResponse := httptest.NewRecorder()
	handler.ServeHTTP(postResponse, post)
	if postResponse.Code != http.StatusConflict { t.Fatalf("unpaired sharing POST status = %d, want %d", postResponse.Code, http.StatusConflict) }
}
