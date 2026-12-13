package api

import (
	"context"
	"testing"
)

func TestAgentToolAllowlistContext(t *testing.T) {
	ctx := withAgentTools(context.Background(), []string{"get_anchor", "list_jobs"})
	allowed := agentToolsFromContext(ctx)
	if !allowed["get_anchor"] || !allowed["list_jobs"] {
		t.Fatalf("allowlist missing tools: %+v", allowed)
	}
	if allowed["run_experiment"] {
		t.Fatal("run_experiment must not be allowed")
	}
	if agentToolsFromContext(context.Background()) != nil {
		t.Fatal("no agent context must mean unrestricted copilot")
	}
}
