package export

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

var (
	ErrInventoryIncomplete = errors.New("export artifact inventory is incomplete")
	inventoryUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	stagingName = regexp.MustCompile(`^([0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12})-([0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12})-([0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12})\.xlsx$`)
)

const (
	InventoryReferencedAvailable = "referenced_available"
	InventoryOrphanCandidate = "orphan_candidate"
	InventoryMissingReferencedArtifact = "missing_referenced_artifact"
	InventoryStaleTempCandidate = "stale_temp_candidate"
	InventoryStagingCandidate = "staging_candidate"
	InventoryIgnoredEntry = "ignored_entry"
	inventoryPageSize = 128
)

type AvailableReferenceReader interface {
	ListAvailableStorageKeys(context.Context, string, int) ([]string, error)
}

type InventoryConfig struct {
	StorageDir string
	StagingDir string
	MaxEntries int
	MaxDuration time.Duration
	GracePeriod time.Duration
	Now func() time.Time
}

type InventoryEntry struct {
	Name string
	Class string
	Size int64
	ModifiedAt time.Time
	Reason string,omitempty
}

type Inventory struct {
	Complete bool
	ScannedEntries int
	AvailableReferences int
	Entries []InventoryEntry
	GeneratedAt time.Time
}

type ArtifactInventory struct {
	references AvailableReferenceReader
	config InventoryConfig
}

func NewArtifactInventory(references AvailableReferenceReader, config InventoryConfig) (*ArtifactInventory, error) {
	if references == nil || strings.TrimSpace(config.StorageDir) == "" || strings.TrimSpace(config.StagingDir) == "" {
		return nil, errors.New("reference reader, storage directory and staging directory are required")
	}
	if config.MaxEntries == 0 { config.MaxEntries = 10000 }
	if config.MaxDuration == 0 { config.MaxDuration = 10 * time.Second }
	if config.GracePeriod == 0 { config.GracePeriod = 24 * time.Hour }
	if config.MaxEntries < 1 || config.MaxDuration <= 0 || config.GracePeriod < 0 {
		return nil, errors.New("inventory limits must be positive and grace period cannot be negative")
	}
	if config.Now == nil { config.Now = func() time.Time { return time.Now().UTC() } }
	return &ArtifactInventory{references: references, config: config}, nil
}

// Run performs a bounded, read-only inventory. Any failed or truncated scan
// returns Complete=false and an error; callers must not treat partial results
// as an authoritative inventory.
func (i *ArtifactInventory) Run(ctx context.Context) (Inventory, error) {
	result := Inventory{GeneratedAt: i.config.Now().UTC()}
	if i == nil || i.references == nil {
		return result, errors.New("artifact inventory is not initialized")
	}
	ctx, cancel := context.WithTimeout(ctx, i.config.MaxDuration)
	defer cancel()
	started := time.Now()
	check := func() error {
		if err := ctx.Err(); err != nil { return err }
		if time.Since(started) > i.config.MaxDuration { return context.DeadlineExceeded }
		return nil
	}

	keys := make([]string, 0)
	cursor := ""
	for {
		if err := check(); err != nil { return result, fmt.Errorf("%w: reference scan: %v", ErrInventoryIncomplete, err) }
		page, err := i.references.ListAvailableStorageKeys(ctx, cursor, inventoryPageSize)
		if err != nil { return result, fmt.Errorf("%w: read database references: %v", ErrInventoryIncomplete, err) }
		if len(page) == 0 { break }
		for _, key := range page {
			if !inventoryUUID.MatchString(key) { return result, fmt.Errorf("%w: database contains invalid available storage key", ErrInventoryIncomplete) }
			if len(keys)+result.ScannedEntries >= i.config.MaxEntries { return result, ErrInventoryIncomplete }
			if cursor != "" && key <= cursor { return result, fmt.Errorf("%w: database reference cursor did not advance", ErrInventoryIncomplete) }
			keys = append(keys, key)
			cursor = key
		}
		if len(page) < inventoryPageSize { break }
	}
	sort.Strings(keys)
	result.AvailableReferences = len(keys)
	referenced := make(map[string]struct{}, len(keys))
	for _, key := range keys { referenced[key] = struct{}{} }

	seen := make(map[string]struct{}, len(keys))
	if err := i.scanDirectory(ctx, i.config.StorageDir, false, referenced, seen, &result, check); err != nil {
		return result, fmt.Errorf("%w: storage scan: %v", ErrInventoryIncomplete, err)
	}
	if err := i.scanDirectory(ctx, i.config.StagingDir, true, referenced, seen, &result, check); err != nil {
		return result, fmt.Errorf("%w: staging scan: %v", ErrInventoryIncomplete, err)
	}
	for _, key := range keys {
		if err := check(); err != nil { return result, fmt.Errorf("%w: missing-reference scan: %v", ErrInventoryIncomplete, err) }
		if _, ok := seen[key]; !ok {
			result.Entries = append(result.Entries, InventoryEntry{Name: key + ".xlsx", Class: InventoryMissingReferencedArtifact, Reason: "available_reference_missing_from_storage"})
		}
	}
	result.Complete = true
	return result, nil
}

func (i *ArtifactInventory) scanDirectory(ctx context.Context, root string, staging bool, references, seen map[string]struct{}, result *Inventory, check func() error) error {
	rootInfo, err := os.Lstat(root)
	if err != nil { return fmt.Errorf("inspect configured directory: %w", err) }
	if !rootInfo.IsDir() || rootInfo.Mode()&os.ModeSymlink != 0 { return errors.New("configured directory must be a real directory, not a symlink") }
	dir, err := os.Open(root)
	if err != nil { return err }
	defer dir.Close()
	for {
		if err := check(); err != nil { return err }
		entries, readErr := dir.ReadDir(inventoryPageSize)
		for _, entry := range entries {
			if err := check(); err != nil { return err }
			result.ScannedEntries++
			if result.ScannedEntries+len(references) > i.config.MaxEntries { return ErrInventoryIncomplete }
			name := entry.Name()
			path := filepath.Join(root, name)
			info, statErr := os.Lstat(path)
			if statErr != nil { return fmt.Errorf("inspect entry %q: %w", name, statErr) }
			item := InventoryEntry{Name: name, Class: InventoryIgnoredEntry, Reason: "unsupported_name_or_file_type"}
			if info.Mode().IsRegular() {
				item.Size = info.Size()
				item.ModifiedAt = info.ModTime().UTC()
				age := i.config.Now().Sub(info.ModTime())
				if !staging {
					if strings.HasSuffix(name, ".xlsx") {
						key := strings.TrimSuffix(name, ".xlsx")
						if inventoryUUID.MatchString(key) {
							if _, ok := references[key]; ok {
								item.Class = InventoryReferencedAvailable
								seen[key] = struct{}{}
							} else {
								item.Class = InventoryOrphanCandidate
							}
							item.Reason = ""
						}
					} else if strings.HasPrefix(name, ".") && strings.HasSuffix(name, ".tmp") {
						key := strings.TrimSuffix(strings.TrimPrefix(name, "."), ".tmp")
						if inventoryUUID.MatchString(key) && age >= i.config.GracePeriod {
							item.Class = InventoryStaleTempCandidate
							item.Reason = ""
						} else if inventoryUUID.MatchString(key) {
							item.Reason = "within_grace_period"
						}
					}
				} else if stagingName.MatchString(name) && age >= i.config.GracePeriod {
					item.Class = InventoryStagingCandidate
					item.Reason = ""
				} else if stagingName.MatchString(name) {
					item.Reason = "within_grace_period"
				}
			}
			result.Entries = append(result.Entries, item)
		}
		if readErr != nil {
			if errors.Is(readErr, os.ErrClosed) { return readErr }
			if len(entries) == 0 { break }
			if !errors.Is(readErr, os.ErrNotExist) { return readErr }
		}
		if len(entries) == 0 { break }
	}
	return nil
}
