package api_test

import (
	"os"
	"testing"
)

// The API test package starts loops and other sandbox-backed rails. Opt into
// the development host fallback for the whole package; production forces it
// off in sandbox.NewSandboxRunnerWithConfig, and a test that needs the
// fail-closed path can clear it with t.Setenv.
func TestMain(m *testing.M) {
	if os.Getenv("KUBONA_ENV") != "production" {
		_ = os.Setenv("KUBONA_ALLOW_HOST_FALLBACK", "1")
	}
	os.Exit(m.Run())
}
