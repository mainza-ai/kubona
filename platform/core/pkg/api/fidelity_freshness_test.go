package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func getFidelity(t *testing.T, h http.Handler, path string) map[string]any {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("%s status=%d body=%s", path, w.Code, w.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("%s body not JSON: %v", path, err)
	}
	return out
}

func TestFidelityResolvesBackendAliasesAndReportsCalibrationFreshness(t *testing.T) {
	srv, cleanup := setupTestServer(t)
	defer cleanup()
	h := srv.Handler()

	fid := getFidelity(t, h, "/api/fidelity?device=ibm_fez&depth=6&two_qubit_gates=2")
	if fid["requested_device"] != "ibm_fez" || fid["resolved_device"] != "ibm_heron" {
		t.Fatalf("backend alias resolution missing: %v", fid)
	}
	fresh, ok := fid["calibration_fresh"].(bool)
	if !ok {
		t.Fatalf("calibration_fresh must be boolean: %v", fid)
	}
	if fid["admission_ready"] != (fresh && fid["decision"] == "ADMIT") {
		t.Fatalf("admission_ready inconsistent with freshness/decision: %v", fid)
	}
	if !fresh {
		if fid["decision"] != "REFUSE" {
			t.Fatalf("stale calibration must refuse: %v", fid)
		}
		if !strings.Contains(strings.ToLower(fid["reason"].(string)), "stale") {
			t.Fatalf("stale reason missing: %v", fid["reason"])
		}
		if fid["recommended_action"] == "Proceed to spend authorization" {
			t.Fatalf("stale calibration must not recommend spending: %v", fid)
		}
		if fid["calibration_age_hours"] == nil || fid["calibration_max_age_hours"] == nil {
			t.Fatalf("calibration age/max missing: %v", fid)
		}
	}

	// Concrete physical backend name resolves identically.
	king := getFidelity(t, h, "/api/fidelity?device=ibm_kingston")
	if king["resolved_device"] != "ibm_heron" || king["calibration_fresh"] != fid["calibration_fresh"] {
		t.Fatalf("kingston must resolve to same profile: %v", king)
	}

	// Simulators are not calibration-stale and may admit.
	sim := getFidelity(t, h, "/api/fidelity?device=local-simulator&depth=2&two_qubit_gates=1")
	if sim["calibration_fresh"] != true || sim["admission_ready"] != true || sim["decision"] != "ADMIT" {
		t.Fatalf("local simulator should be fresh/admit: %v", sim)
	}
	aer := getFidelity(t, h, "/api/fidelity?device=qiskit-aer-simulator&depth=2&two_qubit_gates=1")
	if aer["calibration_fresh"] != true || aer["admission_ready"] != true {
		t.Fatalf("aer simulator should be fresh/admit: %v", aer)
	}

	// Unknown hardware stays fail-closed.
	unknown := getFidelity(t, h, "/api/fidelity?device=made-up-qpu")
	if unknown["decision"] != "REFUSE" || unknown["admission_ready"] != false {
		t.Fatalf("unknown device must refuse: %v", unknown)
	}
}
