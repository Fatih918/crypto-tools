// Package storage provides durable local artifact storage for backtest exports.
package storage

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

var (
	ErrInvalidConfig  = errors.New("invalid export artifact storage configuration")
	ErrInvalidKey     = errors.New("invalid export artifact storage key")
	ErrTooLarge       = errors.New("export artifact exceeds configured size limit")
	ErrIntegrity      = errors.New("export artifact integrity check failed")
	ErrEmptyArtifact  = errors.New("export artifact is empty")
	keyPattern        = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	digestPattern     = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

type Artifact struct {
	Key    string
	Bytes  int64
	SHA256 string
}

// Store exposes opaque-key artifact operations. Implementations must not
// publish a partially written artifact and must never overwrite an existing key.
type Store interface {
	Put(context.Context, io.Reader, int64) (Artifact, error)
	OpenVerified(context.Context, string, string, int64) (io.ReadCloser, error)
	Delete(context.Context, string) error
}

type LocalFS struct {
	root string
}

func NewLocalFS(root string) (*LocalFS, error) {
	if strings.TrimSpace(root) == "" || strings.TrimSpace(root) != root {
		return nil, fmt.Errorf("%w: root directory is required", ErrInvalidConfig)
	}
	absolute, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("%w: resolve root directory: %v", ErrInvalidConfig, err)
	}
	if err := os.MkdirAll(absolute, 0o700); err != nil {
		return nil, fmt.Errorf("%w: create root directory: %v", ErrInvalidConfig, err)
	}
	if err := os.Chmod(absolute, 0o700); err != nil {
		return nil, fmt.Errorf("%w: secure root directory: %v", ErrInvalidConfig, err)
	}
	info, err := os.Stat(absolute)
	if err != nil {
		return nil, fmt.Errorf("%w: inspect root directory: %v", ErrInvalidConfig, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%w: root path is not a directory", ErrInvalidConfig)
	}
	return &LocalFS{root: absolute}, nil
}

// Put streams bytes to a private temporary file, hashes the exact bytes, then
// atomically links the completed file into its opaque final name. The caller
// must enforce the higher-level worker lease before publishing metadata.
func (s *LocalFS) Put(ctx context.Context, source io.Reader, maxBytes int64) (Artifact, error) {
	if s == nil || s.root == "" || source == nil || maxBytes < 1 {
		return Artifact{}, fmt.Errorf("%w: initialized store, source and positive size limit are required", ErrInvalidConfig)
	}
	if err := ctx.Err(); err != nil {
		return Artifact{}, err
	}
	key, err := newKey()
	if err != nil {
		return Artifact{}, fmt.Errorf("generate artifact key: %w", err)
	}
	tempPath := filepath.Join(s.root, "."+key+".tmp")
	finalPath := s.path(key)
	file, err := os.OpenFile(tempPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return Artifact{}, fmt.Errorf("create temporary artifact: %w", err)
	}
	keepTemp := false
	defer func() {
		_ = file.Close()
		if !keepTemp {
			_ = os.Remove(tempPath)
		}
	}()

	hash := sha256.New()
	written, err := copyBounded(ctx, io.MultiWriter(file, hash), source, maxBytes)
	if err != nil {
		return Artifact{}, err
	}
	if written == 0 {
		return Artifact{}, ErrEmptyArtifact
	}
	if err := file.Sync(); err != nil {
		return Artifact{}, fmt.Errorf("sync temporary artifact: %w", err)
	}
	if err := file.Close(); err != nil {
		return Artifact{}, fmt.Errorf("close temporary artifact: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return Artifact{}, err
	}
	// os.Link is atomic and fails if the destination already exists, unlike
	// os.Rename on platforms where rename replaces an existing destination.
	if err := os.Link(tempPath, finalPath); err != nil {
		return Artifact{}, fmt.Errorf("publish completed artifact: %w", err)
	}
	if err := os.Remove(tempPath); err != nil {
		_ = os.Remove(finalPath)
		return Artifact{}, fmt.Errorf("remove temporary artifact link: %w", err)
	}
	keepTemp = true
	if err := syncDirectory(s.root); err != nil {
		_ = os.Remove(finalPath)
		return Artifact{}, fmt.Errorf("sync artifact directory: %w", err)
	}
	return Artifact{Key: key, Bytes: written, SHA256: hex.EncodeToString(hash.Sum(nil))}, nil
}

func (s *LocalFS) OpenVerified(ctx context.Context, key, expectedSHA256 string, expectedBytes int64) (io.ReadCloser, error) {
	if s == nil || s.root == "" {
		return nil, fmt.Errorf("%w: store is not initialized", ErrInvalidConfig)
	}
	if !validKey(key) || !digestPattern.MatchString(expectedSHA256) || expectedBytes < 1 {
		return nil, ErrInvalidKey
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	file, err := os.Open(s.path(key))
	if err != nil {
		return nil, err
	}
	fail := func(cause error) (io.ReadCloser, error) {
		_ = file.Close()
		return nil, cause
	}
	info, err := file.Stat()
	if err != nil {
		return fail(fmt.Errorf("stat export artifact: %w", err))
	}
	if !info.Mode().IsRegular() || info.Size() != expectedBytes {
		return fail(ErrIntegrity)
	}
	hash := sha256.New()
	if _, err := copyBounded(ctx, hash, file, expectedBytes); err != nil {
		return fail(err)
	}
	if !strings.EqualFold(hex.EncodeToString(hash.Sum(nil)), expectedSHA256) {
		return fail(ErrIntegrity)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return fail(fmt.Errorf("rewind verified artifact: %w", err))
	}
	return file, nil
}

func (s *LocalFS) Delete(ctx context.Context, key string) error {
	if s == nil || s.root == "" {
		return fmt.Errorf("%w: store is not initialized", ErrInvalidConfig)
	}
	if !validKey(key) {
		return ErrInvalidKey
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	err := os.Remove(s.path(key))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("delete export artifact: %w", err)
	}
	return nil
}

func (s *LocalFS) path(key string) string {
	return filepath.Join(s.root, key+".xlsx")
}

func validKey(key string) bool {
	return keyPattern.MatchString(key)
}

func newKey() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	value[6] = (value[6] & 0x0f) | 0x40
	value[8] = (value[8] & 0x3f) | 0x80
	encoded := make([]byte, 36)
	hex.Encode(encoded[0:8], value[0:4])
	encoded[8] = '-'
	hex.Encode(encoded[9:13], value[4:6])
	encoded[13] = '-'
	hex.Encode(encoded[14:18], value[6:8])
	encoded[18] = '-'
	hex.Encode(encoded[19:23], value[8:10])
	encoded[23] = '-'
	hex.Encode(encoded[24:36], value[10:16])
	return string(encoded), nil
}

func copyBounded(ctx context.Context, destination io.Writer, source io.Reader, maxBytes int64) (int64, error) {
	buffer := make([]byte, 32*1024)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		remaining := maxBytes - total
		readSize := len(buffer)
		if remaining < int64(readSize) {
			readSize = int(remaining + 1)
		}
		n, readErr := source.Read(buffer[:readSize])
		if n > 0 {
			if int64(n) > remaining {
				return total, ErrTooLarge
			}
			written, writeErr := destination.Write(buffer[:n])
			total += int64(written)
			if writeErr != nil {
				return total, fmt.Errorf("write export artifact: %w", writeErr)
			}
			if written != n {
				return total, io.ErrShortWrite
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return total, nil
			}
			return total, fmt.Errorf("read export artifact: %w", readErr)
		}
		if n == 0 {
			return total, io.ErrNoProgress
		}
	}
}


// syncDirectory persists the directory entry on platforms that support
// syncing directory handles. Windows does not expose this operation through
// os.File.Sync; the completed file itself is still flushed before publication.
func syncDirectory(path string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	directory, err := os.Open(path)
	if err != nil {
		return err
	}
	defer directory.Close()
	return directory.Sync()
}
