package api_test

// A-04: prediction evaluation accepted a client-supplied measured_value.
// A completed job was enough to set evidence_verified:true even when the
// value never matched the job's own result. The server now extracts the
// measured quantity through the canonical experiment-result decoder and
// requires the submitted value to match it; without a job the evidence is
// never marked verified.

import (
	"net/http"
	"testing"
)

func TestPredictionEvidenceMustMatchJobResult(t *testing.T) {
	srv, l, cleanup := setupIdemServer(t)
	defer cleanup()
	t.Setenv("KUBONA_API_TOKEN", "op-token")
	h := srv.Handler()
	sid := idemSession(t, h, "prediction evidence")

	code, sealed := leasePost(t, h, "/api/vault/predictions/seal", map[string]any{
		"session_id": sid, "target_system": "H2", "method": "vqe",
		"quantity": "ground_state_energy_ha", "expected_mean": -1.137,
		"expected_std": 0.005, "author": "test",
	})
	if code != http.StatusOK {
		t.Fatalf("seal: %d %v", code, sealed)
	}
	hash, _ := sealed["prediction_hash"].(string)
	if hash == "" {
		t.Fatalf("seal returned no hash: %v", sealed)
	}

	// A completed VQE job whose canonical measured energy is -1.137.
	resultJSON := `{"result_version":"experiment-result-v1","success":true,"kind":"vqe","energy":-1.137,"fci_exact_energy":-1.137}`
	if _, err := l.DB().Exec(
		`INSERT INTO jobs (id, session_id, status, job_type, params_json, result_json, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)`,
		"job-vqe-1", sid, "JOB_STATUS_COMPLETED", "vqe_run", "{}", resultJSON); err != nil {
		t.Fatalf("seed completed job: %v", err)
	}

	eval := func(body map[string]any) (int, map[string]any) {
		return leasePost(t, h, "/api/vault/predictions/evaluate", body)
	}

	// Fabricated value against a real completed job: refused.
	code, out := eval(map[string]any{
		"session_id": sid, "prediction_hash": hash, "measured_value": -99, "job_id": "job-vqe-1",
	})
	if code != http.StatusBadRequest {
		t.Fatalf("fabricated measured_value must 400, got %d %v", code, out)
	}

	// The job's real value: verified.
	code, out = eval(map[string]any{
		"session_id": sid, "prediction_hash": hash, "measured_value": -1.137, "job_id": "job-vqe-1",
	})
	if code != http.StatusOK || out["evidence_verified"] != true {
		t.Fatalf("matching measured_value must verify, got %d %v", code, out)
	}

	// No job: recordable, but never verified evidence.
	code, out = eval(map[string]any{
		"session_id": sid, "prediction_hash": hash, "measured_value": -1.137,
	})
	if code != http.StatusOK || out["evidence_verified"] != false {
		t.Fatalf("job-less evaluation must not claim verified evidence, got %d %v", code, out)
	}
}
