package artifactstore

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	store, err := NewAtPathForTesting(filepath.Join(t.TempDir(), "artifacts"))
	if err != nil { t.Fatal(err) }
	return store
}

func buildRequest(data []byte, name string, visibility Visibility) ManifestRequest {
	chunks := make([]string, 0, (len(data)+int(ChunkSize)-1)/int(ChunkSize))
	for offset := 0; offset < len(data); offset += int(ChunkSize) {
		end := min(offset+int(ChunkSize), len(data))
		sum := sha256.Sum256(data[offset:end])
		chunks = append(chunks, hex.EncodeToString(sum[:]))
	}
	full := sha256.Sum256(data)
	return ManifestRequest{
		SHA256: hex.EncodeToString(full[:]), Name: name, Kind: KindDataset,
		Visibility: visibility, SizeBytes: int64(len(data)), ChunkSHA256: chunks,
	}
}

func uploadAll(t *testing.T, store *Store, owner string, request ManifestRequest, data []byte) Manifest {
	t.Helper()
	_, err := store.Create(owner, request)
	if err != nil { t.Fatal(err) }
	for index := range request.ChunkSHA256 {
		start := index * int(ChunkSize)
		end := min(start+int(ChunkSize), len(data))
		chunk := data[start:end]
		if err := store.PutChunk(owner, request.SHA256, index, int64(len(chunk)), bytes.NewReader(chunk)); err != nil {
			t.Fatalf("PutChunk(%d): %v", index, err)
		}
	}
	complete, err := store.Finalize(owner, request.SHA256)
	if err != nil { t.Fatal(err) }
	return complete
}

func TestChunkedArtifactRoundTripAndResume(t *testing.T) {
	store := newTestStore(t)
	data := bytes.Repeat([]byte("homecluster-dataset-"), int(ChunkSize)/20+123)
	data = data[:int(ChunkSize)+321]
	request := buildRequest(data, "training-data.bin", VisibilityCluster)

	manifest, err := store.Create("node-controller", request)
	if err != nil { t.Fatal(err) }
	if manifest.Complete { t.Fatal("new manifest must be incomplete") }

	first := data[:int(ChunkSize)]
	if err := store.PutChunk("node-controller", request.SHA256, 0, int64(len(first)), bytes.NewReader(first)); err != nil {
		t.Fatal(err)
	}
	// Retrying the exact same chunk is safe and idempotent.
	if err := store.PutChunk("node-controller", request.SHA256, 0, int64(len(first)), bytes.NewReader(first)); err != nil {
		t.Fatalf("idempotent chunk retry failed: %v", err)
	}
	if _, err := store.Finalize("node-controller", request.SHA256); err == nil {
		t.Fatal("cannot finalize while a chunk is missing")
	}
	if err := store.PutChunk("node-controller", request.SHA256, 1, int64(len(data)-len(first)), bytes.NewReader(data[len(first):])); err != nil {
		t.Fatal(err)
	}
	complete, err := store.Finalize("node-controller", request.SHA256)
	if err != nil || !complete.Complete { t.Fatalf("Finalize() = %+v, %v", complete, err) }

	got, err := store.ReadChunk("node-worker", request.SHA256, 1)
	if err != nil || !bytes.Equal(got, data[int(ChunkSize):]) {
		t.Fatalf("cluster-visible chunk download failed: %v", err)
	}
	if _, err := store.Get("node-worker", request.SHA256); err != nil {
		t.Fatalf("cluster member cannot read shared manifest: %v", err)
	}
}

func TestPrivateArtifactCannotBeReadByOtherMember(t *testing.T) {
	store := newTestStore(t)
	data := []byte("private checkpoint")
	request := buildRequest(data, "private.ckpt", VisibilityPrivate)
	uploadAll(t, store, "owner", request, data)

	if _, err := store.Get("other-member", request.SHA256); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("private artifact must appear unavailable to other members, got %v", err)
	}
	if _, err := store.ReadChunk("other-member", request.SHA256, 0); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("private chunk must appear unavailable to other members, got %v", err)
	}
	if _, err := store.Get("owner", request.SHA256); err != nil {
		t.Fatalf("owner cannot read private artifact: %v", err)
	}
}

func TestRejectInvalidAndTamperedChunks(t *testing.T) {
	store := newTestStore(t)
	data := []byte("expected payload")
	request := buildRequest(data, "model.bin", VisibilityCluster)
	if _, err := store.Create("owner", request); err != nil { t.Fatal(err) }

	if err := store.PutChunk("intruder", request.SHA256, 0, int64(len(data)), bytes.NewReader(data)); err == nil {
		t.Fatal("non-owner uploaded a chunk")
	}
	if err := store.PutChunk("owner", request.SHA256, 0, int64(len(data)), bytes.NewReader([]byte("tampered payload"))); err == nil {
		t.Fatal("tampered chunk passed checksum verification")
	}
	if err := store.PutChunk("owner", request.SHA256, 1, 1, bytes.NewReader(data)); err == nil {
		t.Fatal("out-of-range chunk index accepted")
	}
	if _, err := store.Finalize("owner", request.SHA256); err == nil {
		t.Fatal("incomplete artifact was finalized")
	}
}

func TestRejectUnsafeManifest(t *testing.T) {
	store := newTestStore(t)
	valid := buildRequest([]byte("payload"), "valid.bin", VisibilityPrivate)

	cases := []struct{name string; mutate func(*ManifestRequest)}{
		{"path traversal name", func(m *ManifestRequest) { m.Name = "../secret" }},
		{"invalid kind", func(m *ManifestRequest) { m.Kind = "executable" }},
		{"invalid visibility", func(m *ManifestRequest) { m.Visibility = "public-internet" }},
		{"uppercase digest", func(m *ManifestRequest) { m.SHA256 = string(bytes.ToUpper([]byte(m.SHA256))) }},
		{"missing chunk hash", func(m *ManifestRequest) { m.ChunkSHA256 = nil }},
		{"negative size", func(m *ManifestRequest) { m.SizeBytes = -1 }},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			request := valid
			request.ChunkSHA256 = append([]string(nil), valid.ChunkSHA256...)
			test.mutate(&request)
			if _, err := store.Create("owner", request); err == nil {
				t.Fatal("unsafe manifest was accepted")
			}
		})
	}
}

func TestOwnerOnlyDeleteAndListVisibility(t *testing.T) {
	store := newTestStore(t)
	privateData := []byte("private")
	private := buildRequest(privateData, "private.bin", VisibilityPrivate)
	uploadAll(t, store, "owner", private, privateData)

	clusterData := []byte("shared")
	cluster := buildRequest(clusterData, "shared.bin", VisibilityCluster)
	uploadAll(t, store, "owner", cluster, clusterData)

	list, err := store.List("other")
	if err != nil || len(list) != 1 || list[0].SHA256 != cluster.SHA256 {
		t.Fatalf("visible list = %+v, %v", list, err)
	}
	if err := store.Delete("other", cluster.SHA256); err == nil {
		t.Fatal("non-owner deleted an artifact")
	}
	if err := store.Delete("owner", private.SHA256); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Get("owner", private.SHA256); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("deleted artifact still exists: %v", err)
	}
}

func TestCorruptStoredChunkCannotBeFinalized(t *testing.T) {
	store := newTestStore(t)
	data := []byte("known data")
	request := buildRequest(data, "corrupt.bin", VisibilityCluster)
	if _, err := store.Create("owner", request); err != nil { t.Fatal(err) }
	if err := store.PutChunk("owner", request.SHA256, 0, int64(len(data)), bytes.NewReader(data)); err != nil { t.Fatal(err) }
	chunkPath := store.chunkPath(request.SHA256, 0)
	if err := os.WriteFile(chunkPath, []byte("corrupt!!"), 0o600); err != nil { t.Fatal(err) }
	if _, err := store.Finalize("owner", request.SHA256); err == nil {
		t.Fatal("corrupt on-disk chunk was finalized")
	}
}


func TestCompletedClusterArtifactCanBeReusedByAnotherMember(t *testing.T) {
	store := newTestStore(t)
	data := []byte("same content is stored once")
	request := buildRequest(data, "shared-model.bin", VisibilityCluster)
	original := uploadAll(t, store, "member-a", request, data)
	reused, err := store.Create("member-b", request)
	if err != nil {
		t.Fatalf("second member could not reuse completed content: %v", err)
	}
	if reused.SHA256 != original.SHA256 || reused.OwnerDeviceID != "member-a" || !reused.Complete {
		t.Fatalf("shared content must retain its original immutable owner: %+v", reused)
	}
	if err := store.Delete("member-b", request.SHA256); err == nil {
		t.Fatal("second member must not be allowed to delete the original member's artifact")
	}
	if _, err := store.ReadChunk("member-b", request.SHA256, 0); err != nil {
		t.Fatalf("second member should be able to read the shared chunk: %v", err)
	}
}

func TestIncompleteArtifactCannotBeReusedByDifferentOwner(t *testing.T) {
	store := newTestStore(t)
	data := []byte("not complete yet")
	request := buildRequest(data, "pending.bin", VisibilityCluster)
	if _, err := store.Create("member-a", request); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create("member-b", request); err == nil {
		t.Fatal("a different member must not take ownership of an incomplete artifact")
	}
}
