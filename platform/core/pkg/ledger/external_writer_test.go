package ledger

import (
	"path/filepath"
	"testing"
)

func TestExternalAuditWriterAppendsDisjointSessionChainWhileDaemonHoldsLock(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "ledger.db")
	daemon, err := OpenLedger(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer daemon.Close()
	ext, err := OpenExternalAuditWriter(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer ext.Close()
	rec, err := ext.AppendSignedEvent("eval-llm:run-test", "llm_spend_estimated", map[string]any{
		"provider": "nvidia", "estimated_usd": 0.0001, "heuristic": true,
	}, nil)
	if err != nil || rec == nil || rec.EntryHash == "" {
		t.Fatalf("external append = rec=%+v err=%v", rec, err)
	}
	faults, err := daemon.VerifyChain("")
	if err != nil || len(faults) != 0 {
		t.Fatalf("chain verify after external writer: faults=%+v err=%v", faults, err)
	}
	// A second external append on the same per-invocation scope extends the
	// same chain instead of forking it.
	if _, err := ext.AppendSignedEvent("eval-llm:run-test", "llm_spend_estimated", map[string]any{
		"provider": "nvidia", "estimated_usd": 0.0002, "heuristic": true,
	}, nil); err != nil {
		t.Fatal(err)
	}
	faults, err = daemon.VerifyChain("eval-llm:run-test")
	if err != nil || len(faults) != 0 {
		t.Fatalf("scoped chain verify: faults=%+v err=%v", faults, err)
	}
}
