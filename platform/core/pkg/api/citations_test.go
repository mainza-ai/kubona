package api

// B5 pins: citation checking is deterministic and the stream filter never
// tears a citation mark. No model judge is involved.

import (
	"encoding/json"
	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"strings"
	"testing"
)

func observation(id, tool, data string) ToolObservation {
	return ToolObservation{ID: id, Tool: tool, Data: json.RawMessage(data)}
}

func TestCheckCitationsClassifiesClaims(t *testing.T) {
	observations := []ToolObservation{
		observation("o1", "get_job", `{"energy":-1.13727,"shots":1024,"params":{"depth":3}}`),
	}
	reply := strings.Join([]string{
		"The measured energy is -1.13727 Ha [o1].",
		"An uncited figure 0.7414 appears here.",
		"A bad citation 5.5000 [o9].",
		"A wrong citation -2.0 [o1].",
		"Shots 1024 [o1] were used; 2 qubits were active.",
		"```qasm\nOPENQASM 2.0;\nrz(0.785) q[0];\n```",
	}, "\n")
	report := CheckCitations(reply, observations)

	statuses := map[string]string{}
	for _, claim := range report.Claims {
		statuses[claim.Number+"|"+claim.Citation] = claim.Status
	}
	if statuses["-1.13727|o1"] != "verified" {
		t.Fatalf("energy must verify: %+v", report.Claims)
	}
	if statuses["0.7414|"] != "uncited" {
		t.Fatalf("uncited decimal must be flagged: %+v", report.Claims)
	}
	if statuses["5.5000|o9"] != "unknown_observation" {
		t.Fatalf("unknown observation must be flagged: %+v", report.Claims)
	}
	if statuses["-2.0|o1"] != "not_in_observation" {
		t.Fatalf("mismatched number must be flagged: %+v", report.Claims)
	}
	if statuses["1024|o1"] != "verified" {
		t.Fatalf("large counts are checked: %+v", report.Claims)
	}
	// Small prose integers and fenced machine code are not claims.
	for number := range statuses {
		if strings.HasPrefix(number, "2|") || strings.HasPrefix(number, "0.785|") || strings.HasPrefix(number, "2.0|") {
			t.Fatalf("non-claim number was checked: %s", number)
		}
	}
	if report.Verified != 2 || report.Unverified != 3 {
		t.Fatalf("counts: verified=%d unverified=%d (%+v)", report.Verified, report.Unverified, report.Claims)
	}
}

func TestCheckCitationsTolerance(t *testing.T) {
	observations := []ToolObservation{observation("o1", "get_job", `{"bond_distance":0.7414}`)}
	report := CheckCitations("Bond 0.7414001 A [o1].", observations)
	if len(report.Claims) != 1 || report.Claims[0].Status != "verified" {
		t.Fatalf("within-tolerance value must verify: %+v", report.Claims)
	}
	report = CheckCitations("Bond 0.7500 A [o1].", observations)
	if report.Claims[0].Status != "not_in_observation" {
		t.Fatalf("outside-tolerance value must not verify: %+v", report.Claims)
	}
}

func TestCheckCitationsEmptyObservationsAreUnverified(t *testing.T) {
	report := CheckCitations("Energy -1.13727 Ha.", nil)
	if len(report.Claims) != 1 || report.Claims[0].Status != "uncited" || report.Unverified != 1 {
		t.Fatalf("no observations means no verified citation: %+v", report)
	}
}

func TestCheckCitationsHexIDsUnicodeMinusAndTableRow(t *testing.T) {
	observations := []ToolObservation{
		observation("o3", "get_job", `{"energy":-1.1376015,"delta_mha":0.295,"fci_exact_energy":-1.1373060}`),
		observation("o4", "get_job", `{"energy_per_site":-1.7725887}`),
		observation("o7", "get_anchor", `{"fci_exact_energy":-1.1373060}`),
	}
	reply := strings.Join([]string{
		"| Domain | Job ID | Measured | Anchor | Citation |",
		"|---|---|---|---|---|",
		"| H2 VQE | `02ddf299` | −1.1376015 Ha (0.295 mHa) | −1.1373060 Ha [o7] | [o3] |",
		"| DMRG | `98c715ba` | −1.7725887 | — | [o4] |",
		"Jobs `b351a4e5` and `33d3832d` completed cleanly.",
	}, "\n")
	report := CheckCitations(reply, observations)
	if report.Unverified != 0 || report.Verified < 4 {
		t.Fatalf("expected 0 unverified and >=4 verified, got verified=%d unverified=%d claims=%+v",
			report.Verified, report.Unverified, report.Claims)
	}
	// Ensure fabricated number inside the same table still fails verification.
	bad := CheckCitations("| H2 VQE | `02ddf299` | -9.999999 Ha | [o3] |", observations)
	if bad.Unverified == 0 {
		t.Fatalf("fabricated number in table must stay unverified: %+v", bad.Claims)
	}
}

func TestMissionReportSignatureWithHTMLCharsMatchesUnescapedJSON(t *testing.T) {
	_, priv, err := kcrypto.GenerateEd25519Key()
	if err != nil {
		t.Fatalf("ed25519.GenerateKey: %v", err)
	}
	s := &Server{signerPrivKey: priv}
	rep := map[string]any{
		"mission_id": "mis_qec_amp",
		"objective":  "Flagship BB-72 & Rotated Surface <d=5> -> pass",
		"domain":     "qec",
		"steps":      1,
	}
	s.signMissionReport(rep)
	if rep["signed"] != true {
		t.Fatalf("expected signed=true")
	}
	// Verify server-side verification succeeds.
	if err := verifyMissionReportSignature(map[string]any{"report": rep}); err != nil {
		t.Fatalf("server verifyMissionReportSignature failed: %v", err)
	}
	// Confirm canonical signed material does NOT HTML-escape '&' to '\u0026'.
	stripped := map[string]any{
		"domain":     "qec",
		"mission_id": "mis_qec_amp",
		"objective":  "Flagship BB-72 & Rotated Surface <d=5> -> pass",
		"steps":      1,
	}
	raw, err := marshalCanonicalNoHTMLEscape(stripped)
	if err != nil {
		t.Fatalf("marshalCanonicalNoHTMLEscape failed: %v", err)
	}
	if strings.Contains(string(raw), `\u0026`) || strings.Contains(string(raw), `\u003c`) {
		t.Fatalf("canonical mission material must not HTML-escape <>&: %s", string(raw))
	}
}

func TestCitationStreamFilterPreservesTextAndMarks(t *testing.T) {
	text := "Energy -1.13727 [o1], shots 1024 [o12]."
	filter := &CitationStreamFilter{}
	var out strings.Builder
	var emitted []string
	for _, chunk := range []string{"Energy -1.1", "3727 [o", "1], shots 10", "24 [o1", "2]."} {
		part := filter.Push(chunk)
		emitted = append(emitted, part)
		out.WriteString(part)
	}
	out.WriteString(filter.Flush())
	if out.String() != text {
		t.Fatalf("filter must preserve the stream exactly:\n got %q\nwant %q", out.String(), text)
	}
	for _, part := range emitted {
		if incompleteCitation(part[strings.LastIndex(part, "[")+1:]) && strings.Contains(part, "[") {
			// Only a trailing partial mark is held back.
			idx := strings.LastIndex(part, "[")
			if incompleteCitation(part[idx:]) {
				t.Fatalf("emitted chunk tore a citation: %q", part)
			}
		}
	}
}

func TestCitationReportPersistsOnMessage(t *testing.T) {
	srv, l, cleanup := loopTestServer(t, "test_citations_msg.db")
	defer cleanup()
	sess, err := srv.sessionMgr.CreateSession("citations", 10, "")
	if err != nil {
		t.Fatal(err)
	}
	msg, err := srv.sessionMgr.AddMessage(sess.ID, "assistant", "Energy -1.1 [o1]", nil)
	if err != nil {
		t.Fatal(err)
	}
	report, raw := srv.citationReport("Energy -1.1 [o1]", []ToolObservation{
		observation("o1", "get_job", `{"energy":-1.1}`),
	})
	if raw == nil || report.Verified != 1 {
		t.Fatalf("report: %+v %v", report, raw)
	}
	if err := srv.sessionMgr.SetMessageCitations(msg.ID, raw); err != nil {
		t.Fatal(err)
	}
	msgs, err := srv.sessionMgr.GetMessages(sess.ID)
	if err != nil || len(msgs) != 1 || msgs[0].Citations == nil {
		t.Fatalf("citations must reload: %v %+v", err, msgs)
	}
	var decoded CitationReport
	if err := json.Unmarshal(*msgs[0].Citations, &decoded); err != nil || decoded.Verified != 1 {
		t.Fatalf("persisted citations: %v %+v", err, decoded)
	}
	_ = l
}

func TestCheckCitationsScansTableCells(t *testing.T) {
	observations := []ToolObservation{observation("o1", "get_job", `{"energy":-1.13727}`)}
	reply := "| Quantity | Value |\n|---|---|\n| Energy | -1.13727 [o1] |"
	report := CheckCitations(reply, observations)
	found := false
	for _, claim := range report.Claims {
		if claim.Number == "-1.13727" {
			found = true
			if claim.Status != "verified" {
				t.Fatalf("table value must verify: %+v", claim)
			}
		}
	}
	if !found {
		t.Fatalf("table value was not scanned: %+v", report.Claims)
	}
}

func TestCheckCitationsScansMathSource(t *testing.T) {
	observations := []ToolObservation{observation("o1", "get_job", `{"energy":-1.13727}`)}
	report := CheckCitations("Energy $E = -1.13727 [o1]$ Ha.", observations)
	found := false
	for _, claim := range report.Claims {
		if claim.Number == "-1.13727" {
			found = true
			if claim.Status != "verified" {
				t.Fatalf("math source value must verify: %+v", claim)
			}
		}
	}
	if !found {
		t.Fatalf("math source value was not scanned: %+v", report.Claims)
	}
}

func TestCheckCitationsWithSessionEvidenceVerifiesSettledQECAndVQE(t *testing.T) {
	sessionEv := []ToolObservation{
		observation("job:vqe00001", "vqe_run", `{"energy":-1.123315,"fci_exact_energy":-1.13727,"_derived_units":{"delta_mha_abs":13.955}}`),
		observation("qec:qec00001", "qec_run", `{"logical_error_rate":0.15625,"ler_pct":15.625,"ci_low":0.112,"ci_high":0.208,"shots":1024,"p_physical":0.003}`),
	}
	reply := "H2 VQE settled at -1.123315 Ha (delta +13.95 mHa vs FCI -1.13727 Ha). Weight-5 BB LER was 0.15625 (15.63% across 1024 shots at p=0.003). Fabricated number 42.999 must stay unverified."
	report := CheckCitationsWithEvidence(reply, nil, sessionEv)

	statusOf := map[string]CitationClaim{}
	for _, c := range report.Claims {
		statusOf[c.Number] = c
	}
	for _, wantVerified := range []string{"-1.123315", "13.95", "-1.13727", "0.15625", "15.63", "1024", "0.003"} {
		c, ok := statusOf[wantVerified]
		if !ok || c.Status != "verified" || c.Citation == "" {
			t.Fatalf("expected %s verified against session evidence, got %+v (all=%+v)", wantVerified, c, report.Claims)
		}
	}
	if fab := statusOf["42.999"]; fab.Status != "uncited" {
		t.Fatalf("fabricated number 42.999 must remain uncited, got %+v", fab)
	}
	if report.Verified != 7 || report.Unverified != 1 {
		t.Fatalf("expected 7 verified and 1 unverified, got verified=%d unverified=%d (%+v)", report.Verified, report.Unverified, report.Claims)
	}
}

func TestCheckCitationsPrefersRowScopedJobIDOverEarlierSessionRun(t *testing.T) {
	sessionEv := []ToolObservation{
		observation("job:229c5df5", "vqe_run", `{"layers":2,"fom":6.0}`),
		observation("job:33d3832d", "qec_code_eval", `{"n":72,"k":12,"d":6,"fom":6.0}`),
	}
	reply := "| Job | Code | FOM |\n|---|---|---|\n| 33d3832d | BB-72 [[72,12,6]] | 6.0 |"
	report := CheckCitationsWithEvidence(reply, nil, sessionEv)
	for _, c := range report.Claims {
		if c.Number == "6.0" {
			if c.Citation != "job:33d3832d" {
				t.Fatalf("expected 6.0 on row 33d3832d to attribute to job:33d3832d, got %+v", c)
			}
			return
		}
	}
	t.Fatalf("expected claim for 6.0 in %+v", report.Claims)
}
