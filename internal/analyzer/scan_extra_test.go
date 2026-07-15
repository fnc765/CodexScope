package analyzer

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultCodexHomeHonorsEnvironment(t *testing.T) {
	custom := filepath.Join(t.TempDir(), "custom-codex-home")
	t.Setenv("CODEX_HOME", custom)
	if got := DefaultCodexHome(); got != filepath.Clean(custom) {
		t.Fatalf("DefaultCodexHome=%q want %q", got, filepath.Clean(custom))
	}
}

func TestScanMissingHomeReturnsEmptySnapshot(t *testing.T) {
	t.Parallel()
	home := filepath.Join(t.TempDir(), "not-created")
	snapshot, err := Scan(context.Background(), home)
	if err != nil {
		t.Fatalf("Scan missing home: %v", err)
	}
	if len(snapshot.Sessions) != 0 || snapshot.CodexHome == "" {
		t.Fatalf("unexpected snapshot: %+v", snapshot)
	}
}

func TestInspectSQLiteAndWALHeaders(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	dbPath := filepath.Join(home, "state_9.sqlite")
	db := make([]byte, 100)
	copy(db, []byte("SQLite format 3\x00"))
	binary.BigEndian.PutUint16(db[16:18], 4096)
	if err := os.WriteFile(dbPath, db, 0o600); err != nil {
		t.Fatal(err)
	}

	wal := make([]byte, 32+2*(24+4096))
	binary.BigEndian.PutUint32(wal[0:4], 0x377f0682)
	binary.BigEndian.PutUint32(wal[8:12], 4096)
	if err := os.WriteFile(dbPath+"-wal", wal, 0o600); err != nil {
		t.Fatal(err)
	}

	files := inspectSQLiteFiles(home)
	if len(files) != 1 {
		t.Fatalf("files=%d want 1", len(files))
	}
	got := files[0]
	if !got.HeaderOK || got.PageSize != 4096 || !got.WALPresent || !got.WALHeaderOK || got.EstimatedWALFrames != 2 {
		t.Fatalf("SQLite diagnostics=%+v", got)
	}
}
