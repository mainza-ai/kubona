package qir

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
)

// CircuitSummary holds compiled QIR circuit analysis metrics
type CircuitSummary struct {
	NumQubits  int    `json:"num_qubits"`
	Depth      int    `json:"depth"`
	GateCount  int    `json:"gate_count"`
	TCount     int    `json:"t_count"`
	QIRProfile string `json:"qir_profile"`
	LLVMIR     string `json:"llvm_ir,omitempty"`
	// CompilerUsed names the backend that produced this summary
	// ("rust-qir-core" or "go-fallback-estimate"). FallbackEstimate is true
	// when the Rust core was unavailable and the numbers below are regex
	// estimates, not compiler-verified metrics: Depth is an upper bound
	// (gate count), not scheduled depth, and linearity is unchecked.
	CompilerUsed     string `json:"compiler_used"`
	FallbackEstimate bool   `json:"fallback_estimate"`
	// PreviewEstimate marks a regex/heuristic Go parse that is NOT validated
	// LLVM/QIR; callers must never present it as compiler-verified output.
	PreviewEstimate bool `json:"preview_estimate"`
	// LLVMValidated is true only if the emitted IR was round-tripped through
	// a real LLVM verifier; textual QIR-like previews stay false.
	LLVMValidated bool `json:"llvm_validated"`
	// LLVMBitcodeSHA256 is present only when an explicit llvm-as verifier
	// emitted and validated LLVM bitcode for the module.
	LLVMBitcodeSHA256 string `json:"llvm_bitcode_sha256,omitempty"`
	Validation        string `json:"validation"`
}

// Compiler manages lowering of OpenQASM circuits to QIR BaseProfile LLVM IR
type Compiler struct {
	QIRCoreBinaryPath string
	// LLVMVerifierPath is an optional explicit LLVM toolchain binary
	// (`llvm-as` or `opt`) configured via KUBONA_LLVM_VERIFIER. Textual
	// previews stay llvm_validated=false unless this verifier actually
	// accepts the emitted module.
	LLVMVerifierPath string
}

func resolveQIRCoreBinary() string {
	// 1. Explicit environment override
	if envBin := strings.TrimSpace(os.Getenv("KUBONA_QIR_CORE_BIN")); envBin != "" {
		if abs, err := filepath.Abs(envBin); err == nil {
			if _, err := os.Stat(abs); err == nil {
				return abs
			}
		}
	}

	// 2. Executable-relative lookup (for deployed daemon / CLI processes)
	if exePath, err := os.Executable(); err == nil && exePath != "" {
		exeDir := filepath.Dir(exePath)
		for _, rel := range []string{
			"qir-core",
			"../crates/qir-core/target/release/qir-core",
			"../../crates/qir-core/target/release/qir-core",
			"../../../crates/qir-core/target/release/qir-core",
		} {
			target := filepath.Join(exeDir, rel)
			if abs, err := filepath.Abs(target); err == nil {
				if _, err := os.Stat(abs); err == nil {
					return abs
				}
			}
		}
	}

	// 3. Known relative workspace search paths from working directory
	for _, rel := range []string{
		"../crates/qir-core/target/release/qir-core",
		"../../crates/qir-core/target/release/qir-core",
		"platform/crates/qir-core/target/release/qir-core",
	} {
		if abs, err := filepath.Abs(rel); err == nil {
			if _, err := os.Stat(abs); err == nil {
				return abs
			}
		}
	}

	return "../crates/qir-core/target/release/qir-core"
}

func NewCompiler() *Compiler {
	return &Compiler{
		QIRCoreBinaryPath: resolveQIRCoreBinary(),
		LLVMVerifierPath:  strings.TrimSpace(os.Getenv("KUBONA_LLVM_VERIFIER")),
	}
}

var allowedLLVMVerifierNameRe = regexp.MustCompile(`^(?:llvm-as|opt)(?:-[0-9]+)?$`)

func allowedLLVMVerifierDirs() []string {
	dirs := []string{"/usr/bin", "/usr/local/bin", "/opt/homebrew/bin", "/opt/homebrew/opt/llvm/bin"}
	if matches, err := filepath.Glob("/usr/lib/llvm-*/bin"); err == nil {
		dirs = append(dirs, matches...)
	}
	for _, chunk := range strings.Split(os.Getenv("KUBONA_LLVM_ALLOWED_DIRS"), string(os.PathListSeparator)) {
		if d := strings.TrimSpace(chunk); d != "" {
			dirs = append(dirs, d)
		}
	}
	out := make([]string, 0, len(dirs))
	for _, d := range dirs {
		abs, err := filepath.Abs(d)
		if err != nil {
			continue
		}
		if resolved, err := filepath.EvalSymlinks(abs); err == nil {
			abs = resolved
		}
		out = append(out, filepath.Clean(abs))
	}
	return out
}

// validateLLVMVerifierPath resolves raw, requires a regular executable file
// with an allowlisted LLVM verifier basename (llvm-as[-N] or opt[-N]), and
// enforces directory containment so KUBONA_LLVM_VERIFIER cannot execute
// arbitrary binaries.
func validateLLVMVerifierPath(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("empty LLVM verifier path")
	}
	base := strings.ToLower(filepath.Base(raw))
	if !allowedLLVMVerifierNameRe.MatchString(base) {
		return "", fmt.Errorf("LLVM verifier binary %q is not an allowed LLVM verifier binary (expected llvm-as or opt)", filepath.Base(raw))
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", fmt.Errorf("resolve LLVM verifier path: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("LLVM verifier path %q does not resolve: %w", raw, err)
	}
	info, err := os.Stat(resolved)
	if err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
		return "", fmt.Errorf("LLVM verifier path %q is not an executable file", raw)
	}
	resolvedDir := filepath.Clean(filepath.Dir(resolved))
	allowed := false
	for _, d := range allowedLLVMVerifierDirs() {
		rel, rerr := filepath.Rel(d, resolved)
		if rerr == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
			allowed = true
			break
		}
		if resolvedDir == d {
			allowed = true
			break
		}
	}
	if !allowed {
		return "", fmt.Errorf("LLVM verifier path %q resolves outside allowlist (set KUBONA_LLVM_ALLOWED_DIRS to extend explicitly)", raw)
	}
	return resolved, nil
}

// applyLLVMValidation runs the explicitly configured LLVM verifier on the
// emitted module. Failure or absence leaves LLVMValidated=false with a
// truthful validation note; it never promotes a textual preview to verified.
func (c *Compiler) applyLLVMValidation(ctx context.Context, s *CircuitSummary) {
	if c == nil || s == nil || strings.TrimSpace(c.LLVMVerifierPath) == "" || strings.TrimSpace(s.LLVMIR) == "" {
		return
	}
	verifierBin, verr := validateLLVMVerifierPath(c.LLVMVerifierPath)
	if verr != nil {
		s.LLVMValidated = false
		s.Validation = "LLVM verifier refused: " + verr.Error()
		return
	}
	vctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	base := strings.ToLower(filepath.Base(c.LLVMVerifierPath))
	if strings.HasPrefix(base, "llvm-as") {
		tmp, err := os.CreateTemp("", "kubona-qir-*.bc")
		if err != nil {
			s.Validation = "LLVM bitcode validation unavailable: " + err.Error()
			return
		}
		path := tmp.Name()
		_ = tmp.Close()
		defer func() { _ = os.Remove(path) }()
		cmd := exec.CommandContext(vctx, verifierBin, "-o", path, "-")
		cmd.Stdin = strings.NewReader(s.LLVMIR)
		out, err := cmd.CombinedOutput()
		if err != nil && strings.Contains(strings.ToLower(string(out)), "typed pointer") {
			// LLVM 17+ removed typed pointers (%Qubit*, %Result*); retry once
			// with opaque ptr syntax matching qir-core --opaque-pointers.
			opaqueIR := strings.ReplaceAll(strings.ReplaceAll(s.LLVMIR, "%Qubit*", "ptr"), "%Result*", "ptr")
			retry := exec.CommandContext(vctx, verifierBin, "-o", path, "-")
			retry.Stdin = strings.NewReader(opaqueIR)
			out, err = retry.CombinedOutput()
		}
		if err != nil {
			msg := strings.TrimSpace(string(out))
			if len(msg) > 240 {
				msg = msg[:240]
			}
			s.LLVMValidated = false
			s.Validation = "llvm-as rejected module: " + err.Error() + " " + msg
			return
		}
		raw, rerr := os.ReadFile(path)
		if rerr != nil || len(raw) == 0 {
			s.LLVMValidated = false
			s.Validation = "llvm-as produced no bitcode"
			return
		}
		sum := kcrypto.HashSHA256(raw)
		s.LLVMBitcodeSHA256 = hex.EncodeToString(sum[:])
		s.LLVMValidated = true
		if s.PreviewEstimate {
			s.Validation = "llvm-as validated bitcode; circuit metrics remain source-parsed fallback estimates"
		} else {
			s.Validation = "llvm-as validated LLVM bitcode"
		}
		return
	}
	cmd := exec.CommandContext(vctx, verifierBin, "-passes=verify", "-disable-output", "-")
	cmd.Stdin = strings.NewReader(s.LLVMIR)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if len(msg) > 240 {
			msg = msg[:240]
		}
		s.LLVMValidated = false
		s.Validation = "LLVM verifier rejected module: " + err.Error() + " " + msg
		return
	}
	s.LLVMValidated = true
	if s.PreviewEstimate {
		s.Validation = "LLVM verifier accepted module; circuit metrics remain source-parsed fallback estimates"
	} else {
		s.Validation = "LLVM verifier accepted module"
	}
}

func (c *Compiler) binaryCandidates() []string {
	seen := map[string]bool{}
	var out []string
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		if abs, err := filepath.Abs(p); err == nil && !seen[abs] {
			seen[abs] = true
			out = append(out, abs)
		}
	}
	if envBin := os.Getenv("KUBONA_QIR_CORE_BIN"); envBin != "" {
		add(envBin)
	}
	add(c.QIRCoreBinaryPath)
	if exePath, err := os.Executable(); err == nil && exePath != "" {
		exeDir := filepath.Dir(exePath)
		add(filepath.Join(exeDir, "qir-core"))
		add(filepath.Join(exeDir, "../crates/qir-core/target/release/qir-core"))
		add(filepath.Join(exeDir, "../../crates/qir-core/target/release/qir-core"))
	}
	add("../crates/qir-core/target/release/qir-core")
	add("../../crates/qir-core/target/release/qir-core")
	add("platform/crates/qir-core/target/release/qir-core")
	return out
}

var qasmVersionRe = regexp.MustCompile(`(?i)OPENQASM\s+([0-9]+(?:\.[0-9]+)?)`)

// validateQASMVersion accepts the supported OpenQASM 2.0 surface and the
// bounded OpenQASM 3.0 subset parsed by both the Rust and Go frontends. Any
// other explicit version refuses typed rather than being silently treated as
// QASM 2.
func validateQASMVersion(qasm string) error {
	for _, m := range qasmVersionRe.FindAllStringSubmatch(qasm, -1) {
		v := m[1]
		if v != "2.0" && v != "3.0" {
			return fmt.Errorf("unsupported_version: OpenQASM %s is not supported (supported: 2.0, 3.0 subset): refusing", v)
		}
	}
	return nil
}

// LowerToLLVM lowers OpenQASM to QIR BaseProfile LLVM IR
func (c *Compiler) LowerToLLVM(qasm string) (string, error) {
	if strings.TrimSpace(qasm) == "" {
		return "", errors.New("empty QASM input")
	}
	if err := validateQASMVersion(qasm); err != nil {
		return "", err
	}

	// Try executing native Rust qir-core binary if available
	candidates := c.binaryCandidates()

	for _, abs := range candidates {
		// W1.9: hung compiler binaries used to hang the API with them.
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		cmd := exec.CommandContext(ctx, abs, "--llvm")
		cmd.Stdin = strings.NewReader(qasm)
		var out bytes.Buffer
		cmd.Stdout = &out
		err := cmd.Run()
		cancel()
		if err == nil && out.Len() > 0 {
			return out.String(), nil
		}
	}

	// Native pure Go BaseProfile lowerer fallback
	return c.nativeLower(qasm)
}

// Analyze returns structured circuit summary metrics
func (c *Compiler) Analyze(qasm string) (*CircuitSummary, error) {
	if err := validateQASMVersion(qasm); err != nil {
		return nil, err
	}
	candidates := c.binaryCandidates()

	for _, abs := range candidates {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		cmd := exec.CommandContext(ctx, abs, "--json")
		cmd.Stdin = strings.NewReader(qasm)
		var out bytes.Buffer
		cmd.Stdout = &out
		runErr := cmd.Run()
		cancel()
		if runErr == nil && out.Len() > 0 {
			var raw struct {
				InstructionCount int    `json:"instruction_count"`
				QubitAllocations int    `json:"qubit_allocations"`
				GateDepth        int    `json:"gate_depth"`
				SingleQubitGates int    `json:"single_qubit_gates"`
				TwoQubitGates    int    `json:"two_qubit_gates"`
				TotalGates       int    `json:"total_gates"`
				QIR              string `json:"qir"`
			}
			if err := json.Unmarshal(out.Bytes(), &raw); err == nil && (raw.QubitAllocations > 0 || raw.TotalGates > 0) {
				llvm := raw.QIR
				if strings.TrimSpace(llvm) == "" {
					llvm, _ = c.LowerToLLVM(qasm)
				}
				summary := &CircuitSummary{
					NumQubits: raw.QubitAllocations,
					Depth:     raw.GateDepth,
					GateCount: raw.TotalGates,
					// W1.9: qir-core emits no T-count — parsed from
					// source on both paths (t/tdg statements), never 0
					// by default (QEC consumed the fabricated zero).
					TCount:           countTStatements(qasm),
					QIRProfile:       "BaseProfile",
					LLVMIR:           llvm,
					CompilerUsed:     "rust-qir-core",
					FallbackEstimate: false,
					PreviewEstimate:  false,
					LLVMValidated:    false,
					Validation:       "rust-qir-core textual QIR preview (not LLVM-verified)",
				}
				c.applyLLVMValidation(context.Background(), summary)
				return summary, nil
			}
		}
	}

	// Pure Go fallback parser
	parsed, err := parseProgram(qasm)
	if err != nil {
		return nil, err
	}

	llvm, err := c.nativeLower(qasm)
	if err != nil {
		return nil, err
	}

	summary := &CircuitSummary{
		NumQubits:        parsed.numQubits,
		Depth:            parsed.gateCount,
		GateCount:        parsed.gateCount,
		TCount:           parsed.tCount,
		QIRProfile:       "CustomProfile-Estimate",
		LLVMIR:           llvm,
		CompilerUsed:     "go-fallback-estimate",
		FallbackEstimate: true,
		PreviewEstimate:  true,
		LLVMValidated:    false,
		Validation:       "unvalidated Go preview estimate (no Rust qir-core or LLVM verifier executed)",
	}
	c.applyLLVMValidation(context.Background(), summary)
	return summary, nil
}

// Closed lowered set (W1.9): the Go fallback lowers exactly these gates.
// Anything else refuses with the gate named — the old code silently dropped
// every non-h/cx gate while claiming BaseProfile. Use the rust core for
// full QASM. sdg/tdg decompose to S³/T⁷ (verified identities, standard
// intrinsics only — no s_adj/t_adj gamble); swap is 3×CNOT.
type parsedOp struct {
	name   string
	angle  float64
	qubits []int
	cbit   int
}

// parsedProgram is the single structural parse both Analyze (counts) and
// nativeLower (emission) consume — one parser, never two that rot apart.
type parsedProgram struct {
	numQubits int
	gateCount int
	tCount    int
	ops       []parsedOp
}

// tGateRe matches literal t/tdg statements for source T-counting.
var tGateRe = regexp.MustCompile(`(?m)^\s*(t|tdg)\s+`)

// countTStatements counts literal t/tdg gates in source (both Analyze
// paths — qir-core emits no T-count, and defaulting 0 fabricated it).
func countTStatements(qasm string) int {
	return len(tGateRe.FindAllString(qasm, -1))
}

var (
	qregRe       = regexp.MustCompile(`qreg\s+(\w+)\[(\d+)\]`)
	qasm3QubitRe = regexp.MustCompile(`qubit(?:\[(\d+)\])?\s+(\w+)`)
	qubitRe      = regexp.MustCompile(`(\w+)\[(\d+)\]`)
	// gateRe splits one statement into name, parenthesized params, operands.
	gateRe = regexp.MustCompile(`^([a-zA-Z_][a-zA-Z0-9_]*)\s*(\(([^)]*)\))?\s*(.*?)\s*;?\s*$`)
	// angleRe parses rotation angles: decimals or pi multiples (pi, pi/2,
	// -pi/4, 2*pi). Anything else refuses — angles are never guessed.
	angleRe = regexp.MustCompile(`^([+-]?)\s*(?:(\d+(?:\.\d+)?)\s*\*?\s*)?pi(?:\s*/\s*(\d+(?:\.\d+)?))?$`)
)

// parseAngle parses a rotation parameter into radians.
func parseAngle(raw string) (float64, error) {
	raw = strings.TrimSpace(raw)
	if f, err := strconv.ParseFloat(raw, 64); err == nil {
		return f, nil
	}
	m := angleRe.FindStringSubmatch(raw)
	if m == nil {
		return 0, fmt.Errorf("unparseable angle %q: refusing (angles are never guessed)", raw)
	}
	sign := 1.0
	if m[1] == "-" {
		sign = -1.0
	}
	mult := 1.0
	if m[2] != "" {
		mult, _ = strconv.ParseFloat(m[2], 64)
	}
	div := 1.0
	if m[3] != "" {
		div, _ = strconv.ParseFloat(m[3], 64)
		if div == 0 {
			return 0, fmt.Errorf("zero divisor in angle %q", raw)
		}
	}
	return sign * mult * math.Pi / div, nil
}

// parseProgram structurally parses QASM once for the Go fallback: register
// map (multi-qreg via offsets), validated indices, per-gate classification.
func parseProgram(qasm string) (*parsedProgram, error) {
	statements, err := qasmStatements(qasm)
	if err != nil {
		return nil, err
	}
	regWidth := map[string]int{}
	regOffset := map[string]int{}
	cregWidth := map[string]int{}
	cregOffset := map[string]int{}
	classicalBits := 0
	total := 0
	for _, line := range statements {
		if name, n, ok, err := parseClassicalRegister(line); err != nil {
			return nil, err
		} else if ok {
			if _, dup := cregWidth[name]; dup {
				return nil, fmt.Errorf("duplicate classical register %q", name)
			}
			cregWidth[name] = n
			cregOffset[name] = classicalBits
			classicalBits += n
			continue
		}
		if matches := qregRe.FindStringSubmatch(line); len(matches) > 2 {
			n, _ := strconv.Atoi(matches[2])
			if n <= 0 {
				return nil, fmt.Errorf("invalid register width in %q", line)
			}
			if _, dup := regWidth[matches[1]]; dup {
				return nil, fmt.Errorf("duplicate register %q", matches[1])
			}
			regWidth[matches[1]] = n
			regOffset[matches[1]] = total
			total += n
		} else if matches := qasm3QubitRe.FindStringSubmatch(line); len(matches) > 2 {
			n := 1
			if matches[1] != "" {
				n, _ = strconv.Atoi(matches[1])
			}
			regName := matches[2]
			if n <= 0 {
				return nil, fmt.Errorf("invalid register width in %q", line)
			}
			if _, dup := regWidth[regName]; dup {
				return nil, fmt.Errorf("duplicate register %q", regName)
			}
			regWidth[regName] = n
			regOffset[regName] = total
			total += n
		}
	}
	if total == 0 {
		return nil, fmt.Errorf("no qubit register declared: refusing to invent qubits")
	}
	pp := &parsedProgram{numQubits: total}
	cref := func(tok string) (name string, idx int, whole bool, err error) {
		tok = strings.TrimSpace(tok)
		if m := qubitRe.FindStringSubmatch(tok); m != nil {
			idx, _ = strconv.Atoi(m[2])
			return m[1], idx, false, nil
		}
		if tok == "" {
			return "", 0, false, fmt.Errorf("empty classical operand")
		}
		return tok, 0, true, nil
	}
	qidx := func(tok string) (int, error) {
		m := qubitRe.FindStringSubmatch(strings.TrimSpace(tok))
		if m == nil {
			return 0, fmt.Errorf("bad qubit operand %q", tok)
		}
		w, ok := regWidth[m[1]]
		if !ok {
			return 0, fmt.Errorf("qubit register %q not declared", m[1])
		}
		i, _ := strconv.Atoi(m[2])
		if i < 0 || i >= w {
			return 0, fmt.Errorf("qubit index %d out of range for %s[%d]", i, m[1], w)
		}
		return regOffset[m[1]] + i, nil
	}
	for _, line := range statements {
		if line == "" || isQASMDirective(line) {
			continue
		}
		m := gateRe.FindStringSubmatch(line)
		if m == nil {
			return nil, fmt.Errorf("unparseable statement %q: refusing", line)
		}
		name := strings.ToLower(m[1])
		var operands []string
		if strings.TrimSpace(m[4]) != "" {
			for _, o := range strings.Split(m[4], ",") {
				operands = append(operands, strings.TrimSpace(o))
			}
		}
		get := func(i int) (int, error) {
			if i >= len(operands) {
				return 0, fmt.Errorf("gate %q takes more operands (%d given)", name, len(operands))
			}
			return qidx(operands[i])
		}
		oneQubit := func() (int, error) {
			if len(operands) != 1 {
				return 0, fmt.Errorf("gate %q takes 1 qubit, got %d", name, len(operands))
			}
			return get(0)
		}
		twoQubit := func() (int, int, error) {
			if len(operands) != 2 {
				return 0, 0, fmt.Errorf("gate %q takes 2 qubits, got %d", name, len(operands))
			}
			a, err := get(0)
			if err != nil {
				return 0, 0, err
			}
			b, err := get(1)
			if err != nil {
				return 0, 0, err
			}
			return a, b, nil
		}
		switch name {
		case "h", "x", "y", "z", "s", "t":
			i, err := oneQubit()
			if err != nil {
				return nil, err
			}
			pp.ops = append(pp.ops, parsedOp{name: name, qubits: []int{i}})
		case "sdg":
			i, err := oneQubit()
			if err != nil {
				return nil, err
			}
			for k := 0; k < 3; k++ {
				pp.ops = append(pp.ops, parsedOp{name: "s", qubits: []int{i}})
			}
		case "tdg":
			i, err := oneQubit()
			if err != nil {
				return nil, err
			}
			for k := 0; k < 7; k++ {
				pp.ops = append(pp.ops, parsedOp{name: "t", qubits: []int{i}})
			}
		case "id":
			if _, err := oneQubit(); err != nil {
				return nil, err
			}
			pp.ops = append(pp.ops, parsedOp{name: "id"})
		case "rx", "ry", "rz":
			if strings.TrimSpace(m[3]) == "" {
				return nil, fmt.Errorf("gate %q takes an angle + 1 qubit", name)
			}
			ang, err := parseAngle(m[3])
			if err != nil {
				return nil, err
			}
			i, err := oneQubit()
			if err != nil {
				return nil, err
			}
			pp.ops = append(pp.ops, parsedOp{name: name, angle: ang, qubits: []int{i}})
		case "cx", "cz":
			a, b, err := twoQubit()
			if err != nil {
				return nil, err
			}
			pp.ops = append(pp.ops, parsedOp{name: name, qubits: []int{a, b}})
		case "swap":
			a, b, err := twoQubit()
			if err != nil {
				return nil, err
			}
			pp.ops = append(pp.ops, parsedOp{name: "cx", qubits: []int{a, b}},
				parsedOp{name: "cx", qubits: []int{b, a}},
				parsedOp{name: "cx", qubits: []int{a, b}})
		case "reset":
			i, err := oneQubit()
			if err != nil {
				return nil, err
			}
			pp.ops = append(pp.ops, parsedOp{name: "reset", qubits: []int{i}})
		case "measure":
			// measure q[i] -> c[j], or the whole-register form
			// measure q -> c expanded one qubit/bit at a time. Both sides
			// are validated; classical-bit threading is real here.
			if len(operands) != 1 {
				return nil, fmt.Errorf("measure takes q[i] -> c[j], got %q", line)
			}
			parts := strings.Split(operands[0], "->")
			if len(parts) != 2 {
				return nil, fmt.Errorf("measure takes q[i] -> c[j], got %q", line)
			}
			qname, qidxValue, qWhole, qerr := cref(parts[0])
			if qerr != nil {
				return nil, qerr
			}
			cname, cidxValue, cWhole, cerr := cref(parts[1])
			if cerr != nil {
				return nil, cerr
			}
			if qWhole != cWhole {
				return nil, fmt.Errorf("measure must address two whole registers or two indexed bits in %q", line)
			}
			if qWhole {
				qw, qok := regWidth[qname]
				cw, cok := cregWidth[cname]
				if !qok {
					return nil, fmt.Errorf("qubit register %q not declared", qname)
				}
				if !cok {
					return nil, fmt.Errorf("classical register %q not declared", cname)
				}
				if qw != cw {
					return nil, fmt.Errorf("measure register widths differ: %s[%d] and %s[%d]", qname, qw, cname, cw)
				}
				for i := 0; i < qw; i++ {
					pp.ops = append(pp.ops, parsedOp{name: "measure", qubits: []int{regOffset[qname] + i}, cbit: cregOffset[cname] + i})
				}
				pp.gateCount += qw
				continue
			} else {
				if qidxValue < 0 || qidxValue >= regWidth[qname] {
					return nil, fmt.Errorf("qubit index %d out of range for %s[%d]", qidxValue, qname, regWidth[qname])
				}
				if cidxValue < 0 || cidxValue >= cregWidth[cname] {
					return nil, fmt.Errorf("classical index %d out of range for %s[%d]", cidxValue, cname, cregWidth[cname])
				}
				pp.ops = append(pp.ops, parsedOp{name: "measure", qubits: []int{regOffset[qname] + qidxValue}, cbit: cregOffset[cname] + cidxValue})
			}
		default:
			return nil, fmt.Errorf("gate %q is outside the Go fallback set (h,x,y,z,s,sdg,t,tdg,id,rx,ry,rz,cx,cz,swap,reset,measure): use the rust core for full QASM", name)
		}
		pp.gateCount++
		if name == "t" || name == "tdg" {
			pp.tCount++
		}
	}
	return pp, nil
}

var cregRe = regexp.MustCompile(`creg\s+(\w+)\[(\d+)\]`)

// parseClassicalRegister recognizes QASM2 `creg c[n]` and QASM3 `bit[n] c`.
func parseClassicalRegister(line string) (string, int, bool, error) {
	line = strings.TrimSpace(line)
	if m := cregRe.FindStringSubmatch(line); m != nil {
		n, _ := strconv.Atoi(m[2])
		if n <= 0 {
			return "", 0, false, fmt.Errorf("invalid classical register width in %q", line)
		}
		return m[1], n, true, nil
	}
	lower := strings.ToLower(line)
	if !strings.HasPrefix(lower, "bit") {
		return "", 0, false, nil
	}
	rest := strings.TrimSpace(line[3:])
	if !strings.HasPrefix(rest, "[") {
		return "", 0, false, nil
	}
	end := strings.Index(rest, "]")
	if end < 0 {
		return "", 0, false, fmt.Errorf("malformed bit declaration %q", line)
	}
	n, err := strconv.Atoi(strings.TrimSpace(rest[1:end]))
	if err != nil || n <= 0 {
		return "", 0, false, fmt.Errorf("invalid bit register width in %q", line)
	}
	name := strings.TrimSpace(rest[end+1:])
	if name == "" {
		return "", 0, false, fmt.Errorf("bit register name is empty in %q", line)
	}
	return name, n, true, nil
}

// qasmStatements strips line comments and splits the program into
// semicolon-terminated statements. Newlines are not statement boundaries in
// QASM: a valid one-line program must parse the same as its expanded form.
func qasmStatements(qasm string) ([]string, error) {
	var b strings.Builder
	for _, line := range strings.Split(qasm, "\n") {
		line = stripQASMComment(line)
		if line == "" {
			continue
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	joined := b.String()
	var out []string
	start := 0
	for i, r := range joined {
		if r != ';' {
			continue
		}
		if statement := strings.TrimSpace(joined[start:i]); statement != "" {
			out = append(out, statement)
		}
		start = i + 1
	}
	if tail := strings.TrimSpace(joined[start:]); tail != "" {
		return nil, fmt.Errorf("missing ';' in %q", tail)
	}
	return out, nil
}

func isQASMDirective(line string) bool {
	lower := strings.ToLower(line)
	for _, prefix := range []string{"openqasm", "include", "qreg", "creg", "barrier", "qubit", "bit"} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

// stripQASMComment removes // comments (block comments refuse elsewhere).
func stripQASMComment(line string) string {
	if i := strings.Index(line, "//"); i >= 0 {
		line = line[:i]
	}
	return strings.TrimSpace(line)
}

func (c *Compiler) nativeLower(qasm string) (string, error) {
	// Lower through the single structural parse: every op validated there,
	// so emission cannot silently drop semantics (W1.9).
	pp, err := parseProgram(qasm)
	if err != nil {
		return "", err
	}
	var sb strings.Builder
	sb.WriteString("; ModuleID = 'kubona_qir_module'\n")
	sb.WriteString("source_filename = \"circuit.qasm\"\n\n")
	sb.WriteString("%Qubit = type opaque\n")
	sb.WriteString("%Result = type opaque\n\n")
	// Declared intrinsics cover the whole closed lowered set — every
	// emitted call resolves (the old header declared rz/mz but emitted
	// only h/cnot, and any other gate vanished silently).
	for _, decl := range []string{
		"declare void @__quantum__qis__h__body(%Qubit*)",
		"declare void @__quantum__qis__x__body(%Qubit*)",
		"declare void @__quantum__qis__y__body(%Qubit*)",
		"declare void @__quantum__qis__z__body(%Qubit*)",
		"declare void @__quantum__qis__s__body(%Qubit*)",
		"declare void @__quantum__qis__t__body(%Qubit*)",
		"declare void @__quantum__qis__rx__body(double, %Qubit*)",
		"declare void @__quantum__qis__ry__body(double, %Qubit*)",
		"declare void @__quantum__qis__rz__body(double, %Qubit*)",
		"declare void @__quantum__qis__cnot__body(%Qubit*, %Qubit*)",
		"declare void @__quantum__qis__cz__body(%Qubit*, %Qubit*)",
		"declare void @__quantum__qis__reset__body(%Qubit*)",
		"declare void @__quantum__qis__mz__body(%Qubit*, %Result*)",
		"declare void @__quantum__rt__array_record_output(i64, i8*)",
	} {
		sb.WriteString(decl + "\n")
	}
	sb.WriteString("\ndefine void @main() #0 {\nentry:\n")
	q := func(i int) string {
		return fmt.Sprintf("%%Qubit* inttoptr (i64 %d to %%Qubit*)", i)
	}
	r := func(i int) string {
		return fmt.Sprintf("%%Result* inttoptr (i64 %d to %%Result*)", i)
	}
	for _, o := range pp.ops {
		switch o.name {
		case "h", "x", "y", "z", "s", "t":
			sb.WriteString(fmt.Sprintf("  call void @__quantum__qis__%s__body(%s)\n", o.name, q(o.qubits[0])))
		case "rx", "ry", "rz":
			sb.WriteString(fmt.Sprintf("  call void @__quantum__qis__%s__body(double %v, %s)\n", o.name, strconv.FormatFloat(o.angle, 'g', -1, 64), q(o.qubits[0])))
		case "cx":
			sb.WriteString(fmt.Sprintf("  call void @__quantum__qis__cnot__body(%s, %s)\n", q(o.qubits[0]), q(o.qubits[1])))
		case "cz":
			sb.WriteString(fmt.Sprintf("  call void @__quantum__qis__cz__body(%s, %s)\n", q(o.qubits[0]), q(o.qubits[1])))
		case "reset":
			sb.WriteString(fmt.Sprintf("  call void @__quantum__qis__reset__body(%s)\n", q(o.qubits[0])))
		case "measure":
			sb.WriteString(fmt.Sprintf("  call void @__quantum__qis__mz__body(%s, %s)\n", q(o.qubits[0]), r(o.cbit)))
		case "id":
			// identity: validated, counted, no emission.
		}
	}
	sb.WriteString("  ret void\n}\n\n")
	sb.WriteString(fmt.Sprintf("attributes #0 = { \"qir_profiles\"=\"custom\" \"required_num_qubits\"=\"%d\" }\n", pp.numQubits))
	return sb.String(), nil
}
