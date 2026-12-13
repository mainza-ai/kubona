package api

import (
	"errors"
	"net/http/httptest"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestBridgeErrorCodeDefaults(t *testing.T) {
	if got := bridgeErrorCode(status.Error(codes.ResourceExhausted, "busy")); got != "bridge_busy" {
		t.Fatalf("busy = %q", got)
	}
	if got := bridgeErrorCode(status.Error(codes.Canceled, "cancel")); got != "cancelled" {
		t.Fatalf("cancelled = %q", got)
	}
	if got := bridgeErrorCode(errors.New("plain")); got != "bridge_unavailable" {
		t.Fatalf("default = %q", got)
	}
	if got := bridgeErrorCode(nil); got != "bridge_unavailable" {
		t.Fatalf("nil default = %q", got)
	}
}

func TestBridgeBusyRenders429WithRetryAfter(t *testing.T) {
	err := status.Error(codes.ResourceExhausted, "bridge compute is saturated (RunExperiment); retry after 2s")
	e, buildErr := NewAPIError(bridgeErrorCode(err), err.Error(), nil)
	if buildErr != nil {
		t.Fatalf("bridge_busy must be catalogued: %v", buildErr)
	}
	w := httptest.NewRecorder()
	e.Write(w)
	if w.Code != 429 {
		t.Fatalf("status = %d, want 429", w.Code)
	}
	if got := w.Header().Get("Retry-After"); got != "2" {
		t.Fatalf("Retry-After = %q, want 2", got)
	}
}
