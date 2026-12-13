package api

// C-14: production wiring for the P6/P7 review and replay libraries.
// paperena / venue-readiness / rebuttal are real manuscript routes, the
// publication gate applies the non-compensatory Paperena rule, and a
// verify-bundle route runs the zero-LLM offline verifier over stored artifacts.

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/mainza-ai/kubona/core/pkg/discovery"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/safety"
	"github.com/mainza-ai/kubona/core/pkg/verify"
)

// manuscriptPaperena derives the non-compensatory axes from ledger evidence.
// Validity is never caller-supplied: a manuscript without a clean verification
// report has zero validity, so a high value score cannot buy a deposit.
func (s *Server) manuscriptPaperena(sessionID string, ms *ledger.Manuscript, valueOverride float64) verify.PaperenaInput {
	in := verify.PaperenaInput{MinValidity: 0.75, MinValueForAccept: 0.65}
	if ms == nil {
		in.ValidityBlockers = []string{"manuscript is missing"}
		return in
	}
	var vrep struct {
		Summary struct {
			Status   string `json:"status"`
			Blocking int    `json:"blocking"`
		} `json:"summary"`
	}
	hasVrep := strings.TrimSpace(ms.VerificationJSON) != "" &&
		json.Unmarshal([]byte(ms.VerificationJSON), &vrep) == nil
	if !hasVrep {
		in.ValidityBlockers = append(in.ValidityBlockers, "no verification-v1 report is bound to the content hash")
	} else if vrep.Summary.Status != "verified" || vrep.Summary.Blocking > 0 {
		in.ValidityBlockers = append(in.ValidityBlockers,
			"verification-v1 is "+vrep.Summary.Status+" with "+paperenaInt(vrep.Summary.Blocking)+" blocker(s)")
	}
	if open, err := s.ledger.CountOpenAnnotations(sessionID, ms.ID); err == nil && open > 0 {
		in.ValidityBlockers = append(in.ValidityBlockers, "open manuscript annotations")
	}
	if len(in.ValidityBlockers) == 0 {
		in.ValidityScore = 1.0
	}
	mean, _ := reviewScores(ms.ReviewJSON)
	value := mean / 5.0
	if valueOverride > 0 && valueOverride <= 1 {
		value = valueOverride
	}
	if value == 0 && strings.EqualFold(reviewRecommendation(ms.ReviewJSON), "ACCEPT") {
		value = 0.7
	}
	in.ValueScore = value
	return in
}

func paperenaInt(v int) string {
	// small dependency-free conversion for the blocker text
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var b [20]byte
	i := len(b)
	for v > 0 {
		i--
		b[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

func (s *Server) handleManuscriptPaperena(w http.ResponseWriter, r *http.Request, sessionID, id string) {
	ms, err := s.ledger.GetManuscript(sessionID, id)
	if err == ledger.ErrManuscriptNotFound || ms == nil {
		WriteAPIError(w, "not_found", "unknown manuscript", nil)
		return
	}
	if err != nil {
		WriteAPIError(w, "internal", "manuscript read failed", nil)
		return
	}
	valueOverride := 0.0
	if r.Method == http.MethodPost {
		var body struct {
			ValueScore float64 `json:"value_score"`
		}
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&body)
		valueOverride = body.ValueScore
	} else if r.Method != http.MethodGet {
		WriteAPIError(w, "method_not_allowed", "paperena supports GET and POST", nil)
		return
	}
	in := s.manuscriptPaperena(sessionID, ms, valueOverride)
	verdict := verify.EvaluatePaperena(in)
	writeJSON(w, http.StatusOK, map[string]any{
		"manuscript_id": ms.ID, "input": in, "verdict": verdict,
	})
}

func (s *Server) handleManuscriptVenueReadiness(w http.ResponseWriter, r *http.Request, sessionID, id string) {
	if r.Method != http.MethodPost && r.Method != http.MethodGet {
		WriteAPIError(w, "method_not_allowed", "venue-readiness supports GET and POST", nil)
		return
	}
	ms, err := s.ledger.GetManuscript(sessionID, id)
	if err == ledger.ErrManuscriptNotFound || ms == nil {
		WriteAPIError(w, "not_found", "unknown manuscript", nil)
		return
	}
	if err != nil {
		WriteAPIError(w, "internal", "manuscript read failed", nil)
		return
	}
	var body struct {
		VenueID   string `json:"venue_id"`
		PageCount int    `json:"page_count"`
	}
	if r.Method == http.MethodPost {
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&body)
	}
	profiles := verify.DefaultVenueProfiles()
	profile, ok := profiles[strings.ToLower(strings.TrimSpace(body.VenueID))]
	if !ok {
		profile = profiles["arxiv"]
	}
	sections := make([]string, 0, len(ms.Sections)+2)
	sections = append(sections, "Abstract") // every manuscript carries an abstract
	for _, sec := range ms.Sections {
		sections = append(sections, sec.Title)
	}
	hasZip := false
	for _, a := range ms.Artifacts {
		if strings.HasSuffix(strings.ToLower(a.Name), ".zip") {
			hasZip = true
		}
	}
	lvl, _ := screenManuscriptDualUse(ms)
	preregs, _ := s.ledger.ListPreregistrations(sessionID, 10)
	ev := parseManuscriptEvidence(ms.EvidenceJSON)
	exploratory := false
	if ev != nil {
		if v, ok := ev["exploratory"].(bool); ok {
			exploratory = v
		}
	}
	paperena := verify.EvaluatePaperena(s.manuscriptPaperena(sessionID, ms, 0))
	report := verify.CheckVenueReadiness(profile, verify.VenueSubmissionCheck{
		PageCount: body.PageCount, SectionsPresent: sections,
		HasArtifactZip: hasZip, DualUsePassed: lvl == "low",
		HasPreregOrExp: len(preregs) > 0 || exploratory,
		Paperena:       paperena,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"manuscript_id": ms.ID, "venue": profile.ID, "report": report,
	})
}

func (s *Server) handleManuscriptRebuttal(w http.ResponseWriter, r *http.Request, sessionID, id string) {
	if r.Method != http.MethodPost {
		WriteAPIError(w, "method_not_allowed", "rebuttal requires POST", nil)
		return
	}
	ms, err := s.ledger.GetManuscript(sessionID, id)
	if err == ledger.ErrManuscriptNotFound || ms == nil {
		WriteAPIError(w, "not_found", "unknown manuscript", nil)
		return
	}
	if err != nil {
		WriteAPIError(w, "internal", "manuscript read failed", nil)
		return
	}
	var body struct {
		Tasks     []discovery.RemediationTask `json:"tasks"`
		Critiques []discovery.ReviewCritique  `json:"critiques"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&body); err != nil {
		WriteAPIError(w, "bad_request", "invalid rebuttal JSON", nil)
		return
	}
	tasks := body.Tasks
	if len(tasks) == 0 && len(body.Critiques) > 0 {
		tasks = discovery.ReviewToTasks(body.Critiques)
	}
	entries := verify.GenerateRebuttalDraft(tasks)
	writeJSON(w, http.StatusOK, map[string]any{
		"manuscript_id": ms.ID, "count": len(entries), "entries": entries,
	})
}

// handleManuscriptVerifyBundle runs the zero-LLM offline verifier over the
// manuscript's stored artifacts and pinned signoff. The bundle directory is a
// server-owned temporary copy, never a caller-supplied path.
func (s *Server) handleManuscriptVerifyBundle(w http.ResponseWriter, r *http.Request, sessionID, id string) {
	if r.Method != http.MethodPost {
		WriteAPIError(w, "method_not_allowed", "verify-bundle requires POST", nil)
		return
	}
	ms, err := s.ledger.GetManuscript(sessionID, id)
	if err == ledger.ErrManuscriptNotFound || ms == nil {
		WriteAPIError(w, "not_found", "unknown manuscript", nil)
		return
	}
	if err != nil {
		WriteAPIError(w, "internal", "manuscript read failed", nil)
		return
	}
	if ms.Signoff == nil {
		WriteAPIError(w, "signoff_required", "verify-bundle requires a signed manuscript", nil)
		return
	}
	dir, derr := os.MkdirTemp("", "kubona-bundle-")
	if derr != nil {
		WriteAPIError(w, "internal", "could not create bundle workspace", nil)
		return
	}
	defer os.RemoveAll(dir)
	files := map[string]string{}
	for _, a := range ms.Artifacts {
		raw, sha, aerr := s.ledger.GetManuscriptArtifact(sessionID, ms.ID, a.Name)
		if aerr != nil {
			WriteAPIError(w, "internal", "artifact read failed: "+a.Name, nil)
			return
		}
		clean := filepath.Base(a.Name)
		if err := os.WriteFile(filepath.Join(dir, clean), raw, 0o600); err != nil {
			WriteAPIError(w, "internal", "artifact write failed", nil)
			return
		}
		files[clean] = sha
	}
	manifest := verify.ReplayArtifactManifest{
		ManuscriptID:        ms.ID,
		ManuscriptSHA256:    ms.ContentHash,
		SignoffPayload:      "kubona:manuscript_signoff:v1:" + sessionID + ":" + ms.ID + ":" + ms.Signoff.ContentHash + ":" + ms.Signoff.Expiry,
		SignoffPubkeyHex:    ms.Signoff.SignerPubKey,
		SignoffSignatureHex: ms.Signoff.Signature,
		Files:               files,
	}
	trusted := []string{ms.Signoff.SignerPubKey}
	if env := strings.TrimSpace(os.Getenv("KUBONA_TRUSTED_PUBKEYS")); env != "" {
		trusted = nil
		for _, k := range strings.Split(env, ",") {
			if t := strings.TrimSpace(k); t != "" {
				trusted = append(trusted, t)
			}
		}
	}
	report := verify.VerifyArtifactBundleOffline(dir, manifest, trusted)
	if err := s.recordManuscriptEvent(sessionID, "manuscript_bundle_verified", map[string]any{
		"manuscript_id": ms.ID, "content_hash": ms.ContentHash, "passed": report.Passed,
	}); err != nil {
		WriteAPIError(w, "internal", "bundle verification event failed", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"manuscript_id": ms.ID, "report": report})
}

var _ = safety.ScoreDualUseDecomposed
