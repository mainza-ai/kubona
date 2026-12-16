package api

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/mainza-ai/kubona/core/pkg/archivalsign"
)

// signArchiveFiles adds archive-manifest.json + archive-signatures.json to an
// in-memory HTTP ZIP archive when archival signing keys are configured. Both
// keys are required together; no partial signing or silent skip on error.
func (s *Server) signArchiveFiles(files map[string][]byte) error {
	mldsaKey := strings.TrimSpace(os.Getenv("KUBONA_ARCHIVAL_MLDSA_KEY"))
	slhKey := strings.TrimSpace(os.Getenv("KUBONA_ARCHIVAL_SLHDSA_KEY"))
	if mldsaKey == "" && slhKey == "" {
		return nil
	}
	if mldsaKey == "" || slhKey == "" {
		return fmt.Errorf("archival signing requires both KUBONA_ARCHIVAL_MLDSA_KEY and KUBONA_ARCHIVAL_SLHDSA_KEY")
	}
	kid := strings.TrimSpace(os.Getenv("KUBONA_ARCHIVAL_KID"))
	if kid == "" {
		kid = "manuscript-archive"
	}
	manifest, _, err := archivalsign.BuildManifestFiles(files, "archive-manifest.json", "archive-signatures.json")
	if err != nil {
		return err
	}
	bundle, err := archivalsign.SignBundle(manifest, kid, mldsaKey, slhKey)
	if err != nil {
		return err
	}
	rawBundle, err := json.MarshalIndent(bundle, "", "  ")
	if err != nil {
		return err
	}
	files["archive-manifest.json"] = manifest
	files["archive-signatures.json"] = append(rawBundle, '\n')
	return nil
}
