package publish

// I-02: opt-in live repository publishing. Disabled by default; an air-gapped
// deployment always refuses. The caller must present an accepted signoff hash
// (the API's publication gate) — this package never decides publishability.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/egress"
)

var (
	ErrDisabled      = errors.New("live publishing is disabled (set KUBONA_PUBLISH_ENABLE=1)")
	ErrAirGapped     = errors.New("air-gapped deployment: live publishing is refused")
	ErrNoSignoff     = errors.New("a signed-off manuscript content hash is required")
	ErrNoCredentials = errors.New("operator repository credentials are not configured")
)

func Enabled() bool {
	return strings.TrimSpace(os.Getenv("KUBONA_PUBLISH_ENABLE")) == "1"
}

func AirGapped() bool {
	for _, name := range []string{"KUBONA_AIR_GAPPED", "KUBONA_AIRGAP", "KUBONA_OFFLINE"} {
		switch strings.ToLower(strings.TrimSpace(os.Getenv(name))) {
		case "1", "true", "yes", "on":
			return true
		}
	}
	return false
}

type Request struct {
	Title       string
	Description string
	ContentHash string
	Files       map[string][]byte
}

type Result struct {
	DOI      string `json:"doi"`
	RecordID string `json:"record_id"`
	URL      string `json:"url"`
	Files    int    `json:"files"`
}

type ZenodoClient struct {
	BaseURL string
	Token   string
	Client  *http.Client
}

func NewZenodoFromEnv() *ZenodoClient {
	base := strings.TrimSpace(os.Getenv("KUBONA_ZENODO_API"))
	if base == "" {
		base = "https://zenodo.org"
	}
	return &ZenodoClient{
		BaseURL: strings.TrimRight(base, "/"),
		Token:   strings.TrimSpace(os.Getenv("KUBONA_ZENODO_TOKEN")),
		Client:  egress.NewHTTPClient(120*time.Second, "zenodo"),
	}
}

func (z *ZenodoClient) gate(req Request) error {
	if !Enabled() {
		return ErrDisabled
	}
	if AirGapped() {
		return ErrAirGapped
	}
	if strings.TrimSpace(req.ContentHash) == "" {
		return ErrNoSignoff
	}
	if strings.TrimSpace(z.Token) == "" {
		return ErrNoCredentials
	}
	if _, err := egress.ValidateURL(z.BaseURL); err != nil {
		return fmt.Errorf("Zenodo API base URL rejected: %w", err)
	}
	return nil
}

func (z *ZenodoClient) Publish(req Request) (*Result, error) {
	if err := z.gate(req); err != nil {
		return nil, err
	}
	meta := map[string]any{"metadata": map[string]any{
		"title": req.Title, "upload_type": "publication", "description": req.Description,
		"prereserve_doi": true,
	}}
	raw, _ := json.Marshal(meta)
	httpReq, err := http.NewRequest(http.MethodPost, z.BaseURL+"/api/depositions", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Authorization", "Bearer "+z.Token)
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := z.Client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("zenodo create: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("zenodo create returned %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var created struct {
		ID       any               `json:"id"`
		Links    map[string]string `json:"links"`
		Metadata struct {
			DOI string `json:"doi"`
			PR  struct {
				DOI string `json:"doi"`
			} `json:"prereserve_doi"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(body, &created); err != nil {
		return nil, fmt.Errorf("zenodo create JSON: %w", err)
	}
	recordID := fmt.Sprint(created.ID)
	for name, content := range req.Files {
		if err := z.upload(recordID, name, content); err != nil {
			return nil, err
		}
	}
	publishURL := created.Links["publish"]
	if publishURL == "" {
		publishURL = fmt.Sprintf("%s/api/depositions/%s/actions/publish", z.BaseURL, recordID)
	}
	pubReq, err := http.NewRequest(http.MethodPost, publishURL, nil)
	if err != nil {
		return nil, err
	}
	pubReq.Header.Set("Authorization", "Bearer "+z.Token)
	pubResp, err := z.Client.Do(pubReq)
	if err != nil {
		return nil, fmt.Errorf("zenodo publish: %w", err)
	}
	defer pubResp.Body.Close()
	pubBody, _ := io.ReadAll(io.LimitReader(pubResp.Body, 1<<20))
	if pubResp.StatusCode < 200 || pubResp.StatusCode >= 300 {
		return nil, fmt.Errorf("zenodo publish returned %d: %s", pubResp.StatusCode, strings.TrimSpace(string(pubBody)))
	}
	doi := created.Metadata.DOI
	if doi == "" {
		doi = created.Metadata.PR.DOI
	}
	return &Result{
		DOI: doi, RecordID: recordID,
		URL:   fmt.Sprintf("%s/records/%s", z.BaseURL, recordID),
		Files: len(req.Files),
	}, nil
}

func (z *ZenodoClient) upload(recordID, name string, content []byte) error {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile("file", filepath.Base(name))
	if err != nil {
		return err
	}
	if _, err := part.Write(content); err != nil {
		return err
	}
	_ = mw.Close()
	req, err := http.NewRequest(http.MethodPost, fmt.Sprintf("%s/api/depositions/%s/files", z.BaseURL, recordID), &buf)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+z.Token)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := z.Client.Do(req)
	if err != nil {
		return fmt.Errorf("zenodo upload %s: %w", name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
		return fmt.Errorf("zenodo upload %s returned %d: %s", name, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

func ContentHash(files map[string][]byte) string {
	h := kcrypto.NewSHA256()
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	// deterministic order
	for i := 0; i < len(names); i++ {
		for j := i + 1; j < len(names); j++ {
			if names[j] < names[i] {
				names[i], names[j] = names[j], names[i]
			}
		}
	}
	for _, n := range names {
		h.Write([]byte(n))
		h.Write([]byte{0})
		h.Write(files[n])
	}
	return hex.EncodeToString(h.Sum(nil))
}

// BuildArxivBundle packages the manuscript artifacts for arXiv submission
// (tar.gz with a deterministic 00README). It performs no network call; the
// operator uploads the returned bytes, so arXiv's email/SWPS flow is never
// automated behind the operator's back.
func BuildArxivBundle(files map[string][]byte) ([]byte, string, error) {
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	for i := 0; i < len(names); i++ {
		for j := i + 1; j < len(names); j++ {
			if names[j] < names[i] {
				names[i], names[j] = names[j], names[i]
			}
		}
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	readme := "This submission was assembled by Kubona. Every measured claim is ledger-backed.\n"
	if err := tw.WriteHeader(&tar.Header{Name: "00README", Mode: 0o644, Size: int64(len(readme))}); err != nil {
		return nil, "", err
	}
	if _, err := tw.Write([]byte(readme)); err != nil {
		return nil, "", err
	}
	for _, name := range names {
		content := files[name]
		if strings.Contains(name, "..") || filepath.IsAbs(name) {
			return nil, "", fmt.Errorf("unsafe arXiv artifact name %q", name)
		}
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(content))}); err != nil {
			return nil, "", err
		}
		if _, err := tw.Write(content); err != nil {
			return nil, "", err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, "", err
	}
	if err := gz.Close(); err != nil {
		return nil, "", err
	}
	sum := kcrypto.HashSHA256(buf.Bytes())
	return buf.Bytes(), hex.EncodeToString(sum[:]), nil
}
