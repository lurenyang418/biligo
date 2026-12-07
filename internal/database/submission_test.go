package database

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestUpdatingSubmissionSelectionReplacesAnActiveScan(t *testing.T) {
	ctx := context.Background()
	db, _ := newQueueDB(t)
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	id, err := db.CreateSubmission(ctx, "fixture", "uploads", SubmissionOptions{UID: 42}, FavoriteOptions{})
	if err != nil {
		t.Fatal(err)
	}
	before, err := db.ClaimTask(ctx, []string{SyncSubmissionTask}, time.Minute)
	if err != nil || before == nil {
		t.Fatalf("claim initial task: %+v %v", before, err)
	}
	if err := db.SetSubmissionSelection(ctx, id, []string{"BV1abcdefgh2"}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateTaskProgress(ctx, *before, 1, 2); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("old worker still owns task: %v", err)
	}
	after, err := db.ClaimTask(ctx, []string{SyncSubmissionTask}, time.Minute)
	if err != nil || after == nil || after.ID == before.ID {
		t.Fatalf("replace task: %+v %v", after, err)
	}
	source, err := db.ScanSource(ctx, SubmissionKind, id)
	if err != nil || !source.Submission.Selected["BV1abcdefgh2"] || source.Submission.CreatedAt <= 0 {
		t.Fatalf("stored selection: %+v %v", source, err)
	}
	checkpoint := SubmissionCheckpoint{Page: 2, Index: 1}
	if err := db.SaveSubmissionCheckpoint(ctx, *before, checkpoint); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("old worker saved a checkpoint: %v", err)
	}
	if err := db.SaveSubmissionCheckpoint(ctx, *after, checkpoint); err != nil {
		t.Fatal(err)
	}
	if err := db.FinishTask(ctx, *after, false, true, "", 0); err != nil {
		t.Fatal(err)
	}
	if err := db.SetSubmissionSelection(ctx, id, nil); err != nil {
		t.Fatal(err)
	}
	reused, err := db.ClaimTask(ctx, []string{SyncSubmissionTask}, time.Minute)
	if err != nil || reused == nil || reused.ID != after.ID {
		t.Fatalf("reuse pending task: %+v %v", reused, err)
	}
	if saved, err := db.ReadSubmissionCheckpoint(ctx, *reused); err != nil || saved != nil {
		t.Fatalf("reused task retained checkpoint: %+v %v", saved, err)
	}
}
