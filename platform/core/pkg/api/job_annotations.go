package api

// E-12: HTTP surface for durable job/result annotations.

import (
	"net/http"
	"strings"

	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

func jobAnnotationSubpath(id string) (sessionID, jobID, annotationID string, ok bool) {
	idx := strings.Index(id, "/jobs/")
	if idx <= 0 {
		return "", "", "", false
	}
	sessionID = id[:idx]
	if strings.Contains(sessionID, "/") {
		return "", "", "", false
	}
	rest := strings.Trim(id[idx+len("/jobs/"):], "/")
	parts := strings.Split(rest, "/")
	if len(parts) < 2 || parts[1] != "annotations" {
		return "", "", "", false
	}
	jobID = strings.TrimSpace(parts[0])
	if jobID == "" {
		return "", "", "", false
	}
	if len(parts) >= 3 {
		annotationID = strings.TrimSpace(parts[2])
	}
	return sessionID, jobID, annotationID, true
}

func (s *Server) handleJobAnnotationsRoute(w http.ResponseWriter, r *http.Request, sessionID, jobID, annotationID string) {
	if _, ok := s.authorizeKnownSession(w, r, sessionID); !ok {
		return
	}
	job, err := s.jobRunner.GetJob(jobID)
	if err != nil || job == nil || job.SessionID != sessionID {
		WriteAPIError(w, "not_found", "unknown job for this session", nil)
		return
	}

	if annotationID == "" {
		switch r.Method {
		case http.MethodGet:
			items, err := s.ledger.ListJobAnnotations(sessionID, jobID)
			if err != nil {
				WriteAPIError(w, "internal", "failed to read annotations: "+err.Error(), nil)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": true, "session_id": sessionID, "job_id": jobID,
				"annotations": items, "count": len(items),
			})
		case http.MethodPost:
			var req struct {
				Body   string `json:"body"`
				Author string `json:"author"`
				Status string `json:"status"`
			}
			if err := decodeStrict(r, &req); err != nil {
				WriteAPIError(w, "bad_request", "invalid annotation: "+err.Error(), nil)
				return
			}
			item, err := s.ledger.CreateJobAnnotation(sessionID, jobID, req.Body, req.Author, req.Status)
			if err != nil {
				WriteAPIError(w, "bad_request", err.Error(), nil)
				return
			}
			_ = s.ledger.AppendEvent(sessionID, "job_annotation_created", map[string]any{
				"annotation_id": item.AnnotationID, "job_id": jobID, "status": item.Status,
			})
			writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "annotation": item})
		default:
			w.Header().Set("Allow", "GET, POST")
			WriteAPIError(w, "method_not_allowed", "annotations support GET and POST", nil)
		}
		return
	}

	switch r.Method {
	case http.MethodPatch, http.MethodPut:
		var req struct {
			Body   string `json:"body"`
			Status string `json:"status"`
		}
		if err := decodeStrict(r, &req); err != nil {
			WriteAPIError(w, "bad_request", "invalid annotation: "+err.Error(), nil)
			return
		}
		item, err := s.ledger.UpdateJobAnnotation(sessionID, jobID, annotationID, req.Body, req.Status)
		if err != nil {
			if err == ledger.ErrTaskNotFound {
				WriteAPIError(w, "not_found", "unknown annotation", nil)
				return
			}
			WriteAPIError(w, "bad_request", err.Error(), nil)
			return
		}
		_ = s.ledger.AppendEvent(sessionID, "job_annotation_updated", map[string]any{
			"annotation_id": annotationID, "job_id": jobID, "status": item.Status,
		})
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "annotation": item})
	case http.MethodDelete:
		if err := s.ledger.DeleteJobAnnotation(sessionID, jobID, annotationID); err != nil {
			if err == ledger.ErrTaskNotFound {
				WriteAPIError(w, "not_found", "unknown annotation", nil)
				return
			}
			WriteAPIError(w, "internal", "failed to delete annotation: "+err.Error(), nil)
			return
		}
		_ = s.ledger.AppendEvent(sessionID, "job_annotation_deleted", map[string]any{
			"annotation_id": annotationID, "job_id": jobID,
		})
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": true, "annotation_id": annotationID})
	default:
		w.Header().Set("Allow", "PATCH, PUT, DELETE")
		WriteAPIError(w, "method_not_allowed", "annotation supports PATCH, PUT and DELETE", nil)
	}
}
