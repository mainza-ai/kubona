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

func (s *Server) handleChemistryQSE(w http.ResponseWriter, r *http.Request) {
	s.chemistryOp(w, r, "chemistry_qse", []string{"system", "method"})
}

func (s *Server) handleChemistryEmbedding(w http.ResponseWriter, r *http.Request) {
	s.chemistryOp(w, r, "chemistry_embedding", []string{"system", "method", "fragment_atoms"})
}

func (s *Server) handleChemistryVibrational(w http.ResponseWriter, r *http.Request) {
	s.chemistryOp(w, r, "chemistry_vibrational", []string{"system", "method"})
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
