package api

// B-10: target preset/spec resolution for the ansatz harness.

import (
	"encoding/json"
	"testing"
)

func TestResolveAutoresearchTarget(t *testing.T) {
	for preset, want := range map[string]float64{
		"H2":     -1.85728,
		"HeH+":   -2.86262,
		"tfim-4": -4.75877,
	} {
		h, err := resolveAutoresearchTarget(preset, nil)
		if err != nil {
			t.Fatalf("preset %q: %v", preset, err)
		}
		if h.Target.TargetFCI != want {
			t.Fatalf("preset %q TargetFCI = %v, want %v", preset, h.Target.TargetFCI, want)
		}
	}
	if _, err := resolveAutoresearchTarget("nope", nil); err == nil {
		t.Fatal("unknown preset must refuse")
	}
	if _, err := resolveAutoresearchTarget("H2", json.RawMessage(`{}`)); err == nil {
		t.Fatal("preset + spec must refuse")
	}
	if _, err := resolveAutoresearchTarget("", json.RawMessage(`{bad`)); err == nil {
		t.Fatal("malformed spec must refuse")
	}
	h, err := resolveAutoresearchTarget("", json.RawMessage(`{"name":"custom","target_fci":-2.0,"pauli_terms":[{"pauli":"ZZ","coeff":-1.0}]}`))
	if err != nil || h.Target.Name != "custom" {
		t.Fatalf("valid spec: %v %+v", err, h)
	}
}
