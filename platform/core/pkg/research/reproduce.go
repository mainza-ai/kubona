package research

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// ReproductionManifest is a recorded artifact and command. Execution is a
// separate, explicit capability; verification never claims a run occurred.
type ReproductionManifest struct {
	ID           string            `json:"id"`
	Root         string            `json:"root"`
	Files        map[string]string `json:"files"`
	Command      []string          `json:"command"`
	Image        string            `json:"image,omitempty"`
	ExpectStdout string            `json:"expect_stdout_contains,omitempty"`
	CreatedAt    string            `json:"created_at,omitempty"`
}

// ReproductionReport is the measured hash verdict.
type ReproductionReport struct {
	Match      bool     `json:"match"`
	Missing    []string `json:"missing,omitempty"`
	Mismatched []string `json:"mismatched,omitempty"`
	Executable bool     `json:"executable"`
	Refusal    string   `json:"refusal,omitempty"`
}

// VerifyManifest hashes every declared file under root and compares it to the
// manifest. A missing command or empty file set is a refusal, not a pass.
func VerifyManifest(m ReproductionManifest, root string) (ReproductionReport, error) {
	if len(m.Files) == 0 {
		return ReproductionReport{}, errors.New("reproduce: manifest has no files")
	}
	rep := ReproductionReport{Match: true, Executable: len(m.Command) > 0}
	if !rep.Executable {
		rep.Refusal = "no recorded command; hash verification only"
	}
	for rel, want := range m.Files {
		data, err := os.ReadFile(filepath.Join(root, rel))
		if errors.Is(err, os.ErrNotExist) {
			rep.Match = false
			rep.Missing = append(rep.Missing, rel)
			continue
		}
		if err != nil {
			return ReproductionReport{}, err
		}
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) != want {
			rep.Match = false
			rep.Mismatched = append(rep.Mismatched, rel)
		}
	}
	return rep, nil
}

// ReproductionExecutor is the only way to execute a manifest. A caller that
// cannot supply a sandboxed executor must not claim reproduction.
type ReproductionExecutor interface {
	Execute(image string, command []string, root string) (string, error)
}

// Reproduce verifies hashes and, only when an executor is supplied and the
// manifest names a command/image, executes it. A nil executor is a refusal.
func Reproduce(m ReproductionManifest, root string, exec ReproductionExecutor) (ReproductionReport, error) {
	rep, err := VerifyManifest(m, root)
	if err != nil {
		return rep, err
	}
	if !rep.Match {
		return rep, nil
	}
	if exec == nil || len(m.Command) == 0 || m.Image == "" {
		rep.Executable = false
		rep.Refusal = "no sandboxed executor/image; hash verification only"
		return rep, nil
	}
	out, err := exec.Execute(m.Image, m.Command, root)
	if err != nil {
		return rep, err
	}
	rep.Executable = true
	if m.ExpectStdout != "" && !strings.Contains(out, m.ExpectStdout) {
		rep.Match = false
		rep.Refusal = "expected output was not present"
	}
	return rep, nil
}
