package applog

import "testing"

func TestBufferSignalsLagAndRetainsNewestEntries(t *testing.T) {
	b := NewBuffer(2)
	cursor := b.Cursor()
	_, _, _, signal := b.Read(cursor, 1)
	b.append(Entry{Level: "info", Message: "discarded"})
	b.append(Entry{Level: "debug", Message: "debug"})
	b.append(Entry{Level: "warn", Message: "latest"})
	select {
	case <-signal:
	default:
		t.Fatal("waiting reader was not notified")
	}
	entries, next, skipped, _ := b.Read(cursor, 1)
	if next != 2 || skipped != 1 || len(entries) != 1 || entries[0].Message != "debug" {
		t.Fatalf("lagged read = %+v cursor=%d skipped=%d", entries, next, skipped)
	}
	page := b.Page("", 1, 10)
	if page.Total != 1 || len(page.Logs) != 1 || page.Logs[0].Message != "latest" {
		t.Fatalf("all-level page = %+v", page)
	}
}
