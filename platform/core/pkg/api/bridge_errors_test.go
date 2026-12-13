package api

import (
	"errors"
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
