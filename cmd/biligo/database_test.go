package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"biligo/internal/database"
)

func TestTOMLImportCommandPreviewsAndPreservesExistingSettings(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	path := filepath.Join(dir, "biligo.sqlite")
	tomlPath := filepath.Join(dir, "hei.toml")
	const source = `interval = 240
auth_token = "fixture-secret"
scan_deleted_videos = true
[notification]
active_channel = "webhook"
webhook_url = "https://example.test/notify"
webhook_bearer_token = "fixture-webhook-secret"
[nfo_config]
include_genre = false
`
	if err := os.WriteFile(tomlPath, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := database.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.InitializeEmptyDatabase(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SaveSettings(ctx, map[string]json.RawMessage{"interval": json.RawMessage("120")}); err != nil {
		t.Fatal(err)
	}
	call := func(apply bool) database.ConfigImportReport {
		t.Helper()
		var stdout, stderr bytes.Buffer
		args := []string{"import-config", "--source", path, "--toml", tomlPath}
		if apply {
			args = append(args, "--apply")
		}
		if err := databaseCommand(args, &stdout, &stderr); err != nil {
			t.Fatal(err)
		}
		var report database.ConfigImportReport
		if strings.Contains(stdout.String(), "fixture-secret") || strings.Contains(stdout.String(), "fixture-webhook-secret") ||
			json.Unmarshal(stdout.Bytes(), &report) != nil {
			t.Fatalf("invalid TOML import report: %s", stdout.String())
		}
		return report
	}
	preview := call(false)
	if !preview.DryRun || preview.Applied || !slices.Equal(preview.MappedKeys, []string{"auth_token", "nfo_config", "notification", "scan_deleted_videos"}) ||
		len(preview.UnmappedKeys) != 0 {
		t.Fatalf("preview = %+v", preview)
	}
	if token, err := db.AuthToken(ctx); err != nil || token != "" {
		t.Fatal("preview wrote token to destination")
	}
	applied := call(true)
	if !applied.Applied || !slices.Equal(applied.MappedKeys, preview.MappedKeys) {
		t.Fatalf("apply = %+v", applied)
	}
	if token, err := db.AuthToken(ctx); err != nil || token != "fixture-secret" {
		t.Fatal("apply did not persist token")
	}
	if cfg, err := db.NotificationConfig(ctx); err != nil || !cfg.Configured() || cfg.WebhookBearerToken != "fixture-webhook-secret" {
		t.Fatal("apply did not persist the notification configuration")
	}
	if item, err := db.Setting(ctx, "interval"); err != nil || string(item.Value) != "120" {
		t.Fatal("apply replaced an existing setting")
	}
	if report := call(true); report.Applied || len(report.MappedKeys) > 0 {
		t.Fatalf("repeat import = %+v", report)
	}
	var count int
	if err := db.SQL.QueryRowContext(ctx, "SELECT count(*) FROM config_changes WHERE new_value LIKE '%fixture-%'").Scan(&count); err != nil || count != 0 {
		t.Fatal("secrets entered the audit history")
	}
	if got, err := os.ReadFile(tomlPath); err != nil || string(got) != source {
		t.Fatal("import touched the source TOML")
	}
}
