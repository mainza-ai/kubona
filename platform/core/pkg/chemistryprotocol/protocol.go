// Package chemistryprotocol detects active-space protocol changes across a
// sweep or campaign and refuses silent mixing.
package chemistryprotocol

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

var chemHashRe = func(h string) bool {
	if len(h) != 64 {
		return false
	}
	for _, c := range h {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// Point is one measured point/result carrying an active-space policy hash.
type Point struct {
	Index             int    `json:"index"`
	ActiveSpacePolicy string `json:"active_space_policy_hash,omitempty"`
}

// ChangedPoint records one point whose policy differs from the baseline.
type ChangedPoint struct {
	Index              int    `json:"index"`
	JobID              string `json:"job_id,omitempty"`
	ExpectedPolicyHash string `json:"expected_policy_hash"`
	ObservedPolicyHash string `json:"observed_policy_hash"`
}

// Approval is an explicit recorded approval to change the active-space policy.
type Approval struct {
	Approved   bool     `json:"approved"`
	ApprovedBy string   `json:"approved_by,omitempty"`
	Rationale  string   `json:"rationale,omitempty"`
	PolicyHash []string `json:"policy_hashes,omitempty"`
}

// Diff is the explicit protocol difference report.
type Diff struct {
	RequiresApproval   bool           `json:"requires_approval"`
	BaselinePolicyHash string         `json:"baseline_policy_hash"`
	ObservedPolicyHash []string       `json:"observed_policy_hashes"`
	ChangedPoints      []ChangedPoint `json:"changed_points"`
	ApprovalValid      bool           `json:"approval_valid"`
	ApprovalNote       string         `json:"approval_note"`
}

// Report is the consistency verdict.
type Report struct {
	OK                 bool     `json:"ok"`
	Consistent         bool     `json:"consistent"`
	Allowed            bool     `json:"allowed"`
	ErrorCode          string   `json:"error_code,omitempty"`
	Error              string   `json:"error,omitempty"`
	ExpectedPolicyHash string   `json:"expected_policy_hash,omitempty"`
	PolicyHashes       []string `json:"policy_hashes"`
	ProtocolDiff       *Diff    `json:"protocol_diff,omitempty"`
}

// Check applies the same rules as kubona.chemistry.consistency.
func Check(points []Point, expected string, approval *Approval) Report {
	if len(points) == 0 {
		return Report{OK: false, ErrorCode: "invalid_problem", Error: "consistency check requires at least one point", PolicyHashes: []string{}}
	}
	hashes := make([]string, len(points))
	for i, p := range points {
		hashes[i] = strings.ToLower(strings.TrimSpace(p.ActiveSpacePolicy))
		if !chemHashRe(hashes[i]) {
			return Report{OK: false, ErrorCode: "active_space_policy_missing",
				Error:        fmt.Sprintf("point %d is missing a valid 64-hex active_space_policy_hash", p.Index),
				PolicyHashes: hashes}
		}
	}
	uniqueSet := map[string]bool{}
	for _, h := range hashes {
		uniqueSet[h] = true
	}
	unique := make([]string, 0, len(uniqueSet))
	for h := range uniqueSet {
		unique = append(unique, h)
	}
	sort.Strings(unique)
	baseline := expected
	if baseline == "" {
		baseline = hashes[0]
	}
	if expected != "" && len(unique) == 1 && unique[0] != expected {
		changed := []ChangedPoint{}
		for i, h := range hashes {
			if h != expected {
				changed = append(changed, ChangedPoint{Index: points[i].Index, ExpectedPolicyHash: expected, ObservedPolicyHash: h})
			}
		}
		return Report{OK: false, Consistent: false, Allowed: false, ErrorCode: "protocol_diff_unapproved",
			Error:              "active-space policy hash differs from the expected protocol and no approval was recorded",
			ExpectedPolicyHash: expected, PolicyHashes: hashes,
			ProtocolDiff: &Diff{RequiresApproval: true, BaselinePolicyHash: expected,
				ObservedPolicyHash: unique, ChangedPoints: changed}}
	}
	var changed []ChangedPoint
	for i, h := range hashes {
		if h != baseline {
			changed = append(changed, ChangedPoint{Index: points[i].Index, ExpectedPolicyHash: baseline, ObservedPolicyHash: h})
		}
	}
	if len(unique) == 1 {
		return Report{OK: true, Consistent: true, Allowed: true, ExpectedPolicyHash: baseline, PolicyHashes: hashes}
	}
	valid := false
	note := "no approval recorded"
	if approval != nil {
		if !approval.Approved {
			note = "approval record is not approved=true"
		} else {
			approved := append([]string(nil), approval.PolicyHash...)
			for i := range approved {
				approved[i] = strings.ToLower(strings.TrimSpace(approved[i]))
			}
			sort.Strings(approved)
			match := len(approved) == len(unique)
			if match {
				for i := range unique {
					if approved[i] != unique[i] {
						match = false
						break
					}
				}
			}
			if !match {
				note = "approval policy_hashes do not match the observed change"
			} else if strings.TrimSpace(approval.ApprovedBy) == "" || strings.TrimSpace(approval.Rationale) == "" {
				note = "approval requires approved_by and rationale"
			} else {
				valid = true
				note = "recorded approval matches the observed policy change"
			}
		}
	}
	diff := &Diff{
		RequiresApproval: true, BaselinePolicyHash: baseline, ObservedPolicyHash: unique,
		ChangedPoints: changed, ApprovalValid: valid, ApprovalNote: note,
	}
	if valid {
		return Report{OK: true, Consistent: false, Allowed: true, ExpectedPolicyHash: baseline,
			PolicyHashes: hashes, ProtocolDiff: diff}
	}
	return Report{OK: false, Consistent: false, Allowed: false, ErrorCode: "protocol_diff_unapproved",
		Error:              "active-space policy changes across points require a matching recorded approval",
		ExpectedPolicyHash: baseline, PolicyHashes: hashes, ProtocolDiff: diff}
}

// FromResults extracts policy hashes from decoded result maps (top-level or provenance).
func FromResults(results []map[string]any) []Point {
	points := make([]Point, 0, len(results))
	for i, res := range results {
		h, _ := res["active_space_policy_hash"].(string)
		if h == "" {
			if prov, ok := res["provenance"].(map[string]any); ok {
				h, _ = prov["active_space_policy_hash"].(string)
			}
		}
		points = append(points, Point{Index: i, ActiveSpacePolicy: h})
	}
	return points
}

// CheckJSONResults is a convenience wrapper over raw JSON object payloads.
func CheckJSONResults(raw []json.RawMessage, expected string, approval *Approval) Report {
	decoded := make([]map[string]any, 0, len(raw))
	for _, r := range raw {
		var m map[string]any
		if json.Unmarshal(r, &m) != nil {
			return Report{OK: false, ErrorCode: "invalid_problem", Error: "result point is not a JSON object", PolicyHashes: []string{}}
		}
		decoded = append(decoded, m)
	}
	return Check(FromResults(decoded), expected, approval)
}
