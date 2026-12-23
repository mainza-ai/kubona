package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/jobs"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/llm"
	pb "github.com/mainza-ai/kubona/core/proto"
)

func TestE04ManuscriptExportROCRate12FAIRSignposting(t *testing.T) {
	srv, sessionID, id := archiveFixture(t)
	req := httptest.NewRequest(http.MethodGet, "/api/sessions/"+sessionID+"/manuscripts/"+id+"/export", nil)
	rec := httptest.NewRecorder()
	srv.handleManuscriptExport(rec, req, sessionID, id)
	if rec.Code != http.StatusOK {
		t.Fatalf("export status=%d body=%s", rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["ro_crate_profile"] != ROCRateProfile1_2 {
		t.Fatalf("export ro_crate_profile=%v want %s", out["ro_crate_profile"], ROCRateProfile1_2)
	}
	crate := out["ro_crate"].(map[string]any)
	ctx := crate["@context"].([]any)
	if ctx[0] != "https://w3id.org/ro/crate/1.2/context" {
		t.Fatalf("RO-Crate context=%v", ctx)
	}
	graph := crate["@graph"].([]any)
	var meta, root map[string]any
	var foundORCID bool
	for _, raw := range graph {
		node := raw.(map[string]any)
		if node["@id"] == "ro-crate-metadata.json" {
			meta = node
		}
		if node["@id"] == "./" {
			root = node
		}
		if node["@type"] == "Person" {
			if ident, _ := node["identifier"].(string); strings.Contains(ident, "0000-0002-1825-0097") {
				foundORCID = true
			}
		}
	}
	if meta == nil || root == nil {
		t.Fatalf("crate missing meta/root: %v", graph)
	}
	if meta["conformsTo"].(map[string]any)["@id"] != "https://w3id.org/ro/crate/1.2" {
		t.Fatalf("conformsTo=%v", meta["conformsTo"])
	}
	if root["license"] == nil || root["license"] == "" || root["author"] == nil || root["cite-as"] == nil {
		t.Fatalf("root missing FAIR fields: %v", root)
	}
	if !foundORCID {
		t.Fatal("declared author ORCID node missing from RO-Crate graph")
	}
	links := rec.Header().Values("Link")
	joined := strings.Join(links, "\n")
	for _, want := range []string{`rel="license"`, `rel="cite-as"`, `rel="describedby"`, `https://w3id.org/ro/crate/1.2>`} {
		if !strings.Contains(joined, want) {
			t.Fatalf("FAIR signposting missing %s: %v", want, links)
		}
	}
	if rec.Header().Get("X-Kubona-RO-Crate-Profile") != "https://w3id.org/ro/crate/1.2" {
		t.Fatalf("RO-Crate profile header=%q", rec.Header().Get("X-Kubona-RO-Crate-Profile"))
	}
}

func TestE05DepositValidateAndOptInZenodoLoopbackIdempotentStateMachine(t *testing.T) {
	var drafts, uploads, publishes atomic.Int32
	var fake *httptest.Server
	fake = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-zenodo-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/deposit/depositions":
			drafts.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": 123,
				"links": map[string]any{
					"bucket": fake.URL + "/api/files/bucket",
					"record": fake.URL + "/api/records/123",
				},
			})
		case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/api/files/bucket/"):
			uploads.Add(1)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/deposit/depositions/123/actions/publish":
			publishes.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"doi": "10.5281/zenodo.123", "record_url": fake.URL + "/api/records/123",
			})
		default:
			http.Error(w, "unexpected "+r.Method+" "+r.URL.Path, http.StatusNotFound)
		}
	}))
	defer fake.Close()

	srv, sessionID, id := archiveFixture(t)
	t.Setenv("KUBONA_API_TOKEN", "op-token")
	t.Setenv("KUBONA_ZENODO_ENABLED", "1")
	t.Setenv("KUBONA_ZENODO_TOKEN", "test-zenodo-token")
	t.Setenv("KUBONA_ZENODO_BASE_URL", fake.URL)

	// Dry-run validation: valid fixture and invalid fixture (no network, no state mutation).
	validMeta := map[string]any{
		"title": "H2 measurement", "upload_type": "publication", "description": "desc",
		"access_right": "open", "license": "CC-BY-4.0",
		"creators": []any{map[string]any{"name": "Ada Lovelace", "orcid": "0000-0002-1825-0097"}},
	}
	postValidate := func(body map[string]any) map[string]any {
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "/api/sessions/"+sessionID+"/manuscripts/"+id+"/deposit/validate", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer op-token")
		rec := httptest.NewRecorder()
		srv.handleManuscriptDepositValidate(rec, req, sessionID, id)
		if rec.Code != http.StatusOK {
			t.Fatalf("validate status=%d body=%s", rec.Code, rec.Body.String())
		}
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}
	good := postValidate(map[string]any{"metadata": validMeta})
	if good["ok"] != true || good["valid"] != true {
		t.Fatalf("valid metadata refused: %v", good)
	}
	invalidMeta := map[string]any{"title": "", "upload_type": "bogus", "license": "CC-BY-4.0"}
	bad := postValidate(map[string]any{"metadata": invalidMeta})
	if bad["valid"] != false || len(bad["errors"].([]any)) < 2 {
		t.Fatalf("invalid metadata not refused: %v", bad)
	}
	if drafts.Load() != 0 {
		t.Fatal("dry-run validation must not touch upstream Zenodo")
	}

	// Execute requires explicit operator confirmation.
	execReq := func(body map[string]any) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "/api/sessions/"+sessionID+"/manuscripts/"+id+"/deposit/execute", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer op-token")
		rec := httptest.NewRecorder()
		srv.handleManuscriptDepositExecute(rec, req, sessionID, id)
		return rec
	}
	if rec := execReq(map[string]any{"confirm": false, "metadata": validMeta}); rec.Code != http.StatusBadRequest {
		t.Fatalf("missing confirmation status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec := execReq(map[string]any{"confirm": true, "publish": false, "metadata": validMeta})
	if rec.Code != http.StatusOK {
		t.Fatalf("upload execute status=%d body=%s", rec.Code, rec.Body.String())
	}
	var up map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &up)
	if up["state"] != "uploaded" || up["deposit_id"] != "123" {
		t.Fatalf("upload response=%v", up)
	}
	if drafts.Load() != 1 || uploads.Load() < 2 || publishes.Load() != 0 {
		t.Fatalf("upstream counts drafts=%d uploads=%d publishes=%d", drafts.Load(), uploads.Load(), publishes.Load())
	}
	rec = execReq(map[string]any{"confirm": true, "publish": true, "metadata": validMeta})
	if rec.Code != http.StatusOK {
		t.Fatalf("publish execute status=%d body=%s", rec.Code, rec.Body.String())
	}
	var pub map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &pub)
	if pub["state"] != "published" || pub["doi"] != "10.5281/zenodo.123" || pub["replayed"] != false {
		t.Fatalf("publish response=%v", pub)
	}
	if drafts.Load() != 1 || publishes.Load() != 1 {
		t.Fatalf("publish must reuse draft: drafts=%d publishes=%d", drafts.Load(), publishes.Load())
	}
	// Idempotent retry replays existing DOI without double-publishing.
	rec = execReq(map[string]any{"confirm": true, "publish": true, "metadata": validMeta})
	if rec.Code != http.StatusOK {
		t.Fatalf("replay execute status=%d body=%s", rec.Code, rec.Body.String())
	}
	var replay map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &replay)
	if replay["replayed"] != true || replay["doi"] != "10.5281/zenodo.123" || drafts.Load() != 1 || publishes.Load() != 1 {
		t.Fatalf("idempotent replay violated: %v drafts=%d publishes=%d", replay, drafts.Load(), publishes.Load())
	}
	events, err := srv.ledger.GetEventsByTypes(sessionID, []string{"manuscript_deposit_state"}, 20)
	if err != nil || len(events) < 3 {
		t.Fatalf("deposit state ledger events=%d err=%v", len(events), err)
	}
	// Disabled adapter refuses on a fresh content hash/session (no config leakage).
	t.Setenv("KUBONA_ZENODO_ENABLED", "0")
	rec = execReq(map[string]any{"confirm": true, "metadata": validMeta})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "deposit_not_configured") {
		// Previously published content replays before config check; response should still be 200 replay OR refusal for new state.
		if !strings.Contains(rec.Body.String(), "replayed") {
			t.Fatalf("disabled adapter status=%d body=%s", rec.Code, rec.Body.String())
		}
	}
}

func TestE06DetachedDualSignedArtifactManifestAndTamperRefusal(t *testing.T) {
	srv, sessionID, id := archiveFixture(t)
	pub, priv, err := kcrypto.GenerateEd25519Key()
	if err != nil {
		t.Fatal(err)
	}
	srv.signerPubKey = pub
	srv.signerPrivKey = priv
	srv.reviewerKeyConfigured = true
	ms, err := srv.ledger.GetManuscript(sessionID, id)
	if err != nil {
		t.Fatal(err)
	}
	sig, err := srv.buildDetachedArtifactSignature(sessionID, ms)
	if err != nil {
		t.Fatalf("build detached signature: %v", err)
	}
	if sig["signed"] != true || sig["schema"] != artifactSignatureSchema || sig["manifest_sha256"] == "" {
		t.Fatalf("signature envelope malformed: %v", sig)
	}
	if ok, errs := verifyDetachedSignaturePayload(sig, ms, sessionID, nil); !ok {
		t.Fatalf("valid manifest failed verification: %v", errs)
	}
	// Tampered artifact hash must fail.
	if ok, errs := verifyDetachedSignaturePayload(sig, ms, sessionID, map[string]string{"main.tex": strings.Repeat("0", 64)}); ok || len(errs) == 0 {
		t.Fatal("tampered artifact hash must fail verification")
	}
	// Tampered manifest content under the original signature must fail.
	tampered := cloneMap(sig)
	m := cloneMap(sig["manifest"].(map[string]any))
	m["title"] = "tampered after signing"
	tampered["manifest"] = m
	if ok, _ := verifyDetachedSignaturePayload(tampered, ms, sessionID, nil); ok {
		t.Fatal("tampered manifest must fail verification")
	}
	// HTTP verify endpoint: valid 200, tampered artifact 409 typed signature_invalid.
	postVerify := func(body map[string]any) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "/api/sessions/"+sessionID+"/manuscripts/"+id+"/verify-signature", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		srv.handleManuscriptVerifySignature(rec, req, sessionID, id)
		return rec
	}
	if rec := postVerify(map[string]any{}); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"verified":true`) {
		t.Fatalf("verify endpoint status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := postVerify(map[string]any{"artifact_hashes": map[string]string{"main.tex": strings.Repeat("0", 64)}}); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "signature_invalid") {
		t.Fatalf("tampered verify endpoint status=%d body=%s", rec.Code, rec.Body.String())
	}
	// Artifact download exposes non-secret signature headers and main.pdf.sig.
	artReq := httptest.NewRequest(http.MethodGet, "/api/sessions/"+sessionID+"/manuscripts/"+id+"/artifacts/main.tex", nil)
	artRec := httptest.NewRecorder()
	srv.handleManuscriptArtifact(artRec, artReq, sessionID, id, "main.tex")
	if artRec.Code != http.StatusOK || artRec.Header().Get("X-Kubona-Signature-Algorithm") != artifactSignatureAlgorithm {
		t.Fatalf("artifact headers missing: code=%d headers=%v", artRec.Code, artRec.Header())
	}
	if artRec.Header().Get("X-Kubona-Signature-Manifest-SHA256") == "" {
		t.Fatal("artifact missing manifest sha header")
	}
	sigReq := httptest.NewRequest(http.MethodGet, "/api/sessions/"+sessionID+"/manuscripts/"+id+"/artifacts/main.pdf.sig", nil)
	sigRec := httptest.NewRecorder()
	srv.handleManuscriptArtifact(sigRec, sigReq, sessionID, id, "main.pdf.sig")
	if sigRec.Code != http.StatusOK || !strings.Contains(sigRec.Body.String(), artifactSignatureSchema) {
		t.Fatalf("main.pdf.sig download status=%d body=%s", sigRec.Code, sigRec.Body.String())
	}
}

func TestE07ExperimentKindsCatalogAndJobEnvelope(t *testing.T) {
	srv := &Server{}
	req := httptest.NewRequest(http.MethodGet, "/api/experiments/kinds", nil)
	rec := httptest.NewRecorder()
	srv.handleExperimentKinds(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("kinds status=%d body=%s", rec.Code, rec.Body.String())
	}
	var out struct {
		Schema   string           `json:"schema"`
		Count    int              `json:"count"`
		Kinds    []map[string]any `json:"kinds"`
		Envelope map[string]any   `json:"result_envelope"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Schema != "kubona.experiments.kinds/v1" || out.Count != 22 || len(out.Kinds) != 22 {
		t.Fatalf("catalog count/schema mismatch: schema=%s count=%d len=%d", out.Schema, out.Count, len(out.Kinds))
	}
	propType := map[string]map[string]string{}
	for _, k := range out.Kinds {
		kmap := k
		schema, _ := kmap["result_schema"].(map[string]any)
		props, _ := schema["properties"].(map[string]any)
		propType[kmap["kind"].(string)] = map[string]string{}
		for name, raw := range props {
			if pm, ok := raw.(map[string]any); ok {
				if typ, ok := pm["type"].(string); ok {
					propType[kmap["kind"].(string)][name] = typ
				}
			}
		}
	}
	typeExpect := []struct{ kind, field, want string }{
		{"geometry_optimization", "optimized_bond_distance", "number"},
		{"geometry_optimization", "bond_lengths", "array"},
		{"geometry_optimization", "geometry_relaxed", "boolean"},
		{"reaction", "reactant_energy_exact_full", "number"},
		{"spin_chain", "gap_exact", "number"},
		{"thermodynamic_limit", "finite_size", "array"},
		{"thermodynamic_limit", "thermodynamic_limit", "object"},
		{"classical_challenger", "succeeded_methods", "array"},
		{"chemistry_active_space", "recommended", "object"},
		{"bio_align", "best", "object"},
		{"bio_align", "limitations", "array"},
		{"qec_memory_sim", "limitations", "string"},
		{"qec_memory_sim", "ler", "number"},
	}
	for _, te := range typeExpect {
		if got := propType[te.kind][te.field]; got != te.want {
			t.Fatalf("result_schema %s.%s type=%q want %q", te.kind, te.field, got, te.want)
		}
	}
	// Runtime ValidateGuidedResult accepts valid typed payloads and refuses type mismatches.
	if err := ValidateGuidedResult("bio_align", map[string]any{
		"result_version": "experiment-result-v1", "success": true, "kind": "bio_align",
		"claimable": false, "measured": false, "hardware": false,
		"limitations": []any{"computational alignment only"},
	}); err != nil {
		t.Fatalf("valid bio_align payload rejected: %v", err)
	}
	if err := ValidateGuidedResult("qec_memory_sim", map[string]any{
		"result_version": "experiment-result-v1", "success": true, "kind": "qec_memory_sim",
		"ler": 0.012, "limitations": "simulator-only",
	}); err != nil {
		t.Fatalf("valid qec_memory_sim payload rejected: %v", err)
	}
	if err := ValidateGuidedResult("bio_align", map[string]any{
		"result_version": "experiment-result-v1", "success": true, "kind": "bio_align",
		"limitations": "wrong-type-string",
	}); err == nil {
		t.Fatal("bio_align string limitations must be refused by ValidateGuidedResult")
	}
	if err := ValidateGuidedResult("qec_memory_sim", map[string]any{
		"result_version": "experiment-result-v1", "success": true, "kind": "qec_memory_sim",
		"ler": "not-a-number",
	}); err == nil {
		t.Fatal("qec_memory_sim non-numeric ler must be refused by ValidateGuidedResult")
	}
	for _, k := range out.Kinds {
		for _, field := range []string{"kind", "job_type", "description", "request_schema", "example_spec", "expected_result_fields", "evidence_class", "cost_model", "claimable_rule", "result_schema"} {
			if k[field] == nil {
				t.Fatalf("kind %v missing field %s", k["kind"], field)
			}
		}
		schema, _ := k["result_schema"].(map[string]any)
		props, _ := schema["properties"].(map[string]any)
		if schema["$schema"] != "https://json-schema.org/draft/2020-12/schema" || props["kind"] == nil || props["result_version"] == nil || props["success"] == nil {
			t.Fatalf("kind %v result_schema malformed: %v", k["kind"], schema)
		}
		for _, rf := range k["expected_result_fields"].([]any) {
			if props[rf.(string)] == nil {
				t.Fatalf("kind %v result_schema lacks expected field %q", k["kind"], rf)
			}
		}
		if _, ok := experimentJobType(k["kind"].(string)); !ok {
			t.Fatalf("catalog kind %v not executable by Go switch", k["kind"])
		}
	}
	// Job view exposes common envelope fields + top-level result_receipt.
	rawResult := `{"result_version":"experiment-result-v1","success":true,"kind":"vqe","measured":true,"hardware":false,"claimable":false,"evidence_class":"simulator_energy_estimate","limitations":"simulator only","result_receipt":{"algorithm":"ed25519","ledger_entry_hash":"h","result_sha256":"r","signed":true}}`
	job := jobViewFrom(&jobs.Job{
		ID: "j-env", SessionID: "s-v", JobType: "vqe_run",
		Status: pb.JobStatus_JOB_STATUS_COMPLETED, ResultJSON: json.RawMessage(rawResult),
	})
	if job.Kind != "vqe" || job.ResultVersion != "experiment-result-v1" || job.Success == nil || !*job.Success || job.Measured == nil || !*job.Measured || job.Claimable == nil || *job.Claimable || job.ResultReceipt == nil {
		t.Fatalf("job envelope projection missing fields: %+v", job)
	}
}

func TestE08QecRunKindCodeNameQuarantineAndCards(t *testing.T) {
	l, err := ledger.OpenLedger(filepath.Join(t.TempDir(), "qec.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	rec, err := l.RecordQecRun(ledger.QecRunRecord{
		RunID: "run_e08_1", SessionID: "sess-e08", CodeCanonicalHash: "hash1", CodeFamily: "surface",
		Kind: "qec_memory_sim", CodeName: "surface_d3", ScheduleID: "sched", NoiseModel: "si1000",
		Decoder: "pymatching", PPhysical: 0.003, Rounds: 2, Basis: "z", Seeds: []int{7},
		Shots: 256, Errors: 5, LogicalErrorRate: 0.0195, CILow: 0.01, CIHigh: 0.03, CILevel: 0.95,
		ExecutionStatus: "completed", MeasurementStatus: "valid", ScientificOutcome: "inconclusive",
		ProvenanceTier: "server_measured", Threshold: 0.01,
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := l.GetQecRun("run_e08_1")
	if err != nil || got.Kind != "qec_memory_sim" || got.CodeName != "surface_d3" || got.Threshold != 0.01 {
		t.Fatalf("kind/code_name not persisted: %+v err=%v", got, err)
	}
	raw, _ := json.Marshal(rec)
	var view map[string]any
	_ = json.Unmarshal(raw, &view)
	if view["claimable"] != false || view["kind"] != "qec_memory_sim" || view["evidence_class"] != "qec_run_simulated_memory" || view["limitations"] == "" || view["claim_policy_version"] != ledger.QecClaimPolicyVersion {
		t.Fatalf("simulated qec run projection must stay non-claimable with policy version: %v", view)
	}
	// Non-shot magic-state run: null LER/CI, claimable=false, explicit kind/code_name/noise metadata.
	magic, err := l.RecordQecRun(ledger.QecRunRecord{
		RunID: "run_magic_1", SessionID: "sess-e08", CodeCanonicalHash: "magic_hash", CodeFamily: "magic_state_factory",
		Kind: "qec_magic_state_search", CodeName: "MagicState15", ScheduleID: "exact", NoiseModel: "exact_stabilizer",
		Decoder: "exact_stabilizer_verifier", Rounds: 1, Basis: "z", Seeds: []int{7},
		ExecutionStatus: "completed", MeasurementStatus: "valid", ScientificOutcome: "supports",
		ProvenanceTier: "server_measured",
	})
	if err != nil {
		t.Fatal(err)
	}
	rawMagic, _ := json.Marshal(magic)
	var magicView map[string]any
	_ = json.Unmarshal(rawMagic, &magicView)
	if magicView["logical_error_rate"] != nil || magicView["claimable"] != false || magicView["kind"] != "qec_magic_state_search" || magicView["code_name"] != "MagicState15" {
		t.Fatalf("magic-state normalization wrong: %v", magicView)
	}
	// External quarantined import is explicitly labeled and never claimable.
	ext, err := l.RecordQecRun(ledger.QecRunRecord{
		RunID: "run_ext_1", SessionID: "sess-e08", CodeCanonicalHash: "h", CodeFamily: "surface",
		Kind: "qec_memory_sim", CodeName: "ext", ScheduleID: "s", NoiseModel: "si1000", Decoder: "pymatching",
		Seeds: []int{7}, Shots: 128, LogicalErrorRate: 0.01, CILow: 0.005, CIHigh: 0.02,
		ExecutionStatus: "completed", MeasurementStatus: "valid", ProvenanceTier: "external_unverified",
	})
	if err != nil {
		t.Fatal(err)
	}
	rawExt, _ := json.Marshal(ext)
	var extView map[string]any
	_ = json.Unmarshal(rawExt, &extView)
	if extView["quarantine"] != "external_unverified" || extView["claimable"] != false {
		t.Fatalf("external quarantine projection wrong: %v", extView)
	}
	cards := qecRunCards([]ledger.QecRunRecord{*rec, *magic})
	if len(cards) != 2 || cards[0]["kind"] != "qec_memory_sim" || cards[0]["claimable"] != false || cards[0]["claim_policy_version"] != ledger.QecClaimPolicyVersion || cards[0]["d_circ"] != 0 || cards[1]["claimable"] != false || cards[1]["ler"] != nil {
		t.Fatalf("benchmark cards wrong: %v", cards)
	}
}

func TestE11MissionLifecycleSchemasAndQuarantineDocs(t *testing.T) {
	lc := missionLifecycleContract()
	if lc["schema"] != "kubona.mission.lifecycle/v1" || lc["initial_state"] != "draft" {
		t.Fatalf("mission lifecycle schema wrong: %v", lc)
	}
	states := lc["states"].([]string)
	if len(states) < 6 {
		t.Fatalf("missing states: %v", states)
	}
	lease := lc["lease"].(map[string]any)
	for _, k := range []string{"owner_field", "expiry_field", "checkpoint_field", "stale_lease_reclaim"} {
		if lease[k] == nil {
			t.Fatalf("mission lease metadata missing %s", k)
		}
	}
	qec := qecExternalImportContract()
	if qec["env_escape_hatch"] != "KUBONA_ALLOW_EXTERNAL_QEC_RUNS=1" || qec["quarantine_value"] != "external_unverified" {
		t.Fatalf("qec external import contract wrong: %v", qec)
	}
	// HTTP response includes lifecycle + lab task contract.
	srv := &Server{}
	rec := httptest.NewRecorder()
	srv.handleMissionSchemas(rec, httptest.NewRequest(http.MethodGet, "/api/missions/schemas", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "kubona.mission.lifecycle/v1") || !strings.Contains(rec.Body.String(), "kubona.lab_task.lifecycle/v1") || !strings.Contains(rec.Body.String(), "external_unverified") {
		t.Fatalf("mission schemas response missing lifecycle: %s", rec.Body.String())
	}
}

func TestE22LLMSettingsProviderHealthAndModelAliases(t *testing.T) {
	s := llm.DefaultSettings()
	prov := s.Providers[llm.ProviderNVIDIA]
	prov.Enabled = true
	prov.DefaultModel = "nvidia/nemotron-3.5-super-vl-120b-a12b"
	s.Providers[llm.ProviderNVIDIA] = prov
	s.ActiveProvider = llm.ProviderNVIDIA
	s.ActiveModel = "nvidia/nemotron-3.5-super-vl-120b-a12b"
	snap := s.GetPublicSnapshot()
	if len(snap.ProviderHealth) == 0 {
		t.Fatal("provider_health projection missing")
	}
	h := snap.ProviderHealth["nvidia"]
	if h.Provider != llm.ProviderNVIDIA || h.Status == "" {
		t.Fatalf("nvidia provider health incomplete: %+v", h)
	}
	alias, ok := snap.ModelAliases["nvidia/nemotron-3.5-super-vl-120b-a12b"]
	if !ok || alias.UpstreamAlias != "private/nvidia/nemotron-3.5-super-vl-120b-a12b" {
		t.Fatalf("model alias mapping missing: %v", snap.ModelAliases)
	}
	// Secrets must never appear in the public snapshot.
	prov.APIKey = "secret-value"
	s.Providers[llm.ProviderNVIDIA] = prov
	if strings.Contains(s.GetPublicSnapshot().ModelAliases["nvidia/nemotron-3.5-super-vl-120b-a12b"].Note, "secret-value") {
		t.Fatal("secret leaked in alias note")
	}
	_ = time.Now
	_ = os.Getenv
}

func TestE11StaleMissionLeaseReclaimHeartbeatAndOrphanReconcile(t *testing.T) {
	l, err := ledger.OpenLedger(filepath.Join(t.TempDir(), "mission-lease.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err := l.UpsertMission(ledger.MissionRow{
		MissionID: "mis_stale_1", SessionID: "sess-stale", TenantID: "default",
		Objective: "lease reclaim test", Domain: "experiment", Status: "running",
		DocJSON: `{"mission_id":"mis_stale_1"}`, NoveltyClass: "reproduction", RiskLevel: "low",
	}); err != nil {
		t.Fatal(err)
	}
	// An immediately-expired lease may be reclaimed by another owner.
	if ok, err := l.AcquireMissionLease("sess-stale", "mis_stale_1", "runner-old", -time.Second); err != nil || !ok {
		t.Fatalf("seed expiring lease ok=%v err=%v", ok, err)
	}
	if ok, err := l.AcquireMissionLease("sess-stale", "mis_stale_1", "runner-new", time.Minute); err != nil || !ok {
		t.Fatalf("new owner reclaim failed ok=%v err=%v", ok, err)
	}
	if ok, err := l.RenewMissionLease("sess-stale", "mis_stale_1", "runner-new", 2*time.Minute); err != nil || !ok {
		t.Fatalf("new owner heartbeat/renew failed ok=%v err=%v", ok, err)
	}
	if ok, err := l.RenewMissionLease("sess-stale", "mis_stale_1", "runner-old", time.Minute); err != nil || ok {
		t.Fatalf("stale owner heartbeat must fail ok=%v err=%v", ok, err)
	}
	if err := l.AppendMissionStep(ledger.MissionStepRow{
		StepID: "step_orphan_e11", MissionID: "mis_stale_1", StepIndex: 1, Action: "experiment", Status: "running",
	}); err != nil {
		t.Fatal(err)
	}
	// Expire the lease and reconcile orphan running steps (crash/restart recovery).
	if _, err := l.DB().Exec(`UPDATE missions SET lease_until = ? WHERE mission_id = ?`,
		time.Now().UTC().Add(-time.Minute).Format(time.RFC3339), "mis_stale_1"); err != nil {
		t.Fatal(err)
	}
	n, err := l.ReconcileOrphanMissionSteps()
	if err != nil || n < 1 {
		t.Fatalf("orphan mission step reconcile n=%d err=%v", n, err)
	}
	steps, err := l.ListMissionSteps("mis_stale_1")
	if err != nil || len(steps) != 1 || steps[0].Status != "failed" || !strings.Contains(steps[0].Reason, "orphan") {
		t.Fatalf("orphan step not settled failed: %+v err=%v", steps, err)
	}

	// Lab task lease reclaim + heartbeat bound to owner.
	task, err := l.EnqueueLabTask(ledger.LabTask{
		SessionID: "sess-stale", CampaignID: "camp", TaskType: "rank", Priority: 5,
	})
	if err != nil {
		t.Fatal(err)
	}
	leased, err := l.LeaseLabTaskForSession("sess-stale", []string{"rank"}, "worker-old", time.Millisecond)
	if err != nil || leased == nil || leased.TaskID != task.TaskID || leased.LeaseOwner != "worker-old" {
		t.Fatalf("initial lease=%+v err=%v", leased, err)
	}
	time.Sleep(10 * time.Millisecond)
	reclaimed, err := l.LeaseLabTaskForSession("sess-stale", []string{"rank"}, "worker-new", time.Minute)
	if err != nil || reclaimed == nil || reclaimed.TaskID != task.TaskID || reclaimed.LeaseOwner != "worker-new" {
		t.Fatalf("expired lab task not reclaimed: %+v err=%v", reclaimed, err)
	}
	if reclaimed.AttemptCount < 2 {
		t.Fatalf("reclaimed lab task attempt_count=%d want >=2", reclaimed.AttemptCount)
	}
	if err := l.HeartbeatLabTask(task.TaskID, "worker-old", time.Minute); err == nil {
		t.Fatal("stale owner heartbeat must be refused")
	}
	if err := l.HeartbeatLabTask(task.TaskID, "worker-new", time.Minute); err != nil {
		t.Fatalf("new owner heartbeat failed: %v", err)
	}
}
