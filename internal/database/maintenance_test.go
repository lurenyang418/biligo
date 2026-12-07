package database

import (
	"errors"
	"testing"
)

func TestMaintenancePreservesActiveQueueEntries(t *testing.T) {
	db, path := newQueueDB(t)
	ctx := t.Context()
	if _, err := db.SQL.ExecContext(ctx, `INSERT INTO task_queue (task_type,task_data,status,public_id,dedupe_key,max_attempts) VALUES
		('scan','{}','pending','p','p',1), ('scan','{}','processing','r','r',1),
		('scan','{}','completed','c','c',1), ('scan','{}','failed','f','f',1),
		('scan','{}','cancelled','x','x',1)`); err != nil {
		t.Fatal(err)
	}
	report, err := db.Maintain(ctx, "clear_queue_history")
	if err != nil || report.RemovedRows == nil || *report.RemovedRows != 2 {
		t.Fatalf("cleanup: %+v (%v)", report, err)
	}
	vacuum, err := db.Maintain(ctx, "vacuum")
	if err != nil || !vacuum.Success || vacuum.SizeAfterBytes == nil {
		t.Fatalf("vacuum: %+v (%v)", vacuum, err)
	}
	readOnly, err := openSQL(path, true)
	if err != nil {
		t.Fatal(err)
	}
	defer readOnly.Close()
	readOnlyDB := DB{SQL: readOnly, ReadOnly: true}
	if _, err := readOnlyDB.Maintain(ctx, "clear_queue_history"); !errors.Is(err, ErrCatalogReadOnly) {
		t.Fatalf("read only maintenance: %v", err)
	}
	var remaining int
	if err := readOnly.QueryRowContext(ctx, "SELECT count(*) FROM task_queue WHERE status IN ('pending','processing','cancelled')").Scan(&remaining); err != nil || remaining != 3 {
		t.Fatalf("remaining queue entries: %d (%v)", remaining, err)
	}
}
