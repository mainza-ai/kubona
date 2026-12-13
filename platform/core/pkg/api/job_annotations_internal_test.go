package api

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestJobAnnotationsCRUDAndSessionScope(t *testing.T) {
	t.Setenv("KUBONA_API_TOKEN", "op-token")
	srv, l, cleanup := loopTestServer(t, "test_job_annotations.db")
	defer cleanup()
	sess, err := srv.sessionMgr.CreateSession("annotations", 50, "")
	if err != nil {
		t.Fatal(err)
	}
	other, err := srv.sessionMgr.CreateSession("other annotations", 50, "")
	if err != nil {
		t.Fatal(err)
	}
	job, err := srv.jobRunner.SubmitJob(sess.ID, "vqe_run", json.RawMessage(`{"molecule":"H2","max_cost_usd":0.01}`))
	if err != nil {
		t.Fatalf("submit job: %v", err)
	}

	base := "/api/sessions/" + sess.ID + "/jobs/" + job.ID + "/annotations"
	created := p0Do(t, srv, http.MethodPost, base, "op-token", map[string]any{
		"body": "LER 1.2e-3 is above the review threshold", "author": "reviewer", "status": "open",
	})
	if created.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", created.Code, created.Body.String())
	}
	var createResp struct {
		Annotation struct {
			AnnotationID string `json:"annotation_id"`
			Status       string `json:"status"`
		} `json:"annotation"`
	}
	_ = json.Unmarshal(created.Body.Bytes(), &createResp)
	id := createResp.Annotation.AnnotationID
	if id == "" || createResp.Annotation.Status != "open" {
		t.Fatalf("create payload: %s", created.Body.String())
	}

	listed := p0Do(t, srv, http.MethodGet, base, "op-token", nil)
	if listed.Code != http.StatusOK {
		t.Fatalf("list = %d %s", listed.Code, listed.Body.String())
	}
	var listResp struct {
		Annotations []struct {
			AnnotationID string `json:"annotation_id"`
		} `json:"annotations"`
	}
	_ = json.Unmarshal(listed.Body.Bytes(), &listResp)
	if len(listResp.Annotations) != 1 || listResp.Annotations[0].AnnotationID != id {
		t.Fatalf("list payload: %s", listed.Body.String())
	}

	patched := p0Do(t, srv, http.MethodPatch, base+"/"+id, "op-token", map[string]any{"status": "verified"})
	if patched.Code != http.StatusOK {
		t.Fatalf("patch = %d %s", patched.Code, patched.Body.String())
	}
	if !json.Valid(patched.Body.Bytes()) || !containsJSON(patched.Body.String(), `"status":"verified"`) {
		t.Fatalf("patch payload: %s", patched.Body.String())
	}

	// A different session must not read the job's annotations.
	foreign := p0Do(t, srv, http.MethodGet, "/api/sessions/"+other.ID+"/jobs/"+job.ID+"/annotations", "op-token", nil)
	if foreign.Code != http.StatusNotFound {
		t.Fatalf("cross-session annotations = %d, want 404", foreign.Code)
	}

	// Durable: a fresh read from the ledger still sees the row.
	items, err := l.ListJobAnnotations(sess.ID, job.ID)
	if err != nil || len(items) != 1 || items[0].Status != "verified" {
		t.Fatalf("ledger annotations = %+v err=%v", items, err)
	}

	deleted := p0Do(t, srv, http.MethodDelete, base+"/"+id, "op-token", nil)
	if deleted.Code != http.StatusOK {
		t.Fatalf("delete = %d %s", deleted.Code, deleted.Body.String())
	}
	items, _ = l.ListJobAnnotations(sess.ID, job.ID)
	if len(items) != 0 {
		t.Fatalf("annotation not deleted: %+v", items)
	}
}

func containsJSON(body, want string) bool {
	return len(body) > 0 && (len(want) == 0 || jsonContains(body, want))
}

func jsonContains(body, want string) bool {
	return len(body) >= len(want) && (func() bool {
		for i := 0; i+len(want) <= len(body); i++ {
			if body[i:i+len(want)] == want {
				return true
			}
		}
		return false
	})()
}
