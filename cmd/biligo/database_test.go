package main

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"testing"

	"biligo/internal/database"
)

func TestDatabaseInspectAndSnapshotCommands(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	path := filepath.Join(dir, "biligo.sqlite")
	snap := filepath.Join(dir, "snapshot.sqlite")

	db, err := database.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.InitializeEmptyDatabase(ctx); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.InitializeTaskQueue(ctx); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.InitializeCatalog(ctx); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	if err := databaseCommand([]string{"inspect", "--source", path}, &stdout, &stderr); err != nil {
		t.Fatalf("inspect failed: %v (%s)", err, stderr.String())
	}
	var report database.DatabaseReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("invalid inspect JSON: %v (%s)", err, stdout.String())
	}
	if !report.IntegrityOK {
		t.Fatalf("expected healthy report: %+v", report)
	}

	stdout.Reset()
	stderr.Reset()
	if err := databaseCommand([]string{"snapshot", "--source", path, "--output", snap}, &stdout, &stderr); err != nil {
		t.Fatalf("snapshot failed: %v (%s)", err, stderr.String())
	}
	var snapReport database.DatabaseReport
	if err := json.Unmarshal(stdout.Bytes(), &snapReport); err != nil {
		t.Fatalf("invalid snapshot JSON: %v (%s)", err, stdout.String())
	}
	if !snapReport.IntegrityOK {
		t.Fatalf("unexpected snapshot report: %+v", snapReport)
	}
}
