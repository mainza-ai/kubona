package research

import (
	"encoding/hex"
	"errors"
	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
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

// ConfineRootUnder resolves userRoot strictly within baseDir after symlink
// evaluation, preventing host-filesystem traversal or arbitrary Docker mounts.
func ConfineRootUnder(baseDir, userRoot string) (string, error) {
	userRoot = strings.TrimSpace(userRoot)
	if userRoot == "" {
		return "", errors.New("reproduce: root is required")
	}
	if strings.ContainsRune(userRoot, 0) {
		return "", errors.New("reproduce: invalid root path")
	}
	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return "", err
	}
	if evalBase, err := filepath.EvalSymlinks(absBase); err == nil {
		absBase = evalBase
	}
	candidate := userRoot
	if !filepath.IsAbs(candidate) {
		candidate = filepath.Join(absBase, candidate)
	}
	candidate = filepath.Clean(candidate)
	resolved, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", errors.New("reproduce: root must exist inside the server artifacts directory")
	}
	rel, err := filepath.Rel(absBase, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", errors.New("reproduce: root escapes server artifacts directory")
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		return "", errors.New("reproduce: root must be a directory inside server artifacts")
	}
	return resolved, nil
}

// VerifyManifest hashes every declared file under root and compares it to the
// manifest. A missing command or empty file set is a refusal, not a pass.
// Traversal segments, absolute paths, and symlinks escaping root are refused.
func VerifyManifest(m ReproductionManifest, root string) (ReproductionReport, error) {
	if len(m.Files) == 0 {
		return ReproductionReport{}, errors.New("reproduce: manifest has no files")
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return ReproductionReport{}, err
	}
	resolvedRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return ReproductionReport{}, err
	}
	rootInfo, err := os.Stat(resolvedRoot)
	if err != nil || !rootInfo.IsDir() {
		return ReproductionReport{}, errors.New("reproduce: root must be an existing directory")
	}
	rep := ReproductionReport{Match: true, Executable: len(m.Command) > 0}
	if !rep.Executable {
		rep.Refusal = "no recorded command; hash verification only"
	}
	for rel, want := range m.Files {
		if strings.TrimSpace(rel) == "" || strings.ContainsRune(rel, 0) || filepath.IsAbs(rel) || strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, "\\") {
			return ReproductionReport{}, errors.New("reproduce: manifest file path must be relative to root")
		}
		cleanRel := filepath.Clean(rel)
		if cleanRel == "." || cleanRel == ".." || strings.HasPrefix(cleanRel, ".."+string(filepath.Separator)) {
			return ReproductionReport{}, errors.New("reproduce: manifest file path escapes root")
		}
		target := filepath.Join(resolvedRoot, cleanRel)
		resolvedTarget, err := filepath.EvalSymlinks(target)
		if errors.Is(err, os.ErrNotExist) {
			rep.Match = false
			rep.Missing = append(rep.Missing, rel)
			continue
		}
		if err != nil {
			return ReproductionReport{}, err
		}
		relCheck, err := filepath.Rel(resolvedRoot, resolvedTarget)
		if err != nil || relCheck == "." || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) || filepath.IsAbs(relCheck) {
			return ReproductionReport{}, errors.New("reproduce: manifest file symlink escapes root")
		}
		data, err := os.ReadFile(resolvedTarget)
		if errors.Is(err, os.ErrNotExist) {
			rep.Match = false
			rep.Missing = append(rep.Missing, rel)
			continue
		}
		if err != nil {
			return ReproductionReport{}, err
		}
		sum := kcrypto.HashSHA256(data)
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
