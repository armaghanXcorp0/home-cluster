package trainingcore

import (
	"testing"

	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/artifactstore"
)

func TestCheckpointIsPersistedAsVerifiedArtifact(t *testing.T) {
	store, err := artifactstore.NewAtPathForTesting(t.TempDir() + "/artifacts")
	if err != nil {
		t.Fatal(err)
	}
	want := testCheckpoint(t)
	manifest, err := SaveCheckpointArtifact(store, "controller-device", "run-checkpoint.hcc", artifactstore.VisibilityCluster, want)
	if err != nil {
		t.Fatal(err)
	}
	if !manifest.Complete || manifest.Kind != artifactstore.KindCheckpoint ||
		manifest.Visibility != artifactstore.VisibilityCluster || manifest.SizeBytes == 0 {
		t.Fatalf("checkpoint artifact manifest is not complete and cluster-visible: %+v", manifest)
	}

	got, err := LoadCheckpointArtifact(store, "another-approved-member", manifest.SHA256)
	if err != nil {
		t.Fatal(err)
	}
	if got.RunID != want.RunID || got.CommittedStep != want.CommittedStep ||
		got.DatasetSHA256 != want.DatasetSHA256 || got.TokenizerSHA256 != want.TokenizerSHA256 {
		t.Fatal("checkpoint artifact did not preserve its run metadata")
	}
	wantDigest, err := ModelDigest(want.Model)
	if err != nil {
		t.Fatal(err)
	}
	gotDigest, err := ModelDigest(got.Model)
	if err != nil {
		t.Fatal(err)
	}
	if gotDigest != wantDigest {
		t.Fatal("checkpoint artifact changed model weights")
	}

	reused, err := SaveCheckpointArtifact(store, "controller-device", "run-checkpoint.hcc", artifactstore.VisibilityCluster, want)
	if err != nil {
		t.Fatal(err)
	}
	if reused.SHA256 != manifest.SHA256 || !reused.Complete {
		t.Fatal("saving the same checkpoint twice was not idempotent")
	}
}

func TestCheckpointArtifactDoesNotLeakPrivateCheckpoint(t *testing.T) {
	store, err := artifactstore.NewAtPathForTesting(t.TempDir() + "/artifacts")
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := SaveCheckpointArtifact(store, "owner-device", "private-checkpoint.hcc", artifactstore.VisibilityPrivate, testCheckpoint(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := LoadCheckpointArtifact(store, "other-device", manifest.SHA256); err == nil {
		t.Fatal("private checkpoint was readable by another device")
	}
}
