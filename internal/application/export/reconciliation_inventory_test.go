package export

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type inventoryReferences struct {
	keys []string
	err  error
}

func (r inventoryReferences) ReadAvailableStorageKeys(_ context.Context, max int) ([]string, error) {
	if r.err != nil {
		return nil, r.err
	}
	if len(r.keys) > max {
		return nil, errors.New("reference limit exceeded")
	}
	return append([]string(nil), r.keys...), nil
}

func TestArtifactInventoryClassifiesPublishedAndMissingArtifactsReadOnly(t *testing.T) {
	root, staging := t.TempDir(), t.TempDir()
	referenced := "a6c7d4f1-4f6e-4b82-9e1b-4f1d8c0a1234"
	orphan := "b6c7d4f1-4f6e-4b82-9e1b-4f1d8c0a1234"
	if err := os.WriteFile(filepath.Join(root, referenced+".xlsx"), []byte("valid"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, orphan+".xlsx"), []byte("orphan"), 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	inventory, err := NewArtifactInventory(inventoryReferences{keys: []string{referenced, "c6c7d4f1-4f6e-4b82-9e1b-4f1d8c0a1234"}}, InventoryConfig{
		StorageDir: root, StagingDir: staging, GracePeriod: time.Hour, Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := inventory.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !got.Complete {
		t.Fatal("inventory is incomplete")
	}
	classes := map[string]int{}
	for _, entry := range got.Entries {
		classes[entry.Class]++
	}
	if classes[InventoryReferencedAvailable] != 1 || classes[InventoryOrphanCandidate] != 1 || classes[InventoryMissingReferencedArtifact] != 1 {
		t.Fatalf("unexpected classifications: %#v", classes)
	}
	if _, err := os.Stat(filepath.Join(root, orphan+".xlsx")); err != nil {
		t.Fatalf("inventory modified orphan candidate: %v", err)
	}
}

func TestArtifactInventoryClassifiesOldTemporaryAndStagingFiles(t *testing.T) {
	root, staging := t.TempDir(), t.TempDir()
	tempName := ".a6c7d4f1-4f6e-4b82-9e1b-4f1d8c0a1234.tmp"
	stageName := "a6c7d4f1-4f6e-4b82-9e1b-4f1d8c0a1234-b6c7d4f1-4f6e-4b82-9e1b-4f1d8c0a1234-c6c7d4f1-4f6e-4b82-9e1b-4f1d8c0a1234.xlsx"
	for dir, name := range map[string]string{root: tempName, staging: stageName} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("candidate"), 0o600); err != nil {
			t.Fatal(err)
		}
		old := time.Now().Add(-48 * time.Hour)
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}
	inventory, err := NewArtifactInventory(inventoryReferences{}, InventoryConfig{StorageDir: root, StagingDir: staging, GracePeriod: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	got, err := inventory.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	classes := map[string]int{}
	for _, entry := range got.Entries {
		classes[entry.Class]++
	}
	if classes[InventoryStaleTempCandidate] != 1 || classes[InventoryStagingCandidate] != 1 {
		t.Fatalf("unexpected candidate classifications: %#v", classes)
	}
}

func TestArtifactInventoryFailsClosedOnBoundsAndDatabaseErrors(t *testing.T) {
	root, staging := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "unrecognized"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "another-unrecognized"), []byte("y"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		refs inventoryReferences
		max  int
		want error
	}{
		{name: "database", refs: inventoryReferences{err: errors.New("database unavailable")}, max: 10, want: ErrInventoryIncomplete},
		{name: "bound", refs: inventoryReferences{}, max: 1, want: ErrInventoryIncomplete},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inventory, err := NewArtifactInventory(tc.refs, InventoryConfig{StorageDir: root, StagingDir: staging, MaxEntries: tc.max})
			if err != nil {
				t.Fatal(err)
			}
			got, err := inventory.Run(context.Background())
			if !errors.Is(err, tc.want) || got.Complete {
				t.Fatalf("Run() = (%+v, %v), want incomplete %v", got, err, tc.want)
			}
		})
	}
}

func TestArtifactInventoryRejectsSymlinkRootAndHonorsCancellation(t *testing.T) {
	root, staging := t.TempDir(), t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(root, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	inventory, err := NewArtifactInventory(inventoryReferences{}, InventoryConfig{StorageDir: link, StagingDir: staging})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := inventory.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("Run() error = %v, want symlink rejection", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	inventory, err = NewArtifactInventory(inventoryReferences{}, InventoryConfig{StorageDir: root, StagingDir: staging})
	if err != nil {
		t.Fatal(err)
	}
	got, err := inventory.Run(ctx)
	if err == nil || got.Complete {
		t.Fatalf("cancelled Run() = (%+v, %v), want incomplete error", got, err)
	}
}
