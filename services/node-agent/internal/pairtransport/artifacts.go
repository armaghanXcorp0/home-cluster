package pairtransport

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/artifactstore"
)

// PublishArtifact uploads a fully verified local artifact to the currently
// paired controller. Exact chunk retries are safe, so an interrupted publish
// can be resumed by calling this function again with the same content digest.
// On the controller computer the local artifact store is already the cluster
// artifact store, so no network copy is necessary.
func PublishArtifact(ctx context.Context, id string) (artifactstore.Manifest, error) {
	if !validArtifactID(id) {
		return artifactstore.Manifest{}, errors.New("artifact ID must be a SHA-256 digest")
	}
	store, err := artifactstore.NewForCurrentUser()
	if err != nil {
		return artifactstore.Manifest{}, err
	}
	manifest, err := store.Get("local", id)
	if err != nil {
		return artifactstore.Manifest{}, err
	}
	if !manifest.Complete {
		return artifactstore.Manifest{}, errors.New("finish verifying the local artifact before publishing it")
	}

	_, _, member, memberErr := readMemberStateFile()
	if errors.Is(memberErr, os.ErrNotExist) {
		// A controller owns the authoritative artifact store on this machine.
		// Its cluster-visible artifacts are served to members by the mTLS API.
		return manifest, nil
	}
	if memberErr != nil {
		return artifactstore.Manifest{}, memberErr
	}

	client, err := newControllerMemberClient(ctx)
	if err != nil {
		return artifactstore.Manifest{}, err
	}
	defer client.close()

	requestBody, err := json.Marshal(manifest.ManifestRequest)
	if err != nil {
		return artifactstore.Manifest{}, err
	}
	response, err := client.request(ctx, http.MethodPost, "/v1/controller/artifacts", requestBody)
	if err != nil {
		return artifactstore.Manifest{}, fmt.Errorf("create artifact on controller: %w", err)
	}
	if response.StatusCode != http.StatusCreated {
		detail, _ := io.ReadAll(io.LimitReader(response.Body, 2048))
		_ = response.Body.Close()
		return artifactstore.Manifest{}, fmt.Errorf("controller rejected artifact manifest (%s): %s", response.Status, strings.TrimSpace(string(detail)))
	}
	var remoteStart artifactstore.Manifest
	if err := json.NewDecoder(io.LimitReader(response.Body, 256<<10)).Decode(&remoteStart); err != nil {
		_ = response.Body.Close()
		return artifactstore.Manifest{}, errors.New("controller returned an invalid artifact manifest")
	}
	_ = response.Body.Close()
	if remoteStart.Complete {
		// The same completed digest may already be stored by the controller or
		// another member. Content is immutable, so publishing can finish here.
		return remoteStart, nil
	}
	if remoteStart.OwnerDeviceID != member.DeviceID {
		return artifactstore.Manifest{}, errors.New("controller artifact is already being uploaded by another member")
	}

	for index := range manifest.ChunkSHA256 {
		chunk, err := store.ReadChunk("local", id, index)
		if err != nil {
			return artifactstore.Manifest{}, fmt.Errorf("read local artifact chunk %d: %w", index, err)
		}
		path := fmt.Sprintf("/v1/controller/artifacts/%s/chunks/%d", id, index)
		response, err := client.request(ctx, http.MethodPut, path, chunk)
		if err != nil {
			return artifactstore.Manifest{}, fmt.Errorf("upload artifact chunk %d: %w", index, err)
		}
		if response.StatusCode != http.StatusNoContent {
			detail, _ := io.ReadAll(io.LimitReader(response.Body, 2048))
			_ = response.Body.Close()
			return artifactstore.Manifest{}, fmt.Errorf("controller rejected artifact chunk %d (%s): %s", index, response.Status, strings.TrimSpace(string(detail)))
		}
		_ = response.Body.Close()
	}

	response, err = client.request(ctx, http.MethodPost, "/v1/controller/artifacts/"+id+"/complete", nil)
	if err != nil {
		return artifactstore.Manifest{}, fmt.Errorf("finalize artifact on controller: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		detail, _ := io.ReadAll(io.LimitReader(response.Body, 2048))
		return artifactstore.Manifest{}, fmt.Errorf("controller could not verify the artifact (%s): %s", response.Status, strings.TrimSpace(string(detail)))
	}
	var remote artifactstore.Manifest
	if err := json.NewDecoder(io.LimitReader(response.Body, 256<<10)).Decode(&remote); err != nil {
		return artifactstore.Manifest{}, errors.New("controller returned an invalid finalized artifact manifest")
	}
	return remote, nil
}

// SyncArtifact downloads a cluster-visible artifact from the paired controller.
// The local store independently checks each chunk and the complete digest
// before marking the artifact available to local workflows.
func SyncArtifact(ctx context.Context, id string) (artifactstore.Manifest, error) {
	if !validArtifactID(id) {
		return artifactstore.Manifest{}, errors.New("artifact ID must be a SHA-256 digest")
	}
	client, err := newControllerMemberClient(ctx)
	if err != nil {
		return artifactstore.Manifest{}, err
	}
	defer client.close()

	response, err := client.request(ctx, http.MethodGet, "/v1/controller/artifacts/"+id, nil)
	if err != nil {
		return artifactstore.Manifest{}, fmt.Errorf("read artifact manifest from controller: %w", err)
	}
	if response.StatusCode != http.StatusOK {
		_ = response.Body.Close()
		return artifactstore.Manifest{}, fmt.Errorf("artifact is not available from the controller (%s)", response.Status)
	}
	var remote artifactstore.Manifest
	decodeErr := json.NewDecoder(io.LimitReader(response.Body, 256<<10)).Decode(&remote)
	_ = response.Body.Close()
	if decodeErr != nil || remote.SHA256 != id || !remote.Complete {
		return artifactstore.Manifest{}, errors.New("controller returned an incomplete or invalid artifact manifest")
	}

	store, err := artifactstore.NewForCurrentUser()
	if err != nil {
		return artifactstore.Manifest{}, err
	}
	local, err := store.Create("local", remote.ManifestRequest)
	if err != nil {
		return artifactstore.Manifest{}, fmt.Errorf("prepare local artifact transfer: %w", err)
	}
	if local.Complete {
		return local, nil
	}

	for index := range remote.ChunkSHA256 {
		path := fmt.Sprintf("/v1/controller/artifacts/%s/chunks/%d", id, index)
		response, err := client.request(ctx, http.MethodGet, path, nil)
		if err != nil {
			return artifactstore.Manifest{}, fmt.Errorf("download artifact chunk %d: %w", index, err)
		}
		if response.StatusCode != http.StatusOK {
			_ = response.Body.Close()
			return artifactstore.Manifest{}, fmt.Errorf("controller could not provide artifact chunk %d (%s)", index, response.Status)
		}
		chunk, readErr := io.ReadAll(io.LimitReader(response.Body, artifactstore.ChunkSize+1))
		_ = response.Body.Close()
		if readErr != nil {
			return artifactstore.Manifest{}, fmt.Errorf("read artifact chunk %d: %w", index, readErr)
		}
		if int64(len(chunk)) > artifactstore.ChunkSize {
			return artifactstore.Manifest{}, fmt.Errorf("artifact chunk %d exceeds the size limit", index)
		}
		if err := store.PutChunk("local", id, index, int64(len(chunk)), bytes.NewReader(chunk)); err != nil {
			return artifactstore.Manifest{}, fmt.Errorf("verify local artifact chunk %d: %w", index, err)
		}
	}
	finalized, err := store.Finalize("local", id)
	if err != nil {
		return artifactstore.Manifest{}, fmt.Errorf("verify downloaded artifact: %w", err)
	}
	return finalized, nil
}

func validArtifactID(id string) bool {
	if len(id) != 64 || strings.ToLower(id) != id {
		return false
	}
	decoded, err := hex.DecodeString(id)
	return err == nil && len(decoded) == 32
}


// ListControllerArtifacts returns the manifests visible to this paired member
// on the pinned controller. The controller never returns incomplete artifacts.
func ListControllerArtifacts(ctx context.Context) ([]artifactstore.Manifest, error) {
	client, err := newControllerMemberClient(ctx)
	if err != nil {
		return nil, err
	}
	defer client.close()
	response, err := client.request(ctx, http.MethodGet, "/v1/controller/artifacts", nil)
	if err != nil {
		return nil, fmt.Errorf("list controller artifacts: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("controller rejected artifact listing (%s)", response.Status)
	}
	var result struct {
		Artifacts []artifactstore.Manifest `json:"artifacts"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&result); err != nil {
		return nil, errors.New("controller returned an invalid artifact list")
	}
	for _, manifest := range result.Artifacts {
		if !manifest.Complete || !validArtifactID(manifest.SHA256) {
			return nil, errors.New("controller artifact list contains an incomplete or invalid artifact")
		}
	}
	return result.Artifacts, nil
}
