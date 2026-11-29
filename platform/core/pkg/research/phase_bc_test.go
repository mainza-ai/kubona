package research

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNegativeRegistryIsTypedAndIdempotent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "negative.jsonl")
	reg, err := NewNegativeRegistry(path)
	if err != nil {
		t.Fatal(err)
	}
	item := NegativeResult{Cause: CauseHardware, JobID: "j1", Summary: "readout drift", CreatedAt: time.Unix(1, 0).UTC()}
	a, err := reg.Add(item)
	if err != nil {
		t.Fatal(err)
	}
	b, err := reg.Add(item)
	if err != nil {
		t.Fatal(err)
	}
	if a.ID != b.ID {
		t.Fatalf("idempotent add changed id: %q vs %q", a.ID, b.ID)
	}
	reloaded, err := NewNegativeRegistry(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.List(CauseHardware); len(got) != 1 || got[0].Summary != "readout drift" {
		t.Fatalf("reloaded = %+v", got)
	}
	if _, err := reg.Add(NegativeResult{Cause: "made-up", Summary: "x"}); err == nil {
		t.Fatal("unknown cause must refuse")
	}
}

func TestCausalGraphRefusesCyclesAndSuggestsInterventions(t *testing.T) {
	g, err := NewCausalGraph([]string{"noise", "readout", "energy"}, []CauseEdge{{From: "noise", To: "readout"}, {From: "readout", To: "energy"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := g.AddEdge(CauseEdge{From: "energy", To: "noise"}); err == nil {
		t.Fatal("cycle must refuse")
	}
	cands, err := g.InterventionCandidates("energy")
	if err != nil {
		t.Fatal(err)
	}
	if len(cands) != 1 || cands[0] != "readout" {
		t.Fatalf("candidates = %+v", cands)
	}
	if err := g.MarkObserved("readout"); err != nil {
		t.Fatal(err)
	}
	cands, _ = g.InterventionCandidates("energy")
	if len(cands) != 0 {
		t.Fatalf("observed parent must not be a candidate: %+v", cands)
	}
}

func TestHypothesisGateFailsClosed(t *testing.T) {
	th := DefaultHypothesisThresholds()
	pass, err := GateHypothesis(HypothesisEvidence{Novelty: .8, Feasibility: .8, Falsifiability: .8,
		SourceReceipts: 2, Prediction: "energy below -1.0", Executable: true}, th)
	if err != nil || !pass.Pass {
		t.Fatalf("expected pass: %+v %v", pass, err)
	}
	fail, _ := GateHypothesis(HypothesisEvidence{Novelty: .9, Feasibility: .9, Falsifiability: .9}, th)
	if fail.Pass || len(fail.Reasons) < 3 {
		t.Fatalf("expected fail-closed: %+v", fail)
	}
}

func TestDebateStopsAtConsensusAndDoesNotFakeAgreement(t *testing.T) {
	out, err := RunDebate([]DebateRound{{Votes: []string{"a", "a", "b"}}, {Votes: []string{"a", "a", "a"}}}, 0.7, 2)
	if err != nil {
		t.Fatal(err)
	}
	if !out.Consensus || out.Rounds != 2 || out.Winner != "a" {
		t.Fatalf("debate = %+v", out)
	}
	out, err = RunDebate([]DebateRound{{Votes: []string{"a", "b"}}, {Votes: []string{"a", "b"}}}, 0.9, 2)
	if err != nil {
		t.Fatal(err)
	}
	if out.Consensus || out.Stopped == "" {
		t.Fatalf("expected honest non-consensus: %+v", out)
	}
}

func TestTieredMemoryConsolidatesAndLongHorizonDecays(t *testing.T) {
	now := time.Unix(10_000, 0).UTC()
	items := []TieredMemoryItem{
		{ID: "old", Tier: TierEpisodic, Importance: 1, CreatedAt: now.Add(-48 * time.Hour), Provenance: "run:1"},
		{ID: "new", Tier: TierEpisodic, Importance: 2, CreatedAt: now},
	}
	out, moved, err := Consolidate(items, now, 24*time.Hour, 48*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if len(moved) != 1 || out[0].Tier != TierSemantic || out[0].Provenance != "run:1" {
		t.Fatalf("consolidated = %+v moved=%+v", out, moved)
	}
	if p, _ := LongHorizonSuccess(0.99, 100); p < 0.36 || p > 0.37 {
		t.Fatalf("compounding = %v", p)
	}
}

func TestReproductionVerifiesHashesAndRefusesExecutionWithoutSandbox(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "artifact.txt"), []byte("real"), 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("real"))
	manifest := ReproductionManifest{Files: map[string]string{"artifact.txt": hex.EncodeToString(sum[:])}, Command: []string{"python", "run.py"}}
	rep, err := Reproduce(manifest, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Match || rep.Executable || rep.Refusal == "" {
		t.Fatalf("expected hash-only refusal: %+v", rep)
	}
	manifest.Files["artifact.txt"] = "deadbeef"
	rep, err = VerifyManifest(manifest, dir)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Match || len(rep.Mismatched) != 1 {
		t.Fatalf("expected mismatch: %+v", rep)
	}
}

func TestDynamicBenchmarkIsDeterministicAndContaminationAware(t *testing.T) {
	now := time.Unix(1_700_000_000, 0).UTC()
	a, err := GenerateBenchmark(7, 6, []string{"solve {{draw}}"}, now)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := GenerateBenchmark(7, 6, []string{"solve {{draw}}"}, now)
	for i := range a {
		if a[i].ID != b[i].ID || a[i].Provenance != b[i].Provenance {
			t.Fatalf("non-deterministic generation at %d", i)
		}
	}
	rep := CheckContamination(a, []string{a[0].ID})
	if rep.Exposed != 1 || rep.Clean != 5 {
		t.Fatalf("contamination = %+v", rep)
	}
}

func TestTwinStorePersistsAndReportsDrift(t *testing.T) {
	path := filepath.Join(t.TempDir(), "twins.json")
	store, err := NewTwinStore(path)
	if err != nil {
		t.Fatal(err)
	}
	first := TwinState{Backend: "ibm", Metrics: map[string]float64{"t1": 100}}
	if _, err := store.Save(first); err != nil {
		t.Fatal(err)
	}
	second := TwinState{Backend: "ibm", Metrics: map[string]float64{"t1": 80}}
	rec, err := store.Save(second)
	if err != nil {
		t.Fatal(err)
	}
	drift, err := rec.Drift()
	if err != nil || drift < .19 || drift > .21 {
		t.Fatalf("drift=%v err=%v", drift, err)
	}
	reloaded, err := NewTwinStore(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := reloaded.Get("ibm")
	if err != nil || got.Current.Metrics["t1"] != 80 || got.Previous == nil {
		t.Fatalf("reloaded=%+v err=%v", got, err)
	}
}

func TestBenchmarkRefusesUnboundedGeneration(t *testing.T) {
	if _, err := GenerateBenchmark(1, 10001, []string{"x"}, time.Unix(1, 0)); err == nil {
		t.Fatal("unbounded benchmark generation must refuse")
	}
}

func TestResourceRoutingMitigationAndTwin(t *testing.T) {
	est, err := EstimateResources(ResourceRequest{LogicalQubits: 10, LogicalTCount: 100, LogicalClifford: 50,
		CodeDistance: 5, PhysicalError: 1e-3, Threshold: 1e-2})
	if err != nil {
		t.Fatal(err)
	}
	if est.PhysicalQubitsTotal <= 10 || est.LogicalError <= 0 || !est.Illustrative {
		t.Fatalf("estimate = %+v", est)
	}
	route, err := EstimateRouting(CouplingMap{Adjacency: map[int][]int{0: {1}, 1: {0, 2}, 2: {1}}}, [][2]int{{0, 2}, {0, 9}})
	if err != nil {
		t.Fatal(err)
	}
	if route.Swaps != 1 || route.Unroutable != 1 {
		t.Fatalf("routing = %+v", route)
	}
	mit, _ := SelectMitigation(MitigationCalibration{Drift: .3})
	if mit.Method != "cdr" {
		t.Fatalf("mitigation = %+v", mit)
	}
	twin := NewTwin()
	state := TwinState{Backend: "ibm", Metrics: map[string]float64{"t1": 100}, UpdatedAt: time.Unix(10, 0).UTC()}
	if err := twin.Update(state); err != nil {
		t.Fatal(err)
	}
	drift, err := twin.Drift("ibm", TwinState{Backend: "ibm", Metrics: map[string]float64{"t1": 80}})
	if err != nil || drift < .24 || drift > .26 {
		t.Fatalf("drift = %v err=%v", drift, err)
	}
}

func TestFederatedClaimCheckRequiresGrant(t *testing.T) {
	f := NewFederatedIndex()
	c, err := f.AddClaim(SiloClaim{Tenant: "lab-a", ClaimID: "c1", Text: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Check("lab-b", "read", ""); err == nil {
		t.Fatal("empty hash must refuse")
	}
	none, _ := f.Check("lab-b", "read", c.Hash)
	if len(none) != 0 {
		t.Fatalf("no grant leaked: %+v", none)
	}
	if err := f.Grant(Grant{From: "lab-a", To: "lab-b", Scope: "read"}); err != nil {
		t.Fatal(err)
	}
	got, _ := f.Check("lab-b", "read", c.Hash)
	if len(got) != 1 || got[0].Text != "" {
		t.Fatalf("expected redacted match: %+v", got)
	}
}

func TestServiceTwinReturnsSerializableState(t *testing.T) {
	t.Setenv("KUBONA_STATE_DIR", t.TempDir())
	payload, _ := json.Marshal(map[string]any{"state": map[string]any{
		"backend": "ibm", "metrics": map[string]float64{"t1": 100},
	}})
	out, err := Run("twin", payload)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "\"backend\":\"ibm\"") || !strings.Contains(string(raw), "\"t1\":100") {
		t.Fatalf("twin state not serialized: %s", raw)
	}
}

func TestDockerReproArgsAreRestricted(t *testing.T) {
	d := NewDockerExecutor("kubona-repro:1")
	args := dockerReproArgs(d, "/tmp/work", []string{"python", "run.py"})
	joined := strings.Join(args, " ")
	for _, want := range []string{"--network none", "--read-only", "/tmp/work:/workspace:ro", "--pids-limit 128", "no-new-privileges", "kubona-repro:1 python run.py"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in %s", want, joined)
		}
	}
}

func TestServiceDispatchAndExternalWorker(t *testing.T) {
	payload, _ := json.Marshal(ConformalRequest{Residuals: []float64{1, 2, 3}, Alpha: 0.1})
	if _, err := Run("conformal", payload); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBONA_RESEARCH_REPRO_ENABLE", "")
	if _, err := Run("reproduce_run", json.RawMessage(`{"manifest":{"files":{"x":"y"}},"root":"/tmp"}`)); err == nil {
		t.Fatal("reproduction execution must be disabled by default")
	}
	if _, err := Run("qec_lab", json.RawMessage(`{}`)); err == nil {
		t.Fatal("python worker kind must fail closed in Go")
	} else if _, ok := err.(*ExternalWorkerError); !ok {
		t.Fatalf("wrong error type: %T", err)
	}
	if _, err := Run("nope", nil); err == nil {
		t.Fatal("unknown kind must refuse")
	}
}

func TestCausalStorePersistsAcrossInstances(t *testing.T) {
	path := filepath.Join(t.TempDir(), "causal.json")
	store, err := NewCausalStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Save("drift", []string{"noise", "readout"}, []CauseEdge{{From: "noise", To: "readout"}}); err != nil {
		t.Fatal(err)
	}
	reloaded, _ := NewCausalStore(path)
	got, err := reloaded.Get("drift")
	if err != nil || len(got.Edges) != 1 {
		t.Fatalf("got=%+v err=%v", got, err)
	}
	ids, err := reloaded.List()
	if err != nil || len(ids) != 1 || ids[0] != "drift" {
		t.Fatalf("ids=%v err=%v", ids, err)
	}
}

func TestFederatedStorePersistsRedactedClaims(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fed.json")
	store, err := NewFederatedStore(path)
	if err != nil {
		t.Fatal(err)
	}
	claim, err := store.AddClaim(SiloClaim{Tenant: "lab-a", ClaimID: "c1", Text: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	if claim.Text != "" {
		t.Fatal("raw claim text must not persist")
	}
	if err := store.Grant(Grant{From: "lab-a", To: "lab-b", Scope: "read"}); err != nil {
		t.Fatal(err)
	}
	reloaded, _ := NewFederatedStore(path)
	got, err := reloaded.Check("lab-b", "read", claim.Hash)
	if err != nil || len(got) != 1 || got[0].Text != "" {
		t.Fatalf("got=%+v err=%v", got, err)
	}
	none, _ := reloaded.Check("lab-c", "read", claim.Hash)
	if len(none) != 0 {
		t.Fatalf("ungranted silo leaked: %+v", none)
	}
}

func TestCausalTopologicalOrderIsDeterministic(t *testing.T) {
	g, err := NewCausalGraph([]string{"c", "a", "b"}, []CauseEdge{{From: "a", To: "b"}})
	if err != nil {
		t.Fatal(err)
	}
	first, _ := g.TopologicalOrder()
	second, _ := g.TopologicalOrder()
	if len(first) != 3 || strings.Join(first, ",") != strings.Join(second, ",") {
		t.Fatalf("nondeterministic order: %v vs %v", first, second)
	}
}

func TestTwinStoreRefusesNonFiniteMetrics(t *testing.T) {
	store, _ := NewTwinStore(filepath.Join(t.TempDir(), "t.json"))
	if _, err := store.Save(TwinState{Backend: "b", Metrics: map[string]float64{"t1": math.NaN()}}); err == nil {
		t.Fatal("NaN metric must refuse")
	}
}

func TestDockerReproDropsCapabilities(t *testing.T) {
	args := strings.Join(dockerReproArgs(NewDockerExecutor("img"), "/tmp", []string{"true"}), " ")
	if !strings.Contains(args, "--cap-drop ALL") {
		t.Fatalf("cap-drop missing: %s", args)
	}
}

type fakeReproExecutor struct{ out string }

func (f fakeReproExecutor) Execute(string, []string, string) (string, error) { return f.out, nil }

func TestReproduceChecksExpectedOutput(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("x"))
	m := ReproductionManifest{Files: map[string]string{"a": hex.EncodeToString(sum[:])},
		Command: []string{"cat", "a"}, Image: "img", ExpectStdout: "expected"}
	rep, err := Reproduce(m, dir, fakeReproExecutor{out: "wrong"})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Match || rep.Refusal == "" {
		t.Fatalf("expected mismatch: %+v", rep)
	}
}

func TestTemporalSplitAndNegativeCounts(t *testing.T) {
	now := time.Unix(100, 0).UTC()
	inst := []BenchmarkInstance{{ID: "a", CreatedAt: now.Add(-time.Hour)}, {ID: "b", CreatedAt: now}}
	train, hold, err := TemporalSplit(inst, now)
	if err != nil || len(train) != 1 || len(hold) != 1 {
		t.Fatalf("split=%v/%v err=%v", train, hold, err)
	}
	reg, _ := NewNegativeRegistry(filepath.Join(t.TempDir(), "n.jsonl"))
	_, _ = reg.Add(NegativeResult{Cause: CauseOther, Summary: "x"})
	if reg.Counts()[CauseOther] != 1 {
		t.Fatalf("counts=%v", reg.Counts())
	}
}

func TestServicePersistenceDispatch(t *testing.T) {
	t.Setenv("KUBONA_STATE_DIR", t.TempDir())
	if _, err := Run("capabilities", nil); err != nil {
		t.Fatal(err)
	}
	bt, _ := json.Marshal(map[string]any{"observations": []map[string]any{
		{"x": []float64{-1.0}, "y": 1.0}, {"x": []float64{0.0}, "y": 0.0}, {"x": []float64{1.0}, "y": 1.0},
		{"x": []float64{2.0}, "y": 4.0}, {"x": []float64{3.0}, "y": 9.0}, {"x": []float64{4.0}, "y": 16.0},
		{"x": []float64{5.0}, "y": 25.0}, {"x": []float64{6.0}, "y": 36.0},
	}})
	if _, err := Run("selector_backtest", bt); err != nil {
		t.Fatal(err)
	}
	cs, _ := json.Marshal(map[string]any{"id": "g", "nodes": []string{"a", "b"}, "edges": []map[string]string{{"from": "a", "to": "b"}}})
	if _, err := Run("causal_save", cs); err != nil {
		t.Fatal(err)
	}
	if _, err := Run("causal_get", json.RawMessage(`{"id":"g"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := Run("causal_list", nil); err != nil {
		t.Fatal(err)
	}
	fc, _ := json.Marshal(SiloClaim{Tenant: "a", ClaimID: "c", Text: "x"})
	if _, err := Run("federated_add_claim", fc); err != nil {
		t.Fatal(err)
	}
	if _, err := Run("federated_grant", json.RawMessage(`{"from":"a","to":"b","scope":"read"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := Run("twin", json.RawMessage(`{"state":{"backend":"b","metrics":{"t1":1}}}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := Run("twin_get", json.RawMessage(`{"backend":"b"}`)); err != nil {
		t.Fatal(err)
	}
}
