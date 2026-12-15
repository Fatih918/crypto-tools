package storage

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestLocalFSPutAndOpenVerified(t *testing.T) {
	store, err := NewLocalFS(filepath.Join(t.TempDir(), "artifacts"))
	if err != nil {
		t.Fatalf("NewLocalFS() error = %v", err)
	}
	want := "valid xlsx artifact bytes"
	artifact, err := store.Put(context.Background(), strings.NewReader(want), 1024)
	if err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	if !validKey(artifact.Key) || artifact.Bytes != int64(len(want)) || len(artifact.SHA256) != 64 {
		t.Fatalf("Put() returned invalid metadata: %+v", artifact)
	}
	info, err := os.Stat(filepath.Join(store.root, artifact.Key+".xlsx"))
	if err != nil {
		t.Fatalf("stat published artifact: %v", err)
	}
	// On Unix, Go exposes the POSIX permission bits set by OpenFile(0600).
	// Windows reports its normalized file mode here; access restrictions are
	// represented by ACLs and cannot be asserted through FileMode.Perm().
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("artifact permissions = %o, want 600", info.Mode().Perm())
	}

	reader, err := store.OpenVerified(context.Background(), artifact.Key, artifact.SHA256, artifact.Bytes)
	if err != nil {
		t.Fatalf("OpenVerified() error = %v", err)
	}
	defer reader.Close()
	got, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read verified artifact: %v", err)
	}
	if string(got) != want {
		t.Fatalf("artifact bytes = %q, want %q", got, want)
	}
}

func TestLocalFSRejectsIntegrityMismatch(t *testing.T) {
	store, err := NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	artifact, err := store.Put(context.Background(), strings.NewReader("content"), 100)
	if err != nil {
		t.Fatal(err)
	}
	if reader, err := store.OpenVerified(context.Background(), artifact.Key, strings.Repeat("0", 64), artifact.Bytes); err == nil {
		reader.Close()
		t.Fatal("OpenVerified() accepted an incorrect digest")
	} else if !errors.Is(err, ErrIntegrity) {
		t.Fatalf("OpenVerified() error = %v, want ErrIntegrity", err)
	}
	if _, err := store.OpenVerified(context.Background(), artifact.Key, artifact.SHA256, artifact.Bytes+1); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("OpenVerified() size error = %v, want ErrIntegrity", err)
	}
}

func TestLocalFSPutRejectsEmptyAndOversizedArtifacts(t *testing.T) {
	store, err := NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name string
		data string
		max  int64
		want error
	}{
		{name: "empty", data: "", max: 10, want: ErrEmptyArtifact},
		{name: "oversized", data: "more than limit", max: 4, want: ErrTooLarge},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := store.Put(context.Background(), strings.NewReader(test.data), test.max); !errors.Is(err, test.want) {
				t.Fatalf("Put() error = %v, want %v", err, test.want)
			}
			entries, err := os.ReadDir(store.root)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 0 {
				t.Fatalf("failed write left artifacts behind: %v", entries)
			}
		})
	}
}

func TestLocalFSRejectsInvalidKeysAndDeletesIdempotently(t *testing.T) {
	store, err := NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"", "../escape", "not-a-uuid", "A6C7D4F1-4F6E-4B82-9E1B-4F1D8C0A1234"} {
		if _, err := store.OpenVerified(context.Background(), key, strings.Repeat("a", 64), 1); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("OpenVerified(%q) error = %v, want ErrInvalidKey", key, err)
		}
		if err := store.Delete(context.Background(), key); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("Delete(%q) error = %v, want ErrInvalidKey", key, err)
		}
	}
	artifact, err := store.Put(context.Background(), strings.NewReader("data"), 100)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Delete(context.Background(), artifact.Key); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if err := store.Delete(context.Background(), artifact.Key); err != nil {
		t.Fatalf("second Delete() should be idempotent: %v", err)
	}
}

func TestLocalFSHonorsCancelledContext(t *testing.T) {
	store, err := NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := store.Put(ctx, strings.NewReader("data"), 100); !errors.Is(err, context.Canceled) {
		t.Fatalf("Put() error = %v, want context.Canceled", err)
	}
	if err := store.Delete(ctx, "a6c7d4f1-4f6e-4b82-9e1b-4f1d8c0a1234"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Delete() error = %v, want context.Canceled", err)
	}
}
