package api

import (
	"net/http"
	"strings"
)

// classifyJobSubmitError maps a jobRunner.SubmitJob refusal onto the canonical
// APIError code and HTTP status instead of collapsing every refusal into 400 (RT-27).
func classifyJobSubmitError(err error) (code string, status int) {
	if err == nil {
		return "internal", http.StatusInternalServerError
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "storage_blocked") || strings.Contains(msg, "disk space"):
		return "storage_blocked", http.StatusServiceUnavailable
	case strings.Contains(msg, "spend limit exceeded") ||
		strings.Contains(msg, "spend ceiling") ||
		strings.Contains(msg, "ceiling exceeded") ||
		strings.Contains(msg, "spend reservation failed") ||
		strings.Contains(msg, "session spend reservation failed") ||
		strings.Contains(msg, "exceeds budget") ||
		strings.Contains(msg, "exceeds remaining"):
		return "ceiling_exceeded", http.StatusForbidden
	case strings.Contains(msg, "mandate") ||
		strings.Contains(msg, "run allowance") ||
		strings.Contains(msg, "jurisdiction") ||
		strings.Contains(msg, "export_reviewed") ||
		strings.Contains(msg, "export class") ||
		strings.Contains(msg, "autonomy") ||
		strings.Contains(msg, "forbidden") ||
		strings.Contains(msg, "unauthorized"):
		return "forbidden", http.StatusForbidden
	case strings.Contains(msg, "rate limit"):
		return "rate_limited", http.StatusTooManyRequests
	case strings.Contains(msg, "unknown session") || strings.Contains(msg, "not found"):
		return "not_found", http.StatusNotFound
	case strings.Contains(msg, "bridge unavailable"):
		return "bridge_unavailable", http.StatusBadGateway
	case strings.Contains(msg, "runner unavailable") || strings.Contains(msg, "sandbox"):
		return "runner_unavailable", http.StatusServiceUnavailable
	default:
		return "bad_request", http.StatusBadRequest
	}
}
