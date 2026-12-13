package api

import "github.com/mainza-ai/kubona/core/pkg/jobs"

// bridgeErrorCode maps a bridge failure onto the catalogued typed code (D-07):
// a saturated bridge (bridge_busy) and a cancelled run are distinct from a
// plain unavailability. Unknown failures keep the historical default.
func bridgeErrorCode(err error) string {
	if err != nil {
		if code := jobs.BridgeErrorCode(err); code != "" {
			return code
		}
	}
	return "bridge_unavailable"
}
