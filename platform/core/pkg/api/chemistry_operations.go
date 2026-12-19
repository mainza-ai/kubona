package api

// Chemistry compute operation routes (bearer-gated). Each forwards to a closed
// bridge internal kind; no public experiment-kind surface and no QPU spend.

import (
	"net/http"
	"time"
)

func (s *Server) chemistryOp(w http.ResponseWriter, r *http.Request, internalKind string, require []string) {
	body, ok := decodeChemistryBody(w, r)
	if !ok {
		return
	}
	spec := map[string]any{"kind": internalKind}
	if internalKind == "chemistry_harness" {
		plan, okPlan := body["plan"].(map[string]any)
		if !okPlan {
			WriteAPIError(w, "bad_request", "harness request requires plan object", nil)
			return
		}
		spec["plan"] = plan
		for _, key := range []string{"goal_text", "expected_plan_hash"} {
			if v, present := body[key]; present && v != nil {
				spec[key] = v
			}
		}
	} else {
		for k, v := range body {
			if k == "kind" {
				continue
			}
			spec[k] = v
		}
	}
	for _, key := range require {
		if _, present := body[key]; !present {
			WriteAPIError(w, "bad_request", internalKind+" request requires "+key, nil)
			return
		}
	}
	out, ok := s.chemistryInternalCall(w, r, spec, 120*time.Second)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleChemistryQPE(w http.ResponseWriter, r *http.Request) {
	s.chemistryOp(w, r, "chemistry_qpe", []string{"system", "method"})
}

func (s *Server) handleChemistryQSE(w http.ResponseWriter, r *http.Request) {
	s.chemistryOp(w, r, "chemistry_qse", []string{"system", "method"})
}

func (s *Server) handleChemistryEmbedding(w http.ResponseWriter, r *http.Request) {
	body, ok := decodeChemistryBody(w, r)
	if !ok {
		return
	}
	for _, key := range []string{"system", "method"} {
		if _, present := body[key]; !present {
			WriteAPIError(w, "bad_request", "chemistry_embedding request requires "+key, nil)
			return
		}
	}
	if _, hasAtoms := body["fragment_atoms"]; !hasAtoms {
		if _, hasGroups := body["fragment_groups"]; !hasGroups {
			if _, hasFragments := body["fragments"]; !hasFragments {
				WriteAPIError(w, "bad_request", "chemistry_embedding request requires fragment_atoms or fragment_groups", nil)
				return
			}
		}
	}
	spec := map[string]any{"kind": "chemistry_embedding"}
	for k, v := range body {
		if k == "kind" {
			continue
		}
		spec[k] = v
	}
	out, ok := s.chemistryInternalCall(w, r, spec, 120*time.Second)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleChemistryVibrational(w http.ResponseWriter, r *http.Request) {
	s.chemistryOp(w, r, "chemistry_vibrational", []string{"system", "method"})
}

func (s *Server) handleChemistryAIMD(w http.ResponseWriter, r *http.Request) {
	s.chemistryOp(w, r, "chemistry_aimd", []string{"system", "method"})
}

func (s *Server) handleChemistryNMR(w http.ResponseWriter, r *http.Request) {
	s.chemistryOp(w, r, "chemistry_nmr", []string{"system", "method"})
}

func (s *Server) handleChemistryPBCDFT(w http.ResponseWriter, r *http.Request) {
	s.chemistryOp(w, r, "chemistry_pbc_dft", []string{"system", "method"})
}

func (s *Server) handleChemistryChemBio(w http.ResponseWriter, r *http.Request) {
	s.chemistryOp(w, r, "chemistry_chem_bio", []string{"structure", "ligand_smiles"})
}

func (s *Server) handleChemistryMLIPScreen(w http.ResponseWriter, r *http.Request) {
	s.chemistryOp(w, r, "chemistry_mlip_screen", []string{"train_graphs", "train_energies"})
}

func (s *Server) handleChemistryHarness(w http.ResponseWriter, r *http.Request) {
	s.chemistryOp(w, r, "chemistry_harness", nil)
}

func (s *Server) handleChemistryQEC(w http.ResponseWriter, r *http.Request) {
	s.chemistryOp(w, r, "chemistry_qec", nil)
}

func (s *Server) handleChemistrySqDrift(w http.ResponseWriter, r *http.Request) {
	s.chemistryOp(w, r, "chemistry_sqdrift", []string{"pauli_coefficients", "n_qubits"})
}

func (s *Server) handleChemistrySKQD(w http.ResponseWriter, r *http.Request) {
	s.chemistryOp(w, r, "chemistry_skqd", []string{"system", "method"})
}

func (s *Server) handleChemistryCircuitAudit(w http.ResponseWriter, r *http.Request) {
	s.chemistryOp(w, r, "chemistry_circuit_audit", []string{"qasm", "pauli_coefficients"})
}

func (s *Server) handleChemistryReplay(w http.ResponseWriter, r *http.Request) {
	body, ok := decodeChemistryBody(w, r)
	if !ok {
		return
	}
	recorded, okRec := body["recorded_result"].(map[string]any)
	if !okRec || len(recorded) == 0 {
		WriteAPIError(w, "bad_request", "replay request requires recorded_result object", nil)
		return
	}
	spec := map[string]any{"kind": "chemistry_replay", "recorded_result": recorded}
	for _, key := range []string{"tolerance"} {
		if v, present := body[key]; present && v != nil {
			spec[key] = v
		}
	}
	out, okOut := s.chemistryInternalCall(w, r, spec, 120*time.Second)
	if !okOut {
		return
	}
	writeJSON(w, http.StatusOK, out)
}
