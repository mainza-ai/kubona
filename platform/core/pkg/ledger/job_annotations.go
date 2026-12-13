package ledger

// E-12: durable annotations on a settled job/result. Status is a closed
// lifecycle so a reviewer can sort "open" from "verified" without prose.

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

type JobAnnotation struct {
	AnnotationID string `json:"annotation_id"`
	SessionID    string `json:"session_id"`
	JobID        string `json:"job_id"`
	Status       string `json:"status"`
	Body         string `json:"body"`
	Author       string `json:"author"`
	CreatedAt    string `json:"created_at"`
	UpdatedAt    string `json:"updated_at"`
}

var jobAnnotationStatuses = map[string]bool{
	"open": true, "addressed": true, "verified": true, "dismissed": true,
}

func validateJobAnnotationStatus(status string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(status))
	if s == "" {
		s = "open"
	}
	if !jobAnnotationStatuses[s] {
		return "", fmt.Errorf("invalid annotation status %q (use open|addressed|verified|dismissed)", status)
	}
	return s, nil
}

func (l *Ledger) CreateJobAnnotation(sessionID, jobID, body, author, status string) (*JobAnnotation, error) {
	sessionID = strings.TrimSpace(sessionID)
	jobID = strings.TrimSpace(jobID)
	body = strings.TrimSpace(body)
	if sessionID == "" || jobID == "" {
		return nil, errors.New("session_id and job_id are required")
	}
	if body == "" {
		return nil, errors.New("annotation body is required")
	}
	if len(body) > 20000 {
		return nil, errors.New("annotation body exceeds 20000 characters")
	}
	st, err := validateJobAnnotationStatus(status)
	if err != nil {
		return nil, err
	}
	raw := make([]byte, 8)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	a := &JobAnnotation{
		AnnotationID: "ann_" + hex.EncodeToString(raw),
		SessionID:    sessionID, JobID: jobID, Status: st, Body: body,
		Author: strings.TrimSpace(author), CreatedAt: now, UpdatedAt: now,
	}
	l.lock.Lock()
	defer l.lock.Unlock()
	_, err = l.db.Exec(`INSERT INTO job_annotations
		(annotation_id, session_id, job_id, status, body, author, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		a.AnnotationID, a.SessionID, a.JobID, a.Status, a.Body, a.Author, a.CreatedAt, a.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return a, nil
}

func (l *Ledger) ListJobAnnotations(sessionID, jobID string) ([]JobAnnotation, error) {
	l.lock.RLock()
	defer l.lock.RUnlock()
	rows, err := l.db.Query(`SELECT annotation_id, session_id, job_id, status, body, author, created_at, updated_at
		FROM job_annotations WHERE session_id = ? AND job_id = ? ORDER BY created_at DESC`, sessionID, jobID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []JobAnnotation{}
	for rows.Next() {
		var a JobAnnotation
		if err := rows.Scan(&a.AnnotationID, &a.SessionID, &a.JobID, &a.Status, &a.Body, &a.Author, &a.CreatedAt, &a.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (l *Ledger) UpdateJobAnnotation(sessionID, jobID, annotationID, body, status string) (*JobAnnotation, error) {
	st := ""
	var err error
	if strings.TrimSpace(status) != "" {
		st, err = validateJobAnnotationStatus(status)
		if err != nil {
			return nil, err
		}
	}
	l.lock.Lock()
	defer l.lock.Unlock()
	var a JobAnnotation
	err = l.db.QueryRow(`SELECT annotation_id, session_id, job_id, status, body, author, created_at, updated_at
		FROM job_annotations WHERE annotation_id = ? AND session_id = ? AND job_id = ?`,
		annotationID, sessionID, jobID).Scan(
		&a.AnnotationID, &a.SessionID, &a.JobID, &a.Status, &a.Body, &a.Author, &a.CreatedAt, &a.UpdatedAt)
	if err != nil {
		if strings.Contains(err.Error(), "no rows") {
			return nil, ErrTaskNotFound
		}
		return nil, err
	}
	if b := strings.TrimSpace(body); b != "" {
		if len(b) > 20000 {
			return nil, errors.New("annotation body exceeds 20000 characters")
		}
		a.Body = b
	}
	if st != "" {
		a.Status = st
	}
	a.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	_, err = l.db.Exec(`UPDATE job_annotations SET body = ?, status = ?, updated_at = ?
		WHERE annotation_id = ? AND session_id = ? AND job_id = ?`,
		a.Body, a.Status, a.UpdatedAt, annotationID, sessionID, jobID)
	if err != nil {
		return nil, err
	}
	return &a, nil
}

func (l *Ledger) DeleteJobAnnotation(sessionID, jobID, annotationID string) error {
	l.lock.Lock()
	defer l.lock.Unlock()
	res, err := l.db.Exec(`DELETE FROM job_annotations WHERE annotation_id = ? AND session_id = ? AND job_id = ?`,
		annotationID, sessionID, jobID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrTaskNotFound
	}
	return nil
}
