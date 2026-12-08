package localapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/inventory"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/storage"
)

func TestStorageAPIAddsListsBrowsesAndRemovesFolders(t *testing.T) {
	isolateUserConfigDirectory(t)
	token := strings.Repeat("a", 64)
	server, err := NewServer(token, "test", inventory.Collect)
	if err != nil { t.Fatal(err) }
	shareRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(shareRoot, "hello.txt"), []byte("hello"), 0o600); err != nil { t.Fatal(err) }

	post := httptest.NewRequest(http.MethodPost, "/v1/storage/shares", strings.NewReader(`{"path":`+mustJSON(t, shareRoot)+`, "name":"Reports"}`))
	post.RemoteAddr = "127.0.0.1:53100"
	post.Header.Set("Authorization", "Bearer "+token)
	postResponse := httptest.NewRecorder()
	server.authenticated(http.HandlerFunc(server.handleStorageShares)).ServeHTTP(postResponse, post)
	if postResponse.Code != http.StatusOK { t.Fatalf("add share status = %d, body = %s", postResponse.Code, postResponse.Body.String()) }
	var created storage.Share
	if err := json.Unmarshal(postResponse.Body.Bytes(), &created); err != nil { t.Fatal(err) }

	get := httptest.NewRequest(http.MethodGet, "/v1/storage/shares", nil)
	get.RemoteAddr = "127.0.0.1:53100"
	get.Header.Set("Authorization", "Bearer "+token)
	getResponse := httptest.NewRecorder()
	server.authenticated(http.HandlerFunc(server.handleStorageShares)).ServeHTTP(getResponse, get)
	if getResponse.Code != http.StatusOK { t.Fatalf("list shares status = %d", getResponse.Code) }

	entries := httptest.NewRequest(http.MethodGet, "/v1/storage/shares/"+created.ID+"/entries", nil)
	entries.RemoteAddr = "127.0.0.1:53100"
	entries.Header.Set("Authorization", "Bearer "+token)
	entriesResponse := httptest.NewRecorder()
	server.authenticated(http.HandlerFunc(server.handleStorageShare)).ServeHTTP(entriesResponse, entries)
	if entriesResponse.Code != http.StatusOK || !strings.Contains(entriesResponse.Body.String(), "hello.txt") {
		t.Fatalf("list entries status = %d, body = %s", entriesResponse.Code, entriesResponse.Body.String())
	}

	remove := httptest.NewRequest(http.MethodPost, "/v1/storage/shares/"+created.ID+"/remove", nil)
	remove.RemoteAddr = "127.0.0.1:53100"
	remove.Header.Set("Authorization", "Bearer "+token)
	removeResponse := httptest.NewRecorder()
	server.authenticated(http.HandlerFunc(server.handleStorageShare)).ServeHTTP(removeResponse, remove)
	if removeResponse.Code != http.StatusNoContent { t.Fatalf("remove status = %d, body = %s", removeResponse.Code, removeResponse.Body.String()) }
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil { t.Fatal(err) }
	return string(data)
}
