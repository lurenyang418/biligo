package database

import (
	"errors"
	"testing"

	"biligo/internal/bilibili"
)

func TestCredentialRefreshDoesNotOverwriteManualChange(t *testing.T) {
	db, _ := newQueueDB(t)
	defer db.Close()
	ctx := t.Context()
	prior := bilibili.Credential{Sessdata: "fixture-original", ACTimeValue: "fixture-old-token"}
	if err := db.SaveCredential(ctx, &prior); err != nil {
		t.Fatal(err)
	}
	refresh, err := db.BeginCredentialRefresh(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer db.ReleaseCredentialRefresh(ctx, refresh)
	manual := bilibili.Credential{Sessdata: "fixture-manual"}
	if err := db.SaveCredential(ctx, &manual); err != nil {
		t.Fatal(err)
	}
	if err := db.StageRefreshedCredential(ctx, &refresh, &bilibili.Credential{Sessdata: "fixture-rotated"}); !errors.Is(err, ErrCredentialChanged) {
		t.Fatalf("stale refresh unexpectedly saved: %v", err)
	}
	credential, err := db.Credential(ctx)
	if err != nil || credential.Sessdata != manual.Sessdata {
		t.Fatal("manual credential was overwritten")
	}
}
