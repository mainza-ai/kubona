package api

// B-10: target selection for the parameterized ansatz harness. The start
// route accepts a named preset or a full spec; both are validated here so the
// switch is testable without running a loop.

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/mainza-ai/kubona/core/pkg/autoresearch"
)

// resolveAutoresearchTarget returns the ansatz harness for a preset name or
// a raw AnsatzTargetSpec. Presets and a spec are mutually exclusive; the
// returned error is user-facing (400).
func resolveAutoresearchTarget(preset string, raw json.RawMessage) (*autoresearch.AnsatzSearchHarness, error) {
	preset = strings.TrimSpace(preset)
	if preset != "" && len(raw) > 0 {
		return nil, fmt.Errorf("target_preset and target_spec are mutually exclusive")
	}
	var spec autoresearch.AnsatzTargetSpec
	if preset != "" {
		switch strings.ToUpper(preset) {
		case "H2":
			spec = autoresearch.H2TargetSpec()
		case "HEH+":
			spec = autoresearch.HeHPlusTargetSpec()
		case "TFIM-4", "TFIM4":
			spec = autoresearch.TFIM4TargetSpec()
		default:
			return nil, fmt.Errorf("unknown target_preset %q: use H2, HeH+ or TFIM-4", preset)
		}
	} else {
		if err := json.Unmarshal(raw, &spec); err != nil {
			return nil, fmt.Errorf("invalid target_spec: %v", err)
		}
	}
	h, err := autoresearch.NewParameterizedAnsatzHarness(spec)
	if err != nil {
		return nil, err
	}
	return h, nil
}
