package database

import (
	"testing"
	"time"
)

func TestCollectionSeasonAssignmentPreservesExistingNumbersAndScope(t *testing.T) {
	db, _ := newQueueDB(t)
	ctx := t.Context()
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, `INSERT INTO collection(id,m_id,s_id,type,name,path,enabled,aggregate_enabled,aggregate_season_number)
		VALUES(1,15,100,2,'first','library',1,1,2),(2,15,101,2,'collision','library',1,1,NULL),
			(3,15,102,2,'other folder','separate',1,1,NULL),(4,15,103,2,'no upstream match','library',1,1,NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ScheduleSourceScans(ctx, time.Now(), time.Minute, true); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id              int32
		preferred, want int
	}{{1, 1, 2}, {2, 2, 3}, {3, 2, 2}, {4, 0, 4}} {
		job, err := db.ClaimTask(ctx, []string{SyncCollectionTask}, time.Minute)
		if err != nil || job == nil {
			t.Fatalf("claim %d: %v (%v)", tc.id, job, err)
		}
		if err := db.AssignCollectionSeason(ctx, *job, tc.id, tc.preferred); err != nil {
			t.Fatal(err)
		}
		if err := db.AssignCollectionSeason(ctx, *job, tc.id, 1); err != nil {
			t.Fatal(err)
		}
		aggregation, err := db.CollectionAggregation(ctx, tc.id)
		if err != nil || aggregation.Season != tc.want {
			t.Fatalf("source %d season=%d, want %d (%v)", tc.id, aggregation.Season, tc.want, err)
		}
		if err := db.FinishTask(ctx, *job, true, false, "", 0); err != nil {
			t.Fatal(err)
		}
	}
}
