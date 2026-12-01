package database

import (
	"crypto/sha256"
	"testing"
)

func TestLoadMigrations(t *testing.T) {
	migrations, err := loadMigrations()
	if err != nil {
		t.Fatalf("loadMigrations() error = %v", err)
	}
	if len(migrations) != 1 {
		t.Fatalf("got %d migrations, want 1", len(migrations))
	}
	got := migrations[0]
	if got.version != 1 || got.name != "create_platform_schema" {
		t.Fatalf("unexpected migration metadata: version=%d name=%q", got.version, got.name)
	}
	if got.filename != "000001_create_platform_schema.up.sql" {
		t.Fatalf("unexpected filename: %q", got.filename)
	}
	if got.checksum != sha256.Sum256(got.contents) {
		t.Fatal("migration checksum does not match embedded contents")
	}
	if len(got.contents) == 0 {
		t.Fatal("migration SQL must not be empty")
	}
}
