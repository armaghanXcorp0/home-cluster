package trainingcore

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/artifactstore"
)

// SaveCheckpointArtifact encodes a committed checkpoint and stores it as a
// content-addressed checkpoint artifact. The artifact store verifies every
// chunk and the complete file digest before it becomes visible as complete.
func SaveCheckpointArtifact(store *artifactstore.Store, owner, name string, visibility artifactstore.Visibility, checkpoint Checkpoint) (artifactstore.Manifest, error) {
	if store == nil {
		return artifactstore.Manifest{}, errors.New("checkpoint artifact store is required")
	}
	if name == "" {
		name = "tiny-byte-lm-checkpoint.hcc"
	}
	encoded, err := EncodeCheckpoint(checkpoint)
	if err != nil {
		return artifactstore.Manifest{}, err
	}
	fileDigest := sha256.Sum256(encoded)
	id := hex.EncodeToString(fileDigest[:])
	chunkHashes := make([]string, 0, (len(encoded)+int(artifactstore.ChunkSize)-1)/int(artifactstore.ChunkSize))
	for offset := 0; offset < len(encoded); offset += int(artifactstore.ChunkSize) {
		end := min(offset+int(artifactstore.ChunkSize), len(encoded))
		digest := sha256.Sum256(encoded[offset:end])
		chunkHashes = append(chunkHashes, hex.EncodeToString(digest[:]))
	}
	request := artifactstore.ManifestRequest{
		SHA256: id,
		Name: name,
		Kind: artifactstore.KindCheckpoint,
		Visibility: visibility,
		SizeBytes: int64(len(encoded)),
		ChunkSHA256: chunkHashes,
	}
	manifest, err := store.Create(owner, request)
	if err != nil {
		return artifactstore.Manifest{}, fmt.Errorf("create checkpoint artifact manifest: %w", err)
	}
	if manifest.Complete {
		return manifest, nil
	}
	if manifest.OwnerDeviceID != owner {
		return artifactstore.Manifest{}, errors.New("an incomplete checkpoint artifact belongs to another owner")
	}
	for index := range chunkHashes {
		start := index * int(artifactstore.ChunkSize)
		end := min(start+int(artifactstore.ChunkSize), len(encoded))
		chunk := encoded[start:end]
		if err := store.PutChunk(owner, id, index, int64(len(chunk)), bytes.NewReader(chunk)); err != nil {
			return artifactstore.Manifest{}, fmt.Errorf("store checkpoint chunk %d: %w", index, err)
		}
	}
	complete, err := store.Finalize(owner, id)
	if err != nil {
		return artifactstore.Manifest{}, fmt.Errorf("verify completed checkpoint artifact: %w", err)
	}
	return complete, nil
}

// LoadCheckpointArtifact reads a complete checkpoint artifact and verifies
// both the artifact-store content digest and the checkpoint envelope digest.
func LoadCheckpointArtifact(store *artifactstore.Store, requester, id string) (Checkpoint, error) {
	if store == nil {
		return Checkpoint{}, errors.New("checkpoint artifact store is required")
	}
	manifest, err := store.Get(requester, id)
	if err != nil {
		return Checkpoint{}, err
	}
	if !manifest.Complete || manifest.Kind != artifactstore.KindCheckpoint {
		return Checkpoint{}, errors.New("artifact is not a completed checkpoint")
	}
	if manifest.SizeBytes < 1 || manifest.SizeBytes > MaxCheckpointBytes+64<<10 {
		return Checkpoint{}, errors.New("checkpoint artifact size is outside the supported range")
	}
	encoded := make([]byte, 0, manifest.SizeBytes)
	for index := range manifest.ChunkSHA256 {
		chunk, err := store.ReadChunk(requester, id, index)
		if err != nil {
			return Checkpoint{}, fmt.Errorf("read checkpoint chunk %d: %w", index, err)
		}
		encoded = append(encoded, chunk...)
	}
	digest := sha256.Sum256(encoded)
	if hex.EncodeToString(digest[:]) != manifest.SHA256 || int64(len(encoded)) != manifest.SizeBytes {
		return Checkpoint{}, errors.New("checkpoint artifact failed whole-file verification")
	}
	checkpoint, err := DecodeCheckpoint(encoded)
	if err != nil {
		return Checkpoint{}, fmt.Errorf("decode checkpoint artifact: %w", err)
	}
	return checkpoint, nil
}
