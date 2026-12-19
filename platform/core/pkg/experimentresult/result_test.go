package experimentresult

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func TestDecodeAcceptsEverySupportedVariant(t *testing.T) {
	cases := []struct {
		jobType string
		body    map[string]any
	}{
		{"vqe_run", map[string]any{"kind": "vqe", "energy": -1.1, "fci_exact_energy": -1.137}},
		{"geometry_optimization", map[string]any{"kind": "geometry_optimization", "energy": -1.1, "fci_exact_energy": -1.137, "optimized_bond_distance": 0.74}},
		{"vqe_repeats", map[string]any{"kind": "vqe_repeats", "energy": -1.1, "fci_exact_energy": -1.137, "repeats": 3}},
		{"vqe_pes", map[string]any{"kind": "pes", "points": []map[string]any{{"energy": -1.1, "fci_exact_energy": -1.137}}}},
		{"qaoa_run", map[string]any{"kind": "qaoa", "energy": 7.5, "optimal_cut": 10}},
		{"excited_state", map[string]any{"kind": "excited_state", "ground_energy": -1.1, "excited_energy": -0.5, "gap": 0.6}},
		{"reaction", map[string]any{"kind": "reaction", "reaction_energy": 0.2, "reaction_energy_exact": 0.19}},
		{"spin_chain", map[string]any{"kind": "spin_chain", "energy": -3.1, "energy_exact": -3.2}},
		{"spin_chain_hardware", map[string]any{"kind": "spin_chain_hardware", "energy": -3.1, "energy_exact": -3.2, "hardware": true, "hardware_job_id": "vendor-1"}},
		{"hardware_experiment", map[string]any{"kind": "vqe_hardware", "energy": -1.1, "fci_exact_energy": -1.137, "hardware": true, "hardware_job_id": "vendor-vqe"}},
		{"hardware_experiment", map[string]any{"kind": "vqe_hardware_loop", "energy": -1.1, "fci_exact_energy": -1.137, "hardware": true, "hardware_job_ids": []string{"v1"}}},
		{"qaoa_hardware", map[string]any{"kind": "qaoa_hardware", "measured_cut": 7.5, "optimal_cut": 10, "hardware": true, "hardware_job_id": "vendor-qaoa"}},
		{"qaoa_hardware", map[string]any{"kind": "qaoa_hardware_loop", "measured_cut": 7.5, "optimal_cut": 10, "hardware": true, "hardware_job_id": "vendor-qaoa-loop"}},
		{"conjecture_run", map[string]any{"kind": "conjecture", "candidate_count": 1}},
		{"lattice_dynamics", map[string]any{"kind": "lattice_dynamics", "times": []map[string]any{{"t": 0.0, "energy": -4.0}, {"t": 0.5, "energy": -3.0}}}},
		{"thermodynamic_limit", map[string]any{"kind": "thermodynamic_limit", "finite_size": []map[string]any{{"n_sites": 8, "energy": -9.8, "energy_per_site": -1.23}, {"n_sites": 12, "energy": -15.0, "energy_per_site": -1.25}}}},
		{"hardware_pes", map[string]any{"kind": "hardware_pes", "hardware": true, "hardware_job_id": "vendor-pes", "points": []map[string]any{{"energy": -1.0, "fci_exact_energy": -1.0}, {"energy": -1.1, "fci_exact_energy": -1.1}}}},
		{"spin_chain", map[string]any{"kind": "spin_chain", "energy": -3.1, "energy_exact": -3.2, "limitations": "Finite-size exact statevector evolution."}},
		{"bio_align", map[string]any{"kind": "bio_align", "mode": "align", "claimable": false, "measured": false, "hardware": false, "discovery_claim": false, "evidence_class": "computational_structure_alignment", "experimental_validation": "not_assessed", "hits": []map[string]any{{"target_id": "t1", "tm_score": 0.79, "rmsd": 1.98, "aligned_residues": 139}}, "best": map[string]any{"target_id": "t1"}, "limitations": []string{"computational alignment only"}}},
	}
	for _, tc := range cases {
		tc.body["result_version"] = Version
		tc.body["success"] = true
		raw, _ := json.Marshal(tc.body)
		if _, err := Decode(tc.jobType, raw); err != nil {
			t.Fatalf("%s/%s: %v", tc.jobType, tc.body["kind"], err)
		}
	}
}

func TestLimitationsAcceptsStringAndListButRejectsOtherTypes(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
		want []string
	}{
		{"string", `"one limitation"`, []string{"one limitation"}},
		{"list", `["one","two"]`, []string{"one", "two"}},
	} {
		var got Limitations
		if err := json.Unmarshal([]byte(tc.raw), &got); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if len(got) != len(tc.want) {
			t.Fatalf("%s: got %v want %v", tc.name, got, tc.want)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Fatalf("%s: got %v want %v", tc.name, got, tc.want)
			}
		}
	}
	for _, raw := range []string{`{"text":"bad"}`, `12`, `true`} {
		var got Limitations
		if err := json.Unmarshal([]byte(raw), &got); err == nil {
			t.Fatalf("bad limitations %s must be refused", raw)
		}
	}
}

func TestDecodeRejectsTruthViolations(t *testing.T) {
	base := func(extra map[string]any) []byte {
		body := map[string]any{"result_version": Version, "success": true, "kind": "vqe", "energy": -1.1, "fci_exact_energy": -1.137}
		for k, v := range extra {
			body[k] = v
		}
		raw, _ := json.Marshal(body)
		return raw
	}
	cases := []struct {
		name    string
		jobType string
		raw     []byte
		want    string
	}{
		{"missing version", "vqe_run", []byte(`{"success":true,"kind":"vqe","energy":-1,"fci_exact_energy":-1}`), "result_version"},
		{"success false", "vqe_run", base(map[string]any{"success": false}), "success=false"},
		{"kind mismatch", "vqe_run", base(map[string]any{"kind": "spin_chain"}), "does not match"},
		{"missing anchor", "vqe_run", base(map[string]any{"fci_exact_energy": nil}), "fci_exact_energy"},
		{"nan", "vqe_run", []byte(`{"result_version":"experiment-result-v1","success":true,"kind":"vqe","energy":NaN,"fci_exact_energy":-1}`), "not valid JSON"},
		{"hardware no vendor id", "spin_chain_hardware", []byte(`{"result_version":"experiment-result-v1","success":true,"kind":"spin_chain_hardware","energy":-3,"energy_exact":-3.2,"hardware":true}`), "hardware_job_id"},
		{"qaoa hardware loop no vendor id", "qaoa_hardware", []byte(`{"result_version":"experiment-result-v1","success":true,"kind":"qaoa_hardware_loop","measured_cut":7.5,"optimal_cut":10,"hardware":true}`), "hardware_job_id"},
		{"bio_align claimable", "bio_align", []byte(`{"result_version":"experiment-result-v1","success":true,"kind":"bio_align","mode":"align","claimable":true,"measured":false,"hardware":false,"discovery_claim":false,"experimental_validation":"not_assessed","evidence_class":"computational_structure_alignment","hits":[{"tm_score":0.8,"rmsd":1.0,"aligned_residues":10}]}`), "claimable=false"},
		{"bio_align experimental validation", "bio_align", []byte(`{"result_version":"experiment-result-v1","success":true,"kind":"bio_align","mode":"align","claimable":false,"measured":false,"hardware":false,"discovery_claim":false,"experimental_validation":"confirmed","evidence_class":"computational_structure_alignment","hits":[{"tm_score":0.8,"rmsd":1.0,"aligned_residues":10}]}`), "experimental_validation"},
		{"bio_align empty hits", "bio_align", []byte(`{"result_version":"experiment-result-v1","success":true,"kind":"bio_align","mode":"align","claimable":false,"measured":false,"hardware":false,"discovery_claim":false,"experimental_validation":"not_assessed","evidence_class":"computational_structure_alignment","hits":[]}`), "non-empty hits"},
		{"bio_align unsorted", "bio_align", []byte(`{"result_version":"experiment-result-v1","success":true,"kind":"bio_align","mode":"search","claimable":false,"measured":false,"hardware":false,"discovery_claim":false,"experimental_validation":"not_assessed","evidence_class":"computational_structure_alignment","hits":[{"tm_score":0.5,"rmsd":1.0,"aligned_residues":10},{"tm_score":0.9,"rmsd":1.0,"aligned_residues":10}]}`), "sorted"},
		{"bio_align hardware", "bio_align", []byte(`{"result_version":"experiment-result-v1","success":true,"kind":"bio_align","mode":"align","claimable":false,"measured":false,"hardware":true,"discovery_claim":false,"experimental_validation":"not_assessed","evidence_class":"computational_structure_alignment","hits":[{"tm_score":0.8,"rmsd":1.0,"aligned_residues":10}]}`), "hardware=false"},
		{"bio_align measured", "bio_align", []byte(`{"result_version":"experiment-result-v1","success":true,"kind":"bio_align","mode":"align","claimable":false,"measured":true,"hardware":false,"discovery_claim":false,"experimental_validation":"not_assessed","evidence_class":"computational_structure_alignment","hits":[{"tm_score":0.8,"rmsd":1.0,"aligned_residues":10}]}`), "measured=false"},
		{"bio_align discovery claim", "bio_align", []byte(`{"result_version":"experiment-result-v1","success":true,"kind":"bio_align","mode":"align","claimable":false,"measured":false,"hardware":false,"discovery_claim":true,"experimental_validation":"not_assessed","evidence_class":"computational_structure_alignment","hits":[{"tm_score":0.8,"rmsd":1.0,"aligned_residues":10}]}`), "discovery_claim=false"},
		{"bio_align missing measured gate", "bio_align", []byte(`{"result_version":"experiment-result-v1","success":true,"kind":"bio_align","mode":"align","claimable":false,"hardware":false,"discovery_claim":false,"experimental_validation":"not_assessed","evidence_class":"computational_structure_alignment","hits":[{"tm_score":0.8,"rmsd":1.0,"aligned_residues":10}]}`), "measured=false"},
		{"receipt unsigned claim", "vqe_run", base(map[string]any{"result_receipt": map[string]any{"algorithm": "ed25519", "ledger_entry_hash": "h", "result_sha256": "r", "signed": true}}), "without a signature"},
	}
	for _, tc := range cases {
		if _, err := Decode(tc.jobType, tc.raw); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: got %v, want %q", tc.name, err, tc.want)
		}
	}
	// W4-05: active-space CASCI VQE (e.g. N2/CO 10 spatial orbitals) is valid with
	// fci_exact_energy:null when anchor_mode=casci_active_space and active_space_fci_energy is finite.
	casciRaw := base(map[string]any{
		"fci_exact_energy":        nil,
		"anchor_mode":             "casci_active_space",
		"active_space_fci_energy": -107.497933,
	})
	if _, err := Decode("vqe_run", casciRaw); err != nil {
		t.Fatalf("W4-05 CASCI-anchored VQE should decode cleanly, got: %v", err)
	}
}

func TestChemistryProvenanceMarkerValidatedWhenPresent(t *testing.T) {
	valid := map[string]any{
		"result_version": Version, "success": true, "kind": "vqe",
		"energy": -1.1, "fci_exact_energy": -1.137,
		"provenance_schema":           "kubona.chemistry.provenance/v1",
		"problem_schema":              "kubona.chemistry.problem/v1",
		"problem_hash":                "a" + strings.Repeat("0", 63),
		"active_space_policy_hash":    "b" + strings.Repeat("0", 63),
		"environment_hash":            "c" + strings.Repeat("0", 63),
		"artifact_manifest_hash":      "d" + strings.Repeat("0", 63),
		"artifact_manifest":           []map[string]any{{"sha256": "e" + strings.Repeat("0", 63), "kind": "problem", "size_bytes": 12}},
		"units":                       map[string]string{"energy": "hartree", "length": "angstrom"},
		"provenance":                  map[string]any{"provenance_schema": "kubona.chemistry.provenance/v1"},
		"deterministic_result_sha256": "f" + strings.Repeat("0", 63),
	}
	raw, _ := json.Marshal(valid)
	if _, err := Decode("vqe_run", raw); err != nil {
		t.Fatalf("valid chemistry provenance refused: %v", err)
	}
	for name, mutate := range map[string]func(map[string]any){
		"bad problem hash":         func(m map[string]any) { m["problem_hash"] = "short" },
		"missing environment hash": func(m map[string]any) { delete(m, "environment_hash") },
		"missing units":            func(m map[string]any) { delete(m, "units") },
		"empty manifest":           func(m map[string]any) { m["artifact_manifest"] = []map[string]any{} },
		"bad artifact sha": func(m map[string]any) {
			m["artifact_manifest"] = []map[string]any{{"sha256": "xyz", "kind": "problem"}}
		},
		"bad marker": func(m map[string]any) { m["provenance_schema"] = "wrong" },
	} {
		bad := map[string]any{}
		for k, v := range valid {
			bad[k] = v
		}
		mutate(bad)
		b, _ := json.Marshal(bad)
		if _, err := Decode("vqe_run", b); err == nil {
			t.Errorf("%s: expected refusal", name)
		}
	}
}

func TestDecodeAcceptsNewChemistryKindsWithProvenance(t *testing.T) {
	base := func() map[string]any {
		return map[string]any{
			"result_version": Version, "success": true,
			"provenance_schema":        "kubona.chemistry.provenance/v1",
			"problem_schema":           "kubona.chemistry.problem/v1",
			"problem_hash":             "a" + strings.Repeat("0", 63),
			"environment_hash":         "c" + strings.Repeat("0", 63),
			"artifact_manifest_hash":   "d" + strings.Repeat("0", 63),
			"artifact_manifest":        []map[string]any{{"sha256": "e" + strings.Repeat("0", 63), "kind": "problem"}},
			"units":                    map[string]string{"energy": "hartree", "length": "angstrom"},
			"active_space_policy_hash": "b" + strings.Repeat("0", 63),
		}
	}
	cc := base()
	cc["kind"] = "classical_challenger"
	cc["methods"] = []map[string]any{{"method": "rhf", "success": true, "energy_hartree": -1.116}}
	cc["succeeded_methods"] = []string{"rhf"}
	cc["primary_method"] = "rhf"
	cc["primary_energy_hartree"] = -1.116
	cc["primary_energy_kind"] = "mean_field_variational"
	cc["claimed"] = false
	cc["claimable"] = false
	cc["measured"] = false
	cc["hardware"] = false
	raw, _ := json.Marshal(cc)
	if _, err := Decode("classical_challenger", raw); err != nil {
		t.Fatalf("classical_challenger fixture refused: %v", err)
	}
	// Missing provenance/hash must refuse.
	bad := map[string]any{}
	for k, v := range cc {
		bad[k] = v
	}
	delete(bad, "provenance_schema")
	badRaw, _ := json.Marshal(bad)
	if _, err := Decode("classical_challenger", badRaw); err == nil {
		t.Fatal("classical_challenger without provenance must refuse")
	}
	as := base()
	as["kind"] = "chemistry_active_space"
	as["diagnostics"] = map[string]any{"n_orbitals": 2}
	as["candidates"] = []map[string]any{{"candidate_id": "c1", "ncas": 2, "nelecas": 2}}
	as["recommended"] = map[string]any{"candidate_id": "c1"}
	as["suggested_active_space"] = map[string]any{"ncas": 2, "nelecas": 2}
	as["claimable"] = false
	as["measured"] = false
	as["hardware"] = false
	asRaw, _ := json.Marshal(as)
	if _, err := Decode("chemistry_active_space", asRaw); err != nil {
		t.Fatalf("chemistry_active_space fixture refused: %v", err)
	}
	if _, err := Decode("chemistry_active_space", []byte(`{"result_version":"experiment-result-v1","success":true,"kind":"chemistry_active_space","claimable":true,"measured":false,"hardware":false,"diagnostics":{},"candidates":[],"recommended":{}}`)); err == nil {
		t.Fatal("active space without provenance/candidates must refuse")
	}
}

func TestDecodeAcceptsPeriodicBandGapKind(t *testing.T) {
	res := map[string]any{
		"result_version": Version, "success": true, "kind": "periodic_band_gap",
		"provenance_schema":      "kubona.chemistry.provenance/v1",
		"problem_schema":         "kubona.chemistry.problem/v1",
		"problem_hash":           "a" + strings.Repeat("0", 63),
		"environment_hash":       "c" + strings.Repeat("0", 63),
		"artifact_manifest_hash": "d" + strings.Repeat("0", 63),
		"artifact_manifest":      []map[string]any{{"sha256": "e" + strings.Repeat("0", 63), "kind": "problem"}},
		"units":                  map[string]string{"energy": "hartree", "length": "angstrom"},
		"model":                  "hubbard_1d", "sites": 4,
		"interacting_charge_gap_hartree": 0.5,
		"measured":                       false, "hardware": false, "claimable": false,
	}
	raw, _ := json.Marshal(res)
	if _, err := Decode("periodic_band_gap", raw); err != nil {
		t.Fatalf("valid periodic_band_gap fixture refused: %v", err)
	}
	bad := map[string]any{}
	for k, v := range res {
		bad[k] = v
	}
	bad["claimable"] = true
	badRaw, _ := json.Marshal(bad)
	if _, err := Decode("periodic_band_gap", badRaw); err == nil {
		t.Fatal("periodic_band_gap with claimable=true must refuse")
	}
}

func TestDecodeAcceptsSQDOfflineKind(t *testing.T) {
	res := map[string]any{
		"result_version": Version, "success": true, "kind": "sqd_offline",
		"provenance_schema":      "kubona.chemistry.provenance/v1",
		"problem_schema":         "kubona.chemistry.problem/v1",
		"problem_hash":           "a" + strings.Repeat("0", 63),
		"environment_hash":       "c" + strings.Repeat("0", 63),
		"artifact_manifest_hash": "d" + strings.Repeat("0", 63),
		"artifact_manifest":      []map[string]any{{"sha256": "e" + strings.Repeat("0", 63), "kind": "problem"}},
		"units":                  map[string]string{"energy": "hartree", "length": "angstrom"},
		"energy":                 -107.4984, "active_space_fci_energy": -107.49845,
		"anchor_mode": "casci_active_space",
		"measured":    true, "hardware": false, "claimable": true,
	}
	raw, _ := json.Marshal(res)
	if _, err := Decode("sqd_offline", raw); err != nil {
		t.Fatalf("valid sqd_offline fixture refused: %v", err)
	}
	bad := map[string]any{}
	for k, v := range res {
		bad[k] = v
	}
	bad["hardware"] = true
	badRaw, _ := json.Marshal(bad)
	if _, err := Decode("sqd_offline", badRaw); err == nil {
		t.Fatal("sqd_offline with hardware=true must refuse")
	}
}

func TestSchemaKindEnumMatchesDecoder(t *testing.T) {
	schemaPath := filepath.Join("..", "..", "..", "contracts", "experiment-result-v1.schema.json")
	raw, err := os.ReadFile(schemaPath)
	if err != nil {
		t.Fatalf("read schema %s: %v", schemaPath, err)
	}
	var doc struct {
		Properties struct {
			Kind struct {
				Enum []string `json:"enum"`
			} `json:"kind"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse schema: %v", err)
	}
	schemaSet := make(map[string]bool, len(doc.Properties.Kind.Enum))
	for _, k := range doc.Properties.Kind.Enum {
		schemaSet[k] = true
	}
	decoderSet := make(map[string]bool)
	for _, kinds := range ExpectedJobKinds() {
		for _, k := range kinds {
			decoderSet[k] = true
		}
	}
	var missingInSchema, missingInDecoder []string
	for k := range decoderSet {
		if !schemaSet[k] {
			missingInSchema = append(missingInSchema, k)
		}
	}
	for k := range schemaSet {
		if !decoderSet[k] {
			missingInDecoder = append(missingInDecoder, k)
		}
	}
	sort.Strings(missingInSchema)
	sort.Strings(missingInDecoder)
	if len(missingInSchema) > 0 || len(missingInDecoder) > 0 {
		t.Fatalf("experiment-result-v1.schema.json kind enum drift: missingInSchema=%v missingInDecoder=%v", missingInSchema, missingInDecoder)
	}
}

func TestReceiptFromJSONIsOptional(t *testing.T) {
	if got := ReceiptFromJSON([]byte(`{"result_receipt":{"signed":true,"signature":"s","ledger_entry_hash":"h","result_sha256":"r"}}`)); got == nil || !got.Signed {
		t.Fatalf("receipt not extracted: %+v", got)
	}
	if got := ReceiptFromJSON([]byte(`{"success":true}`)); got != nil {
		t.Fatalf("absent receipt must stay absent: %+v", got)
	}
}
