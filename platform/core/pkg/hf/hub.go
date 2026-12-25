package hf

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"database/sql"

	"github.com/google/uuid"
	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/egress"
	"github.com/mainza-ai/kubona/core/pkg/version"
)

const HFAPIBase = "https://huggingface.co/api"

// HFResolveBase is the file-download origin. It is a variable (not a const)
// so tests can point it at an httptest server; production always uses
// https://huggingface.co.
//
// WORKERS MUST NEVER READ THIS GLOBAL: a test (or operator) that reassigns
// it races any in-flight download worker that reads it lazily (2026-10-29
// CI race: TestHubClientRealDownloadBytes vs a prior test's worker).
// NewHubClient snapshots the current value into the client; StartDownload
// hands that snapshot to the worker, so a later reassignment cannot divert
// an already-spawned download. Tests set the global BEFORE constructing
// the client (existing suites already do).
var HFResolveBase = "https://huggingface.co"

// HFModelQuantization represents an individual model file (e.g. GGUF format)
type HFModelQuantization struct {
	Filename    string `json:"filename"`
	SizeBytes   int64  `json:"size_bytes,omitempty"`
	QuantType   string `json:"quant_type"`
	DownloadURL string `json:"download_url"`
}

// HFModelSummary represents high-level metadata for a Hugging Face model
type HFModelSummary struct {
	ID            string                `json:"id"`
	Author        string                `json:"author"`
	Downloads     int64                 `json:"downloads"`
	Likes         int64                 `json:"likes"`
	PipelineTag   string                `json:"pipeline_tag"`
	Tags          []string              `json:"tags"`
	Quantizations []HFModelQuantization `json:"quantizations"`
	Description   string                `json:"description,omitempty"`
	// Provenance: live Hub metadata vs the offline sovereign catalog.
	// Fallback counts are illustrative and must never read as measured.
	Source    string `json:"source,omitempty"` // "live" | "fallback"
	Estimated bool   `json:"estimated,omitempty"`
}

// HFDownloadTask tracks an asynchronous model weight download
type HFDownloadTask struct {
	TaskID          string  `json:"task_id"`
	RepoID          string  `json:"repo_id"`
	Filename        string  `json:"filename"`
	Status          string  `json:"status"` // pending, downloading, completed, failed, cancelled
	BytesDownloaded int64   `json:"bytes_downloaded"`
	TotalBytes      int64   `json:"total_bytes"`
	ProgressPercent float64 `json:"progress_percent"`
	SpeedMBS        float64 `json:"speed_mb_s"`
	LocalPath       string  `json:"local_path"`
	Error           string  `json:"error,omitempty"`
	SHA256          string  `json:"sha256,omitempty"`
	StartedAt       int64   `json:"started_at"`
	CompletedAt     int64   `json:"completed_at,omitempty"`
	// ExpectedSHA256 pins the publisher/model digest when supplied; a
	// mismatch fails the download and deletes the partial bytes. Empty is
	// allowed for legacy callers, but pinned callers always verify.
	ExpectedSHA256 string `json:"expected_sha256,omitempty"`

	cancelFunc context.CancelFunc `json:"-"`
}

// HubClient provides Hugging Face model search and metadata resolution
type HubClient struct {
	httpClient *http.Client
	storageDir string
	// resolveBase snapshots HFResolveBase at construction: workers use
	// this, never the global (see above).
	resolveBase string
	mu          sync.RWMutex
	tasks       map[string]*HFDownloadTask
	db          *sql.DB
}

// DefaultModelsDir resolves the model storage directory: ~/.kubona/models,
// or /tmp/kubona/models when the home directory is unresolvable. Single
// source (S2's disk guard watches this same path — never a copied literal).
func DefaultModelsDir() string {
	home, err := os.UserHomeDir()
	if err == nil {
		return filepath.Join(home, ".kubona", "models")
	}
	return "/tmp/kubona/models"
}

// NewHubClient initializes a new Hugging Face client with local model storage
func NewHubClient(storageDir string) *HubClient {
	if storageDir == "" {
		storageDir = DefaultModelsDir()
	}
	_ = os.MkdirAll(storageDir, 0755)

	c := &HubClient{
		httpClient:  &http.Client{Timeout: 10 * time.Second},
		storageDir:  storageDir,
		resolveBase: HFResolveBase,
		tasks:       make(map[string]*HFDownloadTask),
	}
	c.scanLocalModels()
	return c
}

// NewHubClientWithDB persists download tasks in SQLite so a restart keeps the
// task id, status, local path and SHA-256. An interrupted transfer is reported
// as such (its .part file is retained) instead of disappearing or claiming
// success.
func NewHubClientWithDB(storageDir string, db *sql.DB) *HubClient {
	c := NewHubClient(storageDir)
	c.db = db
	if db != nil {
		_, _ = db.Exec(`CREATE TABLE IF NOT EXISTS hf_downloads (
			task_id TEXT PRIMARY KEY,
			repo_id TEXT NOT NULL,
			filename TEXT NOT NULL,
			status TEXT NOT NULL,
			data_json TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`)
		c.loadPersistedTasks()
	}
	return c
}

func (c *HubClient) loadPersistedTasks() {
	if c.db == nil {
		return
	}
	rows, err := c.db.Query(`SELECT data_json FROM hf_downloads ORDER BY updated_at ASC`)
	if err != nil {
		return
	}
	defer rows.Close()
	c.mu.Lock()
	defer c.mu.Unlock()
	for rows.Next() {
		var raw string
		if rows.Scan(&raw) != nil {
			continue
		}
		var t HFDownloadTask
		if json.Unmarshal([]byte(raw), &t) != nil || t.TaskID == "" {
			continue
		}
		if t.Status == "downloading" || t.Status == "pending" {
			t.Status = "interrupted"
			t.Error = "daemon restarted before completion; .part retained for a retry"
		}
		c.tasks[t.TaskID] = &t
	}
}

func (c *HubClient) persistTask(task *HFDownloadTask) {
	if c.db == nil || task == nil {
		return
	}
	raw, err := json.Marshal(task)
	if err != nil {
		return
	}
	_, _ = c.db.Exec(`INSERT INTO hf_downloads (task_id, repo_id, filename, status, data_json, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(task_id) DO UPDATE SET status = excluded.status, data_json = excluded.data_json, updated_at = excluded.updated_at`,
		task.TaskID, task.RepoID, task.Filename, task.Status, string(raw), time.Now().UTC().Format(time.RFC3339))
}

// scanLocalModels indexes completed weight files already on disk under storageDir
// so downloaded models persist across daemon restarts.
func (c *HubClient) scanLocalModels() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.scanLocalModelsLocked()
}

func (c *HubClient) scanLocalModelsLocked() {
	if c.storageDir == "" {
		return
	}
	knownPaths := map[string]bool{}
	for _, t := range c.tasks {
		if t.LocalPath != "" {
			knownPaths[filepath.Clean(t.LocalPath)] = true
		}
	}
	_ = filepath.Walk(c.storageDir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() {
			return nil
		}
		name := info.Name()
		if strings.HasSuffix(name, ".part") || strings.HasPrefix(name, ".") {
			return nil
		}
		clean := filepath.Clean(path)
		if knownPaths[clean] {
			return nil
		}
		rel, rerr := filepath.Rel(c.storageDir, clean)
		if rerr != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		dirPart := filepath.ToSlash(filepath.Dir(rel))
		repoID := dirPart
		if repoID == "." {
			repoID = "local"
		}
		sum := kcrypto.HashSHA256([]byte(relSlash))
		taskID := "disk-" + hex.EncodeToString(sum[:4])
		c.tasks[taskID] = &HFDownloadTask{
			TaskID:          taskID,
			RepoID:          repoID,
			Filename:        name,
			Status:          "completed",
			BytesDownloaded: info.Size(),
			TotalBytes:      info.Size(),
			ProgressPercent: 100.0,
			LocalPath:       clean,
			StartedAt:       info.ModTime().Unix(),
			CompletedAt:     info.ModTime().Unix(),
		}
		knownPaths[clean] = true
		return nil
	})
}

func inferQuantType(filename string) string {
	upper := strings.ToUpper(filename)
	if strings.Contains(upper, "MLX") {
		if strings.Contains(upper, "4BIT") {
			return "MLX-4BIT"
		}
		if strings.Contains(upper, "8BIT") {
			return "MLX-8BIT"
		}
		return "MLX"
	}
	commonQuants := []string{
		"Q4_K_M", "Q4_K_S", "Q5_K_M", "Q5_K_S", "Q8_0", "Q6_K", "Q2_K", "Q3_K_M",
		"Q3_K_S", "Q3_K_L", "Q4_0", "Q4_1", "Q5_0", "Q5_1", "FP16", "BF16", "F32",
	}
	for _, q := range commonQuants {
		if strings.Contains(upper, q) {
			return q
		}
	}
	return "GGUF"
}

// Fallback catalog when offline / air-gapped. Downloads/Likes below are
// STATIC ESTIMATES captured at audit time (W2.20), not live Hub counts —
// served only when the live API is unreachable, and labeled as estimates
// wherever they surface (never presented as measured). Live results carry
// real counts from the API.
var fallbackCatalog = []HFModelSummary{
	{
		ID:          "Qwen/Qwen2.5-Coder-32B-Instruct-GGUF",
		Author:      "Qwen",
		Downloads:   1482000,
		Likes:       3412,
		PipelineTag: "text-generation",
		Tags:        []string{"code", "gguf", "qwen", "reasoning"},
		Description: "State-of-the-art open-weights coder LLM optimized for scientific computing and AST synthesis.",
		Quantizations: []HFModelQuantization{
			{Filename: "qwen2.5-coder-32b-instruct-q4_k_m.gguf", SizeBytes: 19800000000, QuantType: "Q4_K_M", DownloadURL: "https://huggingface.co/Qwen/Qwen2.5-Coder-32B-Instruct-GGUF/resolve/main/qwen2.5-coder-32b-instruct-q4_k_m.gguf"},
			{Filename: "qwen2.5-coder-32b-instruct-q8_0.gguf", SizeBytes: 34500000000, QuantType: "Q8_0", DownloadURL: "https://huggingface.co/Qwen/Qwen2.5-Coder-32B-Instruct-GGUF/resolve/main/qwen2.5-coder-32b-instruct-q8_0.gguf"},
		},
	},
	{
		ID:          "Qwen/Qwen2.5-Coder-7B-Instruct-GGUF",
		Author:      "Qwen",
		Downloads:   984000,
		Likes:       1920,
		PipelineTag: "text-generation",
		Tags:        []string{"code", "gguf", "lightweight", "fast"},
		Description: "Fast, low-latency 7B code model ideal for continuous loop mutation generation.",
		Quantizations: []HFModelQuantization{
			{Filename: "qwen2.5-coder-7b-instruct-q4_k_m.gguf", SizeBytes: 4680000000, QuantType: "Q4_K_M", DownloadURL: "https://huggingface.co/Qwen/Qwen2.5-Coder-7B-Instruct-GGUF/resolve/main/qwen2.5-coder-7b-instruct-q4_k_m.gguf"},
		},
	},
	{
		ID:          "meta-llama/Llama-3.3-70B-Instruct-GGUF",
		Author:      "meta-llama",
		Downloads:   2150000,
		Likes:       4890,
		PipelineTag: "text-generation",
		Tags:        []string{"general", "reasoning", "llama-3.3", "gguf"},
		Description: "High-capacity frontier model for polymath theory synthesis and peer review generation.",
		Quantizations: []HFModelQuantization{
			{Filename: "llama-3.3-70b-instruct-q4_k_m.gguf", SizeBytes: 42500000000, QuantType: "Q4_K_M", DownloadURL: "https://huggingface.co/meta-llama/Llama-3.3-70B-Instruct-GGUF/resolve/main/llama-3.3-70b-instruct-q4_k_m.gguf"},
		},
	},
	{
		ID:          "deepseek-ai/DeepSeek-R1-Distill-Qwen-32B-GGUF",
		Author:      "deepseek-ai",
		Downloads:   3200000,
		Likes:       8120,
		PipelineTag: "text-generation",
		Tags:        []string{"reasoning", "math", "deepseek-r1", "gguf"},
		Description: "Chain-of-thought mathematical proof and quantum ansatz search specialist model.",
		Quantizations: []HFModelQuantization{
			{Filename: "deepseek-r1-distill-qwen-32b-q4_k_m.gguf", SizeBytes: 19900000000, QuantType: "Q4_K_M", DownloadURL: "https://huggingface.co/deepseek-ai/DeepSeek-R1-Distill-Qwen-32B-GGUF/resolve/main/deepseek-r1-distill-qwen-32b-q4_k_m.gguf"},
		},
	},
}

func isHFAirGapped() bool {
	for _, name := range []string{"KUBONA_AIR_GAPPED", "KUBONA_AIRGAP", "KUBONA_OFFLINE"} {
		switch strings.ToLower(strings.TrimSpace(os.Getenv(name))) {
		case "1", "true", "yes", "on":
			return true
		}
	}
	return false
}

func isLoopbackResolveBase(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == "127.0.0.1" || h == "localhost" || h == "::1"
}

// SearchModels queries the live Hugging Face Hub API, falling back to local sovereign models if offline
func (c *HubClient) SearchModels(ctx context.Context, query, library string, limit int) ([]HFModelSummary, error) {
	if limit <= 0 {
		limit = 15
	}
	if library == "" {
		library = "gguf"
	}
	if isHFAirGapped() {
		return c.filterFallback(query, library, limit), nil
	}

	endpoint := fmt.Sprintf("%s/models?search=%s&filter=%s&sort=downloads&direction=-1&limit=%d&full=false",
		HFAPIBase, url.QueryEscape(query), url.QueryEscape(library), limit)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return c.filterFallback(query, library, limit), nil
	}
	req.Header.Set("User-Agent", "Kubona-Platform/"+version.Version)

	resp, err := c.httpClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		if resp != nil {
			resp.Body.Close()
		}
		// Resilient sovereign fallback
		return c.filterFallback(query, library, limit), nil
	}
	defer resp.Body.Close()

	var rawItems []struct {
		ID          string   `json:"id"`
		Author      string   `json:"author"`
		Downloads   int64    `json:"downloads"`
		Likes       int64    `json:"likes"`
		PipelineTag string   `json:"pipeline_tag"`
		Tags        []string `json:"tags"`
		Description string   `json:"description"`
		Siblings    []struct {
			RFilename string `json:"rfilename"`
			Size      int64  `json:"size"`
		} `json:"siblings"`
	}

	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&rawItems); err != nil {
		return c.filterFallback(query, library, limit), nil
	}

	var results []HFModelSummary
	for _, item := range rawItems {
		author := item.Author
		if author == "" && strings.Contains(item.ID, "/") {
			author = strings.Split(item.ID, "/")[0]
		}

		var quants []HFModelQuantization
		isMLXRepo := strings.Contains(strings.ToLower(item.ID), "mlx")
		for _, tag := range item.Tags {
			if strings.EqualFold(tag, "mlx") {
				isMLXRepo = true
			}
		}
		for _, s := range item.Siblings {
			lower := strings.ToLower(s.RFilename)
			if strings.Contains(s.RFilename, "/") || strings.Contains(s.RFilename, "\\") {
				continue
			}
			qType := ""
			switch {
			case strings.HasSuffix(lower, ".gguf"):
				qType = inferQuantType(s.RFilename)
			case isMLXRepo && strings.HasSuffix(lower, ".safetensors"):
				qType = "MLX-SAFETENSORS"
			case isMLXRepo && (lower == "config.json" || lower == "tokenizer.json" || lower == "tokenizer_config.json"):
				qType = "MLX-CONFIG"
			}
			if qType != "" {
				quants = append(quants, HFModelQuantization{
					Filename:    s.RFilename,
					SizeBytes:   s.Size,
					QuantType:   qType,
					DownloadURL: fmt.Sprintf("https://huggingface.co/%s/resolve/main/%s", item.ID, s.RFilename),
				})
			}
		}

		// Provide at least default GGUF entry if siblings array was omitted in full=false
		if len(quants) == 0 && strings.Contains(strings.ToLower(item.ID), "gguf") {
			quants = append(quants, HFModelQuantization{
				Filename:    "model.gguf",
				QuantType:   "Q4_K_M",
				DownloadURL: fmt.Sprintf("https://huggingface.co/%s/resolve/main/model.gguf", item.ID),
			})
		}

		results = append(results, HFModelSummary{
			ID:            item.ID,
			Author:        author,
			Downloads:     item.Downloads,
			Likes:         item.Likes,
			PipelineTag:   item.PipelineTag,
			Tags:          item.Tags,
			Quantizations: quants,
			Description:   item.Description,
			Source:        "live",
		})
	}

	if len(results) == 0 {
		return c.filterFallback(query, library, limit), nil
	}

	return results, nil
}

func (c *HubClient) filterFallback(query, library string, limit int) []HFModelSummary {
	matched := make([]HFModelSummary, 0)
	q := strings.ToLower(query)
	for _, m := range fallbackCatalog {
		if q == "" || strings.Contains(strings.ToLower(m.ID), q) ||
			strings.Contains(strings.ToLower(m.Author), q) ||
			strings.Contains(strings.ToLower(m.Description), q) {
			m.Source = "fallback"
			m.Estimated = true
			matched = append(matched, m)
		}
		if len(matched) >= limit {
			break
		}
	}
	return matched
}

// GetModelDetails returns detailed metadata and available quantizations for a model
func (c *HubClient) GetModelDetails(ctx context.Context, repoID string) (*HFModelSummary, error) {
	if isHFAirGapped() {
		if fb := fallbackModel(repoID); fb != nil {
			return fb, nil
		}
		return nil, fmt.Errorf("air-gap active: refusing external Hugging Face lookup for %q", repoID)
	}
	endpoint := fmt.Sprintf("%s/models/%s", HFAPIBase, repoID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Kubona-Platform/"+version.Version)

	resp, err := c.httpClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		if resp != nil {
			resp.Body.Close()
		}
		// Fail closed: no invented metadata. Unknown models must surface as
		// errors (HTTP 404 upstream), never as plausible-looking records with
		// fabricated download counts and guessed filenames.
		if err != nil {
			if fb := fallbackModel(repoID); fb != nil {
				return fb, nil
			}
			return nil, fmt.Errorf("huggingface metadata request failed for %q: %w", repoID, err)
		}
		return nil, fmt.Errorf("huggingface has no model %q (status %d)", repoID, resp.StatusCode)
	}
	defer resp.Body.Close()

	var item struct {
		ID          string   `json:"id"`
		Author      string   `json:"author"`
		Downloads   int64    `json:"downloads"`
		Likes       int64    `json:"likes"`
		PipelineTag string   `json:"pipeline_tag"`
		Tags        []string `json:"tags"`
		Description string   `json:"description"`
		Siblings    []struct {
			RFilename string `json:"rfilename"`
			Size      int64  `json:"size"`
		} `json:"siblings"`
	}

	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&item); err != nil {
		return nil, err
	}

	var quants []HFModelQuantization
	isMLXRepo := strings.Contains(strings.ToLower(item.ID), "mlx")
	for _, t := range item.Tags {
		if strings.EqualFold(t, "mlx") {
			isMLXRepo = true
			break
		}
	}
	for _, s := range item.Siblings {
		// Keep root files only so every listed file passes validateDownloadTarget safely.
		if strings.Contains(s.RFilename, "/") || strings.Contains(s.RFilename, "\\") {
			continue
		}
		lower := strings.ToLower(s.RFilename)
		isWeight := strings.HasSuffix(lower, ".gguf") ||
			strings.Contains(lower, "mlx") ||
			(isMLXRepo && (strings.HasSuffix(lower, ".safetensors") || lower == "config.json" || lower == "tokenizer.json" || lower == "tokenizer_config.json"))
		if isWeight {
			qType := inferQuantType(s.RFilename)
			if strings.HasSuffix(lower, ".safetensors") {
				qType = "MLX-SAFETENSORS"
			} else if strings.HasSuffix(lower, ".json") {
				qType = "MLX-CONFIG"
			}
			quants = append(quants, HFModelQuantization{
				Filename:    s.RFilename,
				SizeBytes:   s.Size,
				QuantType:   qType,
				DownloadURL: fmt.Sprintf("https://huggingface.co/%s/resolve/main/%s", item.ID, s.RFilename),
			})
		}
	}

	return &HFModelSummary{
		ID:            item.ID,
		Author:        item.Author,
		Downloads:     item.Downloads,
		Likes:         item.Likes,
		PipelineTag:   item.PipelineTag,
		Tags:          item.Tags,
		Quantizations: quants,
		Description:   item.Description,
		Source:        "live",
	}, nil
}

func fallbackModel(repoID string) *HFModelSummary {
	for _, m := range fallbackCatalog {
		if strings.EqualFold(m.ID, repoID) {
			m.Source = "fallback"
			m.Estimated = true
			return &m
		}
	}
	return nil
}

// StartDownload initiates an asynchronous in-platform model weight download.
// Filenames are strictly validated (no path traversal); the worker streams
// the real bytes from the Hub resolve endpoint. Validation failures are
// returned synchronously so callers fail closed before any task exists.
func (c *HubClient) StartDownload(repoID, filename string) (*HFDownloadTask, error) {
	return c.StartDownloadWithExpectedSHA256(repoID, filename, "")
}

func (c *HubClient) StartDownloadWithExpectedSHA256(repoID, filename, expectedSHA256 string) (*HFDownloadTask, error) {
	expectedSHA256 = strings.ToLower(strings.TrimSpace(expectedSHA256))
	if expectedSHA256 != "" {
		if len(expectedSHA256) != 64 {
			return nil, fmt.Errorf("expected_sha256 must be 64 hex characters")
		}
		if _, err := hex.DecodeString(expectedSHA256); err != nil {
			return nil, fmt.Errorf("expected_sha256 must be hex: %w", err)
		}
	}
	if err := validateDownloadTarget(repoID, filename); err != nil {
		return nil, err
	}
	if isHFAirGapped() && !isLoopbackResolveBase(c.resolveBase) {
		return nil, fmt.Errorf("air-gap active: refusing external Hugging Face download for %s/%s", repoID, filename)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	taskID := "dl-" + uuid.New().String()[:8]
	destDir := filepath.Join(c.storageDir, repoID)
	_ = os.MkdirAll(destDir, 0755)
	localPath := filepath.Join(destDir, filename)

	ctx, cancel := context.WithCancel(context.Background())
	task := &HFDownloadTask{
		TaskID:          taskID,
		RepoID:          repoID,
		Filename:        filename,
		Status:          "downloading",
		BytesDownloaded: 0,
		TotalBytes:      -1, // unknown until response headers arrive
		ProgressPercent: 0.0,
		SpeedMBS:        0.0,
		LocalPath:       localPath,
		StartedAt:       time.Now().Unix(),
		ExpectedSHA256:  expectedSHA256,
		cancelFunc:      cancel,
	}

	c.tasks[taskID] = task
	snapshot := *task
	c.persistTask(&snapshot)

	// Snapshot before the worker can mutate: callers must never share
	// memory with the stored task (race detector proved they do).
	taskCopy := *task

	// The download origin is snapshotted here, under the client lock:
	// the worker must never read the HFResolveBase global itself, or a
	// later reassignment diverts an in-flight download (2026-10-29 race).
	base := c.resolveBase

	// Run background download worker (real bytes, see runDownload).
	go c.runDownload(ctx, task, base)

	return &taskCopy, nil
}

// validateDownloadTarget refuses path-traversal and empty inputs before any
// filesystem or network touch.
func validateDownloadTarget(repoID, filename string) error {
	if repoID == "" || filename == "" {
		return fmt.Errorf("repo_id and filename are required")
	}
	for _, part := range []string{repoID, filename} {
		if part == "." || part == ".." || strings.Contains(part, "..") {
			return fmt.Errorf("invalid download target %q", part)
		}
	}
	if strings.Contains(filename, "/") || strings.Contains(filename, "\\") {
		return fmt.Errorf("filename must not contain path separators: %q", filename)
	}
	if strings.HasPrefix(repoID, "/") || strings.HasSuffix(repoID, "/") || strings.Contains(repoID, "\\") || strings.Contains(repoID, "//") {
		return fmt.Errorf("invalid repo_id: %q", repoID)
	}
	segments := strings.Split(repoID, "/")
	if len(segments) > 2 {
		return fmt.Errorf("invalid repo_id %q: expected org/model or model", repoID)
	}
	for _, seg := range segments {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("invalid repo_id segment in %q", repoID)
		}
		for _, r := range seg {
			if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-') {
				return fmt.Errorf("invalid character in repo_id %q", repoID)
			}
		}
	}
	return nil
}

// setTerminal moves a task to a final state exactly once: a racing worker
// must never overwrite a state the user (or another path) already settled.
func (c *HubClient) setTerminal(task *HFDownloadTask, status, errMsg string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch task.Status {
	case "completed", "failed", "cancelled":
		return
	}
	task.Status = status
	task.Error = errMsg
	if status == "completed" {
		task.ProgressPercent = 100.0
		task.CompletedAt = time.Now().Unix()
	}
	snapshot := *task
	c.persistTask(&snapshot)
}

func (c *HubClient) runDownload(ctx context.Context, task *HFDownloadTask, baseURL string) {
	downloadURL := fmt.Sprintf("%s/%s/resolve/main/%s", baseURL, task.RepoID, task.Filename)

	// A dedicated client without an overall Timeout: multi-GB weight files
	// stream for minutes/hours, while ResponseHeaderTimeout fails stalled
	// handshakes in 60s.
	dlClient := &http.Client{
		Transport: &http.Transport{
			ResponseHeaderTimeout: 60 * time.Second,
			IdleConnTimeout:       90 * time.Second,
			TLSClientConfig:       egress.TLSClientConfig("huggingface"),
		},
	}

	// E-03: a retained .part file is resumed with an HTTP Range request so a
	// daemon restart or transient network failure does not restart a multi-GB
	// weight download. The part path is stable across retry task ids.
	partPath := task.LocalPath + ".part"
	resumeOffset := int64(0)
	if st, statErr := os.Stat(partPath); statErr == nil && st.Size() > 0 {
		resumeOffset = st.Size()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, downloadURL, nil)
	if err != nil {
		c.setTerminal(task, "failed", err.Error())
		return
	}
	if resumeOffset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", resumeOffset))
	}
	req.Header.Set("User-Agent", "Kubona-Platform/1.0")
	if tok := strings.TrimSpace(os.Getenv("HF_TOKEN")); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}

	resp, err := dlClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			c.setTerminal(task, "cancelled", "download cancelled")
		} else {
			c.setTerminal(task, "failed", fmt.Sprintf("download request failed: %v", err))
		}
		return
	}
	defer resp.Body.Close()

	resumed := resp.StatusCode == http.StatusPartialContent && resumeOffset > 0
	if resp.StatusCode != http.StatusOK && !resumed {
		c.setTerminal(task, "failed", fmt.Sprintf("hub returned status %d for %s/%s", resp.StatusCode, task.RepoID, task.Filename))
		return
	}
	if !resumed {
		resumeOffset = 0
	}

	// Stream to the stable temp path and rename only on verified complete EOF,
	// so concurrent or truncated downloads never corrupt the final weight file.
	hasher := kcrypto.NewSHA256()
	if resumed {
		existing, rerr := os.Open(partPath)
		if rerr != nil {
			c.setTerminal(task, "failed", rerr.Error())
			return
		}
		if _, herr := io.Copy(hasher, existing); herr != nil {
			existing.Close()
			c.setTerminal(task, "failed", herr.Error())
			return
		}
		existing.Close()
	} else {
		_ = os.Remove(partPath)
		if mkErr := os.MkdirAll(filepath.Dir(task.LocalPath), 0o755); mkErr != nil {
			c.setTerminal(task, "failed", mkErr.Error())
			return
		}
	}
	flags := os.O_CREATE | os.O_WRONLY
	if resumed {
		flags |= os.O_APPEND
	} else {
		flags |= os.O_TRUNC
	}
	f, err := os.OpenFile(partPath, flags, 0o644)
	if err != nil {
		c.setTerminal(task, "failed", err.Error())
		return
	}

	multi := io.MultiWriter(f, hasher)
	start := time.Now()
	buf := make([]byte, 128*1024)

	c.mu.Lock()
	task.BytesDownloaded = resumeOffset
	if resp.ContentLength > 0 {
		task.TotalBytes = resp.ContentLength + resumeOffset
		if task.TotalBytes > 0 {
			task.ProgressPercent = (float64(task.BytesDownloaded) / float64(task.TotalBytes)) * 100.0
		}
	}
	c.mu.Unlock()

	streamErr := func() error {
		defer f.Close()
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			default:
			}
			n, rerr := resp.Body.Read(buf)
			if n > 0 {
				if _, werr := multi.Write(buf[:n]); werr != nil {
					return werr
				}
				elapsed := time.Since(start).Seconds()
				c.mu.Lock()
				task.BytesDownloaded += int64(n)
				if task.TotalBytes > 0 {
					task.ProgressPercent = (float64(task.BytesDownloaded) / float64(task.TotalBytes)) * 100.0
				}
				if elapsed > 0 {
					task.SpeedMBS = (float64(task.BytesDownloaded) / (1024 * 1024)) / elapsed
				}
				c.mu.Unlock()
			}
			if rerr != nil {
				if rerr == io.EOF {
					c.mu.RLock()
					gotBytes, wantBytes := task.BytesDownloaded, task.TotalBytes
					c.mu.RUnlock()
					if wantBytes > 0 && gotBytes != wantBytes {
						return fmt.Errorf("truncated download: got %d of %d bytes", gotBytes, wantBytes)
					}
					return nil
				}
				return rerr
			}
		}
	}()

	if streamErr != nil {
		// Keep the .part file for a Range resume; only the terminal record is
		// settled. The retry hint names the retained bytes.
		if ctx.Err() != nil {
			c.setTerminal(task, "cancelled", "download cancelled; partial file retained for resume")
		} else {
			c.setTerminal(task, "failed", fmt.Sprintf("download stream failed (partial retained for resume): %v", streamErr))
		}
		return
	}

	sha := hex.EncodeToString(hasher.Sum(nil))
	if task.ExpectedSHA256 != "" && !strings.EqualFold(sha, task.ExpectedSHA256) {
		_ = os.Remove(partPath)
		c.setTerminal(task, "failed", fmt.Sprintf("sha256 mismatch: got %s want %s", sha, task.ExpectedSHA256))
		return
	}
	if err := os.Rename(partPath, task.LocalPath); err != nil {
		_ = os.Remove(partPath)
		c.setTerminal(task, "failed", err.Error())
		return
	}

	c.mu.Lock()
	task.SHA256 = sha
	c.mu.Unlock()
	c.setTerminal(task, "completed", "")
}

// ListDownloads returns snapshots of all active and historical download
// tasks — copies, never the live structs the workers mutate — plus any
// completed weight files present on disk in storageDir.
func (c *HubClient) ListDownloads() []*HFDownloadTask {
	c.mu.Lock()
	c.scanLocalModelsLocked()
	list := make([]*HFDownloadTask, 0, len(c.tasks))
	for id, t := range c.tasks {
		// Prune stale disk entries whose file was removed externally.
		if strings.HasPrefix(id, "disk-") && t.LocalPath != "" {
			if _, err := os.Stat(t.LocalPath); os.IsNotExist(err) {
				delete(c.tasks, id)
				continue
			}
		}
		cp := *t
		list = append(list, &cp)
	}
	c.mu.Unlock()
	return list
}

// DeleteDownload removes a completed or disk-persisted weight file from local
// storage and forgets the task entry. Active downloads must be cancelled first.
func (c *HubClient) DeleteDownload(taskID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.scanLocalModelsLocked()
	task, exists := c.tasks[taskID]
	if !exists {
		return fmt.Errorf("task %s not found", taskID)
	}
	if task.Status == "downloading" || task.Status == "pending" {
		return fmt.Errorf("cannot delete active download %s — cancel it first", taskID)
	}
	if task.LocalPath != "" {
		cleanRoot := filepath.Clean(c.storageDir)
		cleanTarget := filepath.Clean(task.LocalPath)
		if rel, err := filepath.Rel(cleanRoot, cleanTarget); err == nil && !strings.HasPrefix(rel, "..") && rel != "." {
			if rerr := os.Remove(cleanTarget); rerr != nil && !os.IsNotExist(rerr) {
				return rerr
			}
		}
	}
	delete(c.tasks, taskID)
	if c.db != nil {
		_, _ = c.db.Exec(`DELETE FROM hf_downloads WHERE task_id = ?`, taskID)
	}
	return nil
}

// GetDownload returns a snapshot copy of one task for status polling.
// Polling the StartDownload return value directly races the worker.
func (c *HubClient) GetDownload(taskID string) (*HFDownloadTask, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	t, exists := c.tasks[taskID]
	if !exists {
		return nil, fmt.Errorf("task %s not found", taskID)
	}
	cp := *t
	return &cp, nil
}

// TerminalTaskError reports a cancel against an already-terminal download.
// Callers treat it as an idempotent no-op (the task is already settled), not
// as a 404: a racing worker may legitimately finish before the cancel lands.
type TerminalTaskError struct {
	TaskID string
	Status string
}

func (e *TerminalTaskError) Error() string {
	return fmt.Sprintf("task %s already %s: refusing to re-settle terminal state", e.TaskID, e.Status)
}

// CancelDownload cancels a currently executing download task. W2.20
// TOCTOU guard: the terminal transition goes through setTerminal, so a
// worker that just completed/failed wins over a racing cancel (a cancel
// that overwrote "completed" would lie about the weight file). Terminal
// tasks refuse instead of re-settling.
func (c *HubClient) CancelDownload(taskID string) error {
	c.mu.Lock()
	task, exists := c.tasks[taskID]
	if !exists {
		c.mu.Unlock()
		return fmt.Errorf("task %s not found", taskID)
	}
	switch task.Status {
	case "completed", "failed", "cancelled":
		status := task.Status
		c.mu.Unlock()
		return &TerminalTaskError{TaskID: taskID, Status: status}
	}
	task.Status = "cancelled"
	task.Error = ""
	snapshot := *task
	c.persistTask(&snapshot)
	cancel := task.cancelFunc
	c.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	return nil
}
