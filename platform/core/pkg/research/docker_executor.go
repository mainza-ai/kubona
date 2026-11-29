package research

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// DockerExecutor runs a reproduction manifest in a constrained container:
// no network, read-only workspace, tmpfs scratch, memory/CPU caps, timeout.
type DockerExecutor struct {
	Image   string
	Timeout time.Duration
	Memory  string
	CPUs    string
}

// NewDockerExecutor builds the default sandboxed executor.
func NewDockerExecutor(image string) *DockerExecutor {
	return &DockerExecutor{Image: image, Timeout: 10 * time.Minute, Memory: "1g", CPUs: "1"}
}

// Execute runs the command and returns bounded output. The image must match
// the configured executor image; a manifest cannot select an arbitrary image.
func (d *DockerExecutor) Execute(image string, command []string, root string) (string, error) {
	if d == nil || d.Image == "" {
		return "", errors.New("reproduce: no sandbox image configured")
	}
	if image != d.Image {
		return "", fmt.Errorf("reproduce: manifest image %q does not match configured image %q", image, d.Image)
	}
	if len(command) == 0 {
		return "", errors.New("reproduce: command is required")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	if info, err := os.Stat(abs); err != nil || !info.IsDir() {
		return "", errors.New("reproduce: root must be an existing directory")
	}
	timeout := d.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	args := dockerReproArgs(d, abs, command)
	cmd := exec.CommandContext(ctx, "docker", args...)
	out, err := cmd.CombinedOutput()
	if ctx.Err() == context.DeadlineExceeded {
		return "", errors.New("reproduce: sandbox timed out")
	}
	if err != nil {
		return string(out), fmt.Errorf("reproduce: sandbox failed: %w", err)
	}
	return string(out), nil
}

// dockerReproArgs is pure so the security-relevant flags are testable without
// a Docker daemon.
func dockerReproArgs(d *DockerExecutor, root string, command []string) []string {
	mem := d.Memory
	if mem == "" {
		mem = "1g"
	}
	cpus := d.CPUs
	if cpus == "" {
		cpus = "1"
	}
	args := []string{
		"run", "--rm", "--network", "none", "--read-only",
		"--tmpfs", "/tmp:rw,noexec,nosuid,size=64m",
		"--memory", mem, "--cpus", cpus,
		"--pids-limit", "128",
		"--cap-drop", "ALL",
		"--security-opt", "no-new-privileges",
		"-v", root + ":/workspace:ro",
		"-w", "/workspace",
		d.Image,
	}
	return append(args, command...)
}

// ReproductionEnabled reports whether the operator has opted into container
// execution. Hash verification stays available when execution is off.
func ReproductionEnabled() bool {
	return strings.TrimSpace(os.Getenv("KUBONA_RESEARCH_REPRO_ENABLE")) == "1"
}
