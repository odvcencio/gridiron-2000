package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"gridiron-2000/internal/league"
	_ "modernc.org/sqlite"
)

// buildArchiveFile produces a real, restorable backup archive using only
// league's exported surface (Store, VacuumSnapshot, BackupManifest, and the
// entry-name constants) — the same building blocks WriteBackupArchive uses
// internally, exercised here from outside the package the way
// cmd/leaguerestore's only supported input actually arrives.
func buildArchiveFile(t *testing.T, dir string, mutate func(persistedVersion, dbVersion int) (int, int)) string {
	t.Helper()
	store := league.NewStore(filepath.Join(dir, "league-state.json"))
	t.Cleanup(func() { _ = store.Close() })
	if err := store.StartupError(); err != nil {
		t.Fatalf("fixture store: %v", err)
	}
	if _, err := store.ToggleReady("team-1"); err != nil {
		t.Fatalf("seed a row: %v", err)
	}

	dbSnapshotPath := filepath.Join(dir, "snapshot.db")
	if err := store.VacuumSnapshot(context.Background(), dbSnapshotPath); err != nil {
		t.Fatalf("VacuumSnapshot: %v", err)
	}
	dbBytes, err := os.ReadFile(dbSnapshotPath)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(dbBytes)

	compat := store.StateSchemaCompatibility()
	persistedVersion, dbVersion := compat.PersistedVersion, compat.PersistedDatabaseVersion
	if mutate != nil {
		persistedVersion, dbVersion = mutate(persistedVersion, dbVersion)
	}
	manifest := league.BackupManifest{
		CreatedAt:                time.Date(2026, 8, 31, 3, 0, 0, 0, time.UTC),
		AppVersion:               "test-cli",
		PersistedVersion:         persistedVersion,
		PersistedDatabaseVersion: dbVersion,
		DBFileName:               league.BackupDBEntryName,
		DBSHA256:                 hex.EncodeToString(hash[:]),
		LeagueConfigIncluded:     true,
		LeagueConfigFileName:     league.BackupConfigEntryName,
	}
	manifestBytes, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}

	archivePath := filepath.Join(dir, "archive.tar.gz")
	archiveFile, err := os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	defer archiveFile.Close()
	gz := gzip.NewWriter(archiveFile)
	tw := tar.NewWriter(gz)
	writeEntry := func(name string, data []byte) {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(data))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	writeEntry(league.BackupDBEntryName, dbBytes)
	writeEntry(league.BackupConfigEntryName, []byte(`{"version":1}`))
	writeEntry(league.BackupManifestEntryName, manifestBytes)
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return archivePath
}

// buildRealisticBackupArchive seeds a real Store with a realistic mix of
// league state (a claimed seat, a ready flag, a pending invite), then
// writes its backup archive through league.WriteBackupArchive — the exact
// function the /admin download and the nightly scheduler call — rather
// than hand-rolling tar entries. It returns the archive path and the
// source store's snapshot, so a caller can restore the archive through
// the real leaguerestore path and boot an independent Store from the
// result to prove state survived the round trip byte-for-byte.
func buildRealisticBackupArchive(t *testing.T, dir string) (archivePath string, source league.PersistedState) {
	t.Helper()
	sourceDir := filepath.Join(dir, "source")
	store := league.NewStore(filepath.Join(sourceDir, "league-state.json"))
	t.Cleanup(func() { _ = store.Close() })
	if err := store.StartupError(); err != nil {
		t.Fatalf("fixture store: %v", err)
	}
	if _, _, err := store.AssignMember("commissioner@example.com", "Commissioner Manager"); err != nil {
		t.Fatalf("seed AssignMember: %v", err)
	}
	if _, err := store.ToggleReady("team-1"); err != nil {
		t.Fatalf("seed ToggleReady: %v", err)
	}
	if err := store.AddInvite("waiting@example.com"); err != nil {
		t.Fatalf("seed AddInvite: %v", err)
	}
	source = store.Snapshot()

	archivePath = filepath.Join(dir, "archive.tar.gz")
	archiveFile, err := os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	defer archiveFile.Close()
	if _, err := league.WriteStoreBackupArchive(context.Background(), store, archiveFile,
		time.Date(2026, 8, 31, 3, 0, 0, 0, time.UTC), "test-cli", ""); err != nil {
		t.Fatalf("WriteStoreBackupArchive: %v", err)
	}
	return archivePath, source
}

func TestRunRestoresIntoEmptyTargetDirectory(t *testing.T) {
	dir := t.TempDir()
	archive := buildArchiveFile(t, dir, nil)
	target := filepath.Join(dir, "target")

	var stdout, stderr bytes.Buffer
	code := run([]string{"--archive", archive, "--target", target}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run code = %d; stderr: %s", code, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("unexpected stderr: %s", stderr.String())
	}
	for _, want := range []string{"Restored league.db", "Restored league.json", "Next steps:", "Start Gridiron again"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("stdout missing %q:\n%s", want, stdout.String())
		}
	}
	if _, err := os.Stat(filepath.Join(target, "league.db")); err != nil {
		t.Errorf("league.db not restored: %v", err)
	}
	if _, err := os.Stat(filepath.Join(target, "league.json")); err != nil {
		t.Errorf("league.json not restored: %v", err)
	}

	// The restored database is a real, independently openable SQLite file
	// carrying the seeded row, not merely bytes that happened to pass the
	// hash check.
	restoredDB, err := sql.Open("sqlite", "file:"+filepath.Join(target, "league.db")+"?mode=ro")
	if err != nil {
		t.Fatalf("open restored league.db: %v", err)
	}
	defer restoredDB.Close()
	var readyCount int
	if err := restoredDB.QueryRow(`SELECT COUNT(*) FROM ready WHERE team_id = 'team-1' AND ready = 1`).Scan(&readyCount); err != nil {
		t.Fatalf("query restored league.db: %v", err)
	}
	if readyCount != 1 {
		t.Errorf("restored ready row count = %d, want 1 (the seeded ToggleReady row)", readyCount)
	}
}

// TestRunRestoresRealArchiveAndBootsAnIndependentStore is the end-to-end
// restore proof the audit asked for: a real WriteBackupArchive output
// (not a hand-built tar), restored through the real leaguerestore --force
// path, then reopened as an independent league.Store — the same
// constructor a restarted Gridiron process uses — and compared against
// the source store's snapshot field for field. A byte-identical
// league.db is not enough on its own: this proves the restored file is
// also a store Gridiron can actually boot from and use.
func TestRunRestoresRealArchiveAndBootsAnIndependentStore(t *testing.T) {
	dir := t.TempDir()
	archive, source := buildRealisticBackupArchive(t, dir)
	target := filepath.Join(dir, "target")

	var stdout, stderr bytes.Buffer
	code := run([]string{"--archive", archive, "--target", target}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run code = %d; stderr: %s", code, stderr.String())
	}

	restored := league.NewStore(filepath.Join(target, "league-state.json"))
	defer restored.Close()
	if err := restored.StartupError(); err != nil {
		t.Fatalf("boot restored store: %v", err)
	}
	got := restored.Snapshot()
	if !reflect.DeepEqual(got, source) {
		t.Fatalf("restored store state does not match the source store\nsource: %#v\nrestored: %#v", source, got)
	}
	// Spot-check the seeded facts directly too, so a future PersistedState
	// field that reflect.DeepEqual would silently treat as "equal because
	// both sides are absent" still has an explicit assertion behind it.
	member, ok := got.Members["commissioner@example.com"]
	if !ok || member.TeamID != "team-1" {
		t.Fatalf("restored member = %+v, ok=%v; want commissioner@example.com seated on team-1", member, ok)
	}
	if !got.Ready["team-1"] {
		t.Fatal("restored ready flag for team-1 is false, want true")
	}
	found := false
	for _, invite := range got.Invites {
		if invite == "waiting@example.com" {
			found = true
		}
	}
	if !found {
		t.Fatalf("restored invites = %v, want waiting@example.com present", got.Invites)
	}
}

func TestRunRefusesNonEmptyTargetWithoutForce(t *testing.T) {
	dir := t.TempDir()
	archive := buildArchiveFile(t, dir, nil)
	target := filepath.Join(dir, "target")
	if err := os.MkdirAll(target, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "keep.txt"), []byte("pre-existing"), 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := run([]string{"--archive", archive, "--target", target}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("run code = %d, want 1; stdout: %s", code, stdout.String())
	}
	if !strings.Contains(stderr.String(), "not empty") || !strings.Contains(stderr.String(), "--force") {
		t.Errorf("stderr = %q, want a not-empty / --force refusal", stderr.String())
	}
	if _, err := os.Stat(filepath.Join(target, "league.db")); !os.IsNotExist(err) {
		t.Error("league.db must not be written when the restore is refused")
	}

	// --force must proceed and leave the pre-existing file alone.
	var stdout2, stderr2 bytes.Buffer
	code = run([]string{"--archive", archive, "--target", target, "--force"}, &stdout2, &stderr2)
	if code != 0 {
		t.Fatalf("run --force code = %d; stderr: %s", code, stderr2.String())
	}
	if _, err := os.Stat(filepath.Join(target, "league.db")); err != nil {
		t.Errorf("league.db not restored under --force: %v", err)
	}
	if _, err := os.Stat(filepath.Join(target, "keep.txt")); err != nil {
		t.Errorf("--force must not remove unrelated existing files: %v", err)
	}
}

func TestRunRefusesNewerPhysicalSchema(t *testing.T) {
	dir := t.TempDir()
	bounds := (*league.Store)(nil).StateSchemaCompatibility()
	archive := buildArchiveFile(t, dir, func(persistedVersion, dbVersion int) (int, int) {
		return persistedVersion, bounds.SupportedDatabaseVersion + 1
	})
	target := filepath.Join(dir, "target")

	var stdout, stderr bytes.Buffer
	code := run([]string{"--archive", archive, "--target", target}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("run code = %d, want 1; stdout: %s", code, stdout.String())
	}
	if !strings.Contains(stderr.String(), "newer than this binary supports") {
		t.Errorf("stderr = %q, want a schema-too-new refusal", stderr.String())
	}
	if _, err := os.Stat(filepath.Join(target, "league.db")); !os.IsNotExist(err) {
		t.Error("league.db must not be written when the schema check fails")
	}
}

func TestRunRefusesNewerLogicalSchema(t *testing.T) {
	dir := t.TempDir()
	bounds := (*league.Store)(nil).StateSchemaCompatibility()
	archive := buildArchiveFile(t, dir, func(persistedVersion, dbVersion int) (int, int) {
		return bounds.SupportedVersion + 1, dbVersion
	})
	target := filepath.Join(dir, "target")

	var stdout, stderr bytes.Buffer
	code := run([]string{"--archive", archive, "--target", target}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("run code = %d, want 1; stdout: %s", code, stdout.String())
	}
	if !strings.Contains(stderr.String(), "newer than this binary supports") {
		t.Errorf("stderr = %q, want a schema-too-new refusal", stderr.String())
	}
}

func TestRunRequiresArchiveAndTarget(t *testing.T) {
	for _, args := range [][]string{nil, {"--archive", "x.tar.gz"}, {"--target", "dir"}} {
		var stdout, stderr bytes.Buffer
		if code := run(args, &stdout, &stderr); code != 2 {
			t.Errorf("run(%v) code = %d, want 2", args, code)
		}
	}
}

func TestRunFailsClosedOnMissingArchive(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"--archive", filepath.Join(t.TempDir(), "does-not-exist.tar.gz"), "--target", t.TempDir()}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("run code = %d, want 1; stderr: %s", code, stderr.String())
	}
}

// TestRunRollsBackLeagueDBWhenLeagueJSONPlacementFails covers the
// db+config pairing guarantee under --force: the archive carries a
// league.json, the target already has a league.db, and placing the new
// league.json fails because target/league.json is an existing directory.
// The restore must fail without leaving the new league.db behind — the
// pre-restore league.db contents must be rolled back intact, and no
// temporary sibling backup may be left behind.
func TestRunRollsBackLeagueDBWhenLeagueJSONPlacementFails(t *testing.T) {
	dir := t.TempDir()
	archive := buildArchiveFile(t, dir, nil)
	target := filepath.Join(dir, "target")
	if err := os.MkdirAll(target, 0o750); err != nil {
		t.Fatal(err)
	}
	oldDB := []byte("pre-restore league.db contents")
	if err := os.WriteFile(filepath.Join(target, "league.db"), oldDB, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(target, "league.json"), 0o750); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := run([]string{"--archive", archive, "--target", target, "--force"}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("run code = %d, want 1; stdout: %s; stderr: %s", code, stdout.String(), stderr.String())
	}
	got, err := os.ReadFile(filepath.Join(target, "league.db"))
	if err != nil {
		t.Fatalf("read rolled-back league.db: %v", err)
	}
	if string(got) != string(oldDB) {
		t.Errorf("league.db after failed league.json placement = %q, want the pre-restore contents %q rolled back", got, oldDB)
	}
	info, err := os.Stat(filepath.Join(target, "league.json"))
	if err != nil || !info.IsDir() {
		t.Errorf("league.json should still be the pre-existing directory, stat err = %v", err)
	}
	entries, err := os.ReadDir(target)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".league.db.backup-") {
			t.Errorf("temporary league.db backup %q was left behind after rollback", entry.Name())
		}
	}
}
