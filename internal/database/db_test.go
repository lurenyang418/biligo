package database

import (
	"context"
	"path/filepath"
	"testing"
)

func TestInitializeEmptyDatabaseAndSetupToken(t *testing.T) {
	db, err := Open(context.Background(), filepath.Join(t.TempDir(), "data.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	initialized, err := db.InitializeEmptyDatabase(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !initialized {
		t.Fatal("expected an empty database to be initialized")
	}
	initialized, err = db.InitializeEmptyDatabase(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if initialized {
		t.Fatal("existing database must not be initialized a second time")
	}

	created, err := db.SetInitialAuthToken(context.Background(), "secret")
	if err != nil || !created {
		t.Fatalf("SetInitialAuthToken() = (%v, %v), want (true, nil)", created, err)
	}
	token, err := db.AuthToken(context.Background())
	if err != nil || token != "secret" {
		t.Fatalf("AuthToken() = (%q, %v), want secret", token, err)
	}
	created, err = db.SetInitialAuthToken(context.Background(), "replacement")
	if err != nil || created {
		t.Fatalf("second SetInitialAuthToken() = (%v, %v), want (false, nil)", created, err)
	}
	token, err = db.AuthToken(context.Background())
	if err != nil || token != "secret" {
		t.Fatalf("token was unexpectedly replaced: (%q, %v)", token, err)
	}
}

func TestInitializeDoesNotModifyExistingSchema(t *testing.T) {
	db, err := Open(context.Background(), filepath.Join(t.TempDir(), "legacy.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.SQL.Exec(`CREATE TABLE legacy_data (id INTEGER PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}

	initialized, err := db.InitializeEmptyDatabase(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if initialized {
		t.Fatal("existing legacy schema must not be changed")
	}
	hasConfig, err := db.HasTable(context.Background(), "config_items")
	if err != nil {
		t.Fatal(err)
	}
	if hasConfig {
		t.Fatal("legacy schema was unexpectedly modified")
	}
}

func TestExistingDatabaseOpensReadOnlyUntilMigrationMarkerExists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.sqlite")
	db, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`CREATE TABLE legacy_data (id INTEGER PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db, err = Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if !db.ReadOnly {
		t.Fatal("existing non-biligo database should open read-only")
	}
	if _, err := db.SQL.Exec(`INSERT INTO legacy_data(id) VALUES(1)`); err == nil {
		t.Fatal("write to an unmigrated existing database unexpectedly succeeded")
	}
}

func TestBiligoDatabaseReopensWritable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.sqlite")
	db, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.InitializeEmptyDatabase(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db, err = Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if db.ReadOnly {
		t.Fatal("database with biligo migration marker should reopen writable")
	}
}

func TestFutureBiligoDatabaseReopensReadOnly(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "data.sqlite")
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.InitializeEmptyDatabase(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO biligo_schema_migrations(version) VALUES ('biligo-future')`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if !db.ReadOnly {
		t.Fatal("a future database version should open read-only")
	}
	if _, err := db.SQL.Exec(`DELETE FROM biligo_schema_migrations`); err == nil {
		t.Fatal("unexpectedly modified a future database version")
	}
}
