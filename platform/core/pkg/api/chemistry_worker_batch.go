package api

// Bounded parallel chemistry worker batch route (bounded local multi-process
// subprocess pool or optional HPC command adapter). Bearer-gated; no spend.

import (
	"math"
	"net/http"
	"strings"
	"time"
)

func (s *Server) handleChemistryWorkerBatch(w http.ResponseWriter, r *http.Request) {
	body, ok := decodeChemistryBody(w, r)
	if !ok {
		return
	}
	requests, okList := body["requests"].([]any)
	if !okList || len(requests) == 0 || len(requests) > 16 {
		WriteAPIError(w, "bad_request", "worker-batch requires a requests list of 1..16 objects", nil)
		return
	}
	for _, item := range requests {
		if _, isObj := item.(map[string]any); !isObj {
			WriteAPIError(w, "bad_request", "worker-batch requests entries must be JSON objects", nil)
			return
		}
	}
	maxWorkers := 2
	if raw, present := body["max_workers"]; present && raw != nil {
		f, okNum := raw.(float64)
		if !okNum || math.IsNaN(f) || f != math.Trunc(f) || f < 1 || f > 8 {
			WriteAPIError(w, "bad_request", "max_workers must be an integer in [1,8]", nil)
			return
		}
		maxWorkers = int(f)
	}
	timeoutS := 30.0
	if raw, present := body["timeout_s"]; present && raw != nil {
		f, okNum := raw.(float64)
		if !okNum || math.IsNaN(f) || math.IsInf(f, 0) || f < 0.001 || f > 600 {
			WriteAPIError(w, "bad_request", "timeout_s must be finite in [0.001,600]", nil)
			return
		}
		timeoutS = f
	}
	workerMode := "local"
	if raw, present := body["worker_mode"]; present && raw != nil {
		ms, okStr := raw.(string)
		if !okStr {
			WriteAPIError(w, "bad_request", "worker_mode must be local or hpc", nil)
			return
		}
		workerMode = strings.ToLower(strings.TrimSpace(ms))
	}
	if workerMode != "local" && workerMode != "hpc" {
		WriteAPIError(w, "bad_request", "worker_mode must be local or hpc", nil)
		return
	}
	distributed := false
	if raw, present := body["distributed_lanczos"]; present && raw != nil {
		b, okBool := raw.(bool)
		if !okBool {
			WriteAPIError(w, "bad_request", "distributed_lanczos must be a boolean", nil)
			return
		}
		distributed = b
	}
	if distributed && len(requests) != 1 {
		WriteAPIError(w, "bad_request", "distributed_lanczos requires exactly one base request", nil)
		return
	}
	spec := map[string]any{
		"kind": "chemistry_worker_batch", "requests": requests,
		"max_workers": maxWorkers, "timeout_s": timeoutS, "worker_mode": workerMode,
	}
	if distributed {
		spec["distributed_lanczos"] = true
	}
	out, ok := s.chemistryInternalCall(w, r, spec, time.Duration(timeoutS+30)*time.Second)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, out)
}
