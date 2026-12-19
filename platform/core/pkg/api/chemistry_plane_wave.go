package api

// Bounded plane-wave Kohn-Sham DFT band-structure route. Bearer-gated local
// compute; no QPU spend. The body is the validated plane-wave spec (cell,
// atoms, k-point mesh, cutoff, local pseudopotential, electron count).

import (
	"net/http"
	"time"
)

func (s *Server) handleChemistryPlaneWaveDFT(w http.ResponseWriter, r *http.Request) {
	body, ok := decodeChemistryBody(w, r)
	if !ok {
		return
	}
	if len(body) == 0 {
		WriteAPIError(w, "bad_request", "plane-wave DFT request body must be non-empty", nil)
		return
	}
	spec := make(map[string]any, len(body)+1)
	for k, v := range body {
		spec[k] = v
	}
	spec["kind"] = "chemistry_plane_wave_dft"
	out, ok := s.chemistryInternalCall(w, r, spec, 120*time.Second)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, out)
}
