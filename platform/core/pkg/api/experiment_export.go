package api

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/experimentresult"
)

const maxExperimentExportBytes = 8 * 1024 * 1024

type experimentExportJob struct {
	JobID         string                    `json:"job_id"`
	JobType       string                    `json:"job_type"`
	Status        string                    `json:"status"`
	ResultVersion string                    `json:"result_version,omitempty"`
	ResultSHA256  string                    `json:"result_sha256,omitempty"`
	Receipt       *experimentresult.Receipt `json:"result_receipt,omitempty"`
	Result        json.RawMessage           `json:"result,omitempty"`
}

func experimentExportKind(jobType string) bool {
	switch jobType {
	case "vqe_run", "geometry_optimization", "vqe_repeats", "vqe_pes", "qaoa_run",
		"excited_state", "reaction", "spin_chain", "thermodynamic_limit",
		"lattice_dynamics", "conjecture_run", "hardware_experiment", "hardware_pes",
		"qaoa_hardware", "spin_chain_hardware", "krylov_json", "mitigate_json",
		"qec_code_eval", "qec_distance", "qec_memory_sim", "qec_campaign_a",
		"qec_campaign_b", "qec_magic_state_search", "classical_challenger",
		"chemistry_active_space", "periodic_band_gap", "sqd_offline", "bio_align":
		return true
	default:
		return false
	}
}

// handleExperimentExport serves a portable, signed experiment bundle. The
// envelope signs the canonical JSON payload (campaign + selected jobs and
// their receipts); it never rewrites or re-signs the underlying results.
func (s *Server) handleExperimentExport(w http.ResponseWriter, r *http.Request, sessionID string) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		WriteAPIError(w, "method_not_allowed", "experiment export is GET or POST", nil)
		return
	}
	sess, ok := s.authorizeKnownSession(w, r, sessionID)
	if !ok {
		return
	}
	if sess == nil {
		WriteAPIError(w, "not_found", "unknown session", nil)
		return
	}
	rawState, err := s.ledger.GetCampaignState(sessionID)
	if err != nil {
		WriteAPIError(w, "internal_error", fmt.Sprintf("campaign read failed: %v", err), nil)
		return
	}
	list, err := s.jobRunner.ListJobs(sessionID, 100)
	if err != nil {
		WriteAPIError(w, "internal_error", fmt.Sprintf("job read failed: %v", err), nil)
		return
	}
	exportJobs := make([]experimentExportJob, 0, len(list))
	total := 0
	for _, job := range list {
		if job == nil || !experimentExportKind(job.JobType) || len(job.ResultJSON) == 0 {
			continue
		}
		total += len(job.ResultJSON)
		if total > maxExperimentExportBytes {
			WriteAPIError(w, "payload_too_large",
				fmt.Sprintf("experiment export exceeds %d bytes; refuse a silently truncated bundle", maxExperimentExportBytes), nil)
			return
		}
		var head struct {
			ResultVersion string `json:"result_version"`
		}
		_ = json.Unmarshal(job.ResultJSON, &head)
		hash := kcrypto.HashSHA256(job.ResultJSON)
		exportJobs = append(exportJobs, experimentExportJob{
			JobID: job.ID, JobType: job.JobType, Status: job.Status.String(),
			ResultVersion: head.ResultVersion,
			ResultSHA256:  hex.EncodeToString(hash[:]),
			Receipt:       experimentresult.ReceiptFromJSON(job.ResultJSON),
			Result:        job.ResultJSON,
		})
	}
	payload := map[string]any{
		"export_version": "experiment-export-v1",
		"session_id":     sessionID,
		"exported_at":    time.Now().UTC().Format(time.RFC3339),
		"campaign":       json.RawMessage(rawState),
		"jobs":           exportJobs,
	}
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		WriteAPIError(w, "internal_error", "export payload could not be encoded", nil)
		return
	}
	digest := kcrypto.HashSHA256(payloadBytes)
	var dualEnv *kcrypto.SignatureEnvelope
	envelope := map[string]any{
		"algorithm":      "Ed25519+ML-DSA-65",
		"domain":         "experiment-export-v1",
		"payload_sha256": hex.EncodeToString(digest[:]),
		"signed":         false,
		"signature":      "",
		"signer_pubkey":  "",
		"dual_signed":    false,
		"note":           "no signing key configured; payload SHA-256 is still recorded",
	}
	exportPub, exportPriv, exportConfigured, exportErr := s.currentReviewerSigner()
	if exportErr == nil && len(exportPriv) == kcrypto.Ed25519PrivateKeySize && (exportConfigured || ephemeralAllowed()) {
		sig := kcrypto.Ed25519Sign(exportPriv, payloadBytes)
		pub := exportPub
		envelope["signed"] = true
		envelope["signature"] = hex.EncodeToString(sig)
		envelope["signer_pubkey"] = hex.EncodeToString(pub)
		mlPriv, derr := kcrypto.DeriveMLDSA65FromEd25519Seed(exportPriv.Seed())
		if derr == nil {
			mlPubHex := hex.EncodeToString(mlPriv.PublicKey().Bytes())
			kid := "ed25519:" + hex.EncodeToString(pub)[:16]
			if dsig, serr := kcrypto.SignDual("kubona:experiment-export:v1", payloadBytes, kid, exportPriv, mlPriv); serr == nil {
				dualEnv = dsig
				envelope["dual_signed"] = true
				envelope["kid"] = kid
				envelope["mldsa_pubkey_hex"] = mlPubHex
				envelope["dual_signature"] = dsig
				envelope["note"] = "Ed25519 legacy + dual Ed25519/ML-DSA-65 signed over the exact payload bytes"
			}
		}
	}
	if r.Method == http.MethodPost {
		// Recipient-encrypted export: hybrid X25519+ML-KEM-768 envelope over
		// a wrapper carrying the exact signed payload bytes + dual signature.
		var req struct {
			Recipient kcrypto.RecipientPublic `json:"recipient"`
		}
		bodyLimit := http.MaxBytesReader(w, r.Body, 64*1024)
		if err := json.NewDecoder(bodyLimit).Decode(&req); err != nil {
			WriteAPIError(w, "bad_request", "invalid recipient JSON: "+err.Error(), nil)
			return
		}
		if strings.TrimSpace(req.Recipient.Kid) == "" {
			WriteAPIError(w, "bad_request", "recipient.kid is required", nil)
			return
		}
		if _, _, perr := kcrypto.ParseRecipientPublic(req.Recipient); perr != nil {
			WriteAPIError(w, "bad_request", "invalid recipient public key: "+perr.Error(), nil)
			return
		}
		if dualEnv == nil {
			WriteAPIError(w, "server_misconfigured", "recipient-encrypted export requires a configured dual-signing key", nil)
			return
		}
		outer := map[string]any{
			"export_version": "experiment-export-v2",
			"payload":        json.RawMessage(payloadBytes),
			"payload_sha256": hex.EncodeToString(digest[:]),
			"signature":      dualEnv,
		}
		outerBytes, merr := json.Marshal(outer)
		if merr != nil {
			WriteAPIError(w, "internal", "encrypted export wrapper failed", nil)
			return
		}
		env, eerr := kcrypto.SealEnvelope(outerBytes, map[string]string{
			"purpose": "experiment-export", "session_id": sessionID, "export_version": "experiment-export-v2",
		}, []kcrypto.RecipientPublic{req.Recipient})
		if eerr != nil {
			WriteAPIError(w, "internal", "hybrid envelope seal failed: "+eerr.Error(), nil)
			return
		}
		_ = s.ledger.AppendEvent(sessionID, "experiment_exported", map[string]any{
			"export_version": "experiment-export-v2",
			"jobs":           len(exportJobs),
			"payload_sha256": hex.EncodeToString(digest[:]),
			"signed":         envelope["signed"],
			"dual_signed":    true,
			"encrypted":      true,
			"recipient_kid":  req.Recipient.Kid,
			"envelope_id":    env.ID,
		})
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true, "encrypted": true, "format": "kubona.envelope",
			"session_id": sessionID, "payload_sha256": hex.EncodeToString(digest[:]),
			"envelope": env,
		})
		return
	}
	response := map[string]any{
		"ok": true, "payload": payload, "envelope": envelope,
	}
	_ = s.ledger.AppendEvent(sessionID, "experiment_exported", map[string]any{
		"export_version": "experiment-export-v1",
		"jobs":           len(exportJobs),
		"payload_sha256": envelope["payload_sha256"],
		"signed":         envelope["signed"],
		"dual_signed":    envelope["dual_signed"],
	})
	writeJSON(w, http.StatusOK, response)
}

// experimentExportPath recognizes /api/sessions/{id}/experiment-export.
func experimentExportPath(id string) (string, bool) {
	const suffix = "/experiment-export"
	if strings.HasSuffix(id, suffix) {
		return strings.TrimSuffix(id, suffix), true
	}
	return "", false
}
