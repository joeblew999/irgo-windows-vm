package utmvm

import (
	"os"
	"testing"
	"time"
)

// TestRecordsRoundTripAndTouch: a record written is read back, TouchVM moves
// only its last use, a VM without a record is not given one by being used,
// and ForgetVM can run twice.
//
// Negative control, run by hand: have TouchVM write a record when !ok and the
// "no record" check fails.
func TestRecordsRoundTripAndTouch(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	made := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	if err := writeRecord(VMRecord{Name: "Z1", Owner: "agent", OwnerSource: SourceMCP, Created: made, LastUsed: made}); err != nil {
		t.Fatal(err)
	}
	if err := TouchVM("z1"); err != nil {
		t.Fatal(err)
	}
	r, ok, err := readRecord("z1")
	if err != nil || !ok {
		t.Fatalf("record of z1: ok=%v err=%v", ok, err)
	}
	if r.Owner != "agent" || !r.Created.Equal(made) || !r.LastUsed.After(made) {
		t.Fatalf("after a touch the record is %+v; want the owner and creation kept and last use moved", r)
	}

	if err := TouchVM("unrecorded"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := readRecord("unrecorded"); ok {
		t.Fatal("using a VM with no record gave it one")
	}

	records, bad, err := VMRecords()
	if err != nil || len(bad) != 0 || len(records) != 1 || records[0].Name != "Z1" {
		t.Fatalf("VMRecords = %+v, bad %v, err %v", records, bad, err)
	}
	for i := 0; i < 2; i++ {
		if err := ForgetVM("z1"); err != nil {
			t.Fatalf("forget #%d: %v", i+1, err)
		}
	}
	if _, ok, _ := readRecord("z1"); ok {
		t.Fatal("the record survived ForgetVM")
	}
}

// TestUnreadableRecordIsReportedNotDropped: a record that does not parse
// must not make its VM look unowned, so it is listed as bad.
//
// Negative control, run by hand: `continue` without appending to bad in
// VMRecords and bad is empty.
func TestUnreadableRecordIsReportedNotDropped(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if err := os.MkdirAll(RecordsDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(recordPath("broken"), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	records, bad, err := VMRecords()
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 0 || len(bad) != 1 {
		t.Fatalf("records %v, bad %v; want the broken one reported as bad", records, bad)
	}
}
