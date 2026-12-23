package qir

import (
	"os"
	"strings"
	"testing"
)

func TestQIRCompilerLowerToLLVM(t *testing.T) {
	c := NewCompiler()
	qasm := `OPENQASM 2.0;
include "qelib1.inc";
qreg q[2];
creg c[2];
h q[0];
cx q[0], q[1];
`
	llvm, err := c.LowerToLLVM(qasm)
	if err != nil {
		t.Fatalf("LowerToLLVM failed: %v", err)
	}

	if !strings.Contains(llvm, "@__quantum__qis__h__body") {
		t.Errorf("expected @__quantum__qis__h__body in LLVM IR, got:\n%s", llvm)
	}
	if !strings.Contains(llvm, "@__quantum__qis__cnot__body") {
		t.Errorf("expected @__quantum__qis__cnot__body in LLVM IR, got:\n%s", llvm)
	}
}

func TestQIRCompilerAnalyze(t *testing.T) {
	c := NewCompiler()
	qasm := `OPENQASM 2.0;
include "qelib1.inc";
qreg q[3];
h q[0];
cx q[0], q[1];
t q[2];
`
	summary, err := c.Analyze(qasm)
	if err != nil {
		t.Fatalf("Analyze failed: %v", err)
	}

	if summary.NumQubits < 2 {
		t.Errorf("expected at least 2 qubits, got %d", summary.NumQubits)
	}
	if summary.GateCount == 0 {
		t.Errorf("expected gate count > 0")
	}
	if !strings.HasPrefix(summary.QIRProfile, "CustomProfile") {
		t.Errorf("expected BaseProfile dialect target, got %s", summary.QIRProfile)
	}
	if summary.CompilerUsed == "" {
		t.Errorf("compiler backend must be labeled, got empty CompilerUsed")
	}
}

func TestQIRCompilerFallbackIsLabeled(t *testing.T) {
	c := &Compiler{QIRCoreBinaryPath: "/nonexistent/qir-core-test-binary"}
	qasm := `OPENQASM 2.0;
include "qelib1.inc";
qreg q[4];
h q[0];
cx q[0], q[1];
`
	summary, err := c.Analyze(qasm)
	if err != nil {
		t.Fatalf("Analyze failed: %v", err)
	}
	if !summary.FallbackEstimate || summary.CompilerUsed != "go-fallback-estimate" {
		t.Errorf("fallback must be labeled: %+v", summary)
	}
	if summary.NumQubits != 4 {
		t.Errorf("fallback must report declared register width, got %d", summary.NumQubits)
	}
	llvm, err := c.LowerToLLVM(qasm)
	if err != nil {
		t.Fatalf("LowerToLLVM failed: %v", err)
	}
	if !strings.Contains(llvm, `"required_num_qubits"="4"`) {
		t.Errorf("fallback IR must carry the declared qubit count, got:\n%s", llvm)
	}
}

func TestQIRCompilerOpenQASM3(t *testing.T) {
	c := NewCompiler()
	qasm := `OPENQASM 3.0;
qubit[3] q;
bit[3] c;
h q[0];
cx q[0], q[1];
reset q[0];
measure q[0] -> c[0];
`
	summary, err := c.Analyze(qasm)
	if err != nil {
		t.Fatalf("Analyze failed for OpenQASM 3.0: %v", err)
	}
	if summary.NumQubits != 3 {
		t.Errorf("expected 3 qubits, got %d", summary.NumQubits)
	}
	if summary.GateCount < 3 {
		t.Errorf("expected at least 3 gates, got %d", summary.GateCount)
	}
	llvm, err := c.LowerToLLVM(qasm)
	if err != nil {
		t.Fatalf("LowerToLLVM failed for OpenQASM 3.0: %v", err)
	}
	if !strings.Contains(llvm, "reset") {
		t.Errorf("expected reset instruction in LLVM IR, got:\n%s", llvm)
	}
}

// W1.9: the closed set lowers fully; anything outside refuses (never
// silently dropped); T-count is source-parsed; qubit counts are declared,
// never invented.
func TestQIRFallbackClosedSet(t *testing.T) {
	c := &Compiler{QIRCoreBinaryPath: "/nonexistent/qir-core-test-binary"}
	qasm := `OPENQASM 2.0;
include "qelib1.inc";
qreg q[2];
creg c[2];
h q[0];
x q[1];
rx(pi/2) q[0];
cz q[0], q[1];
swap q[0], q[1];
t q[0];
tdg q[1];
reset q[0];
measure q[0] -> c[0];
`
	summary, err := c.Analyze(qasm)
	if err != nil {
		t.Fatalf("closed-set analyze: %v", err)
	}
	if summary.GateCount != 9 {
		t.Fatalf("gate count must cover all 9 statements, got %d", summary.GateCount)
	}
	if summary.TCount != 2 {
		t.Fatalf("T-count must parse t+tdg, got %d", summary.TCount)
	}
	llvm, err := c.LowerToLLVM(qasm)
	if err != nil {
		t.Fatalf("closed-set lower: %v", err)
	}
	for _, want := range []string{"__quantum__qis__x__body", "__quantum__qis__rx__body",
		"__quantum__qis__cz__body", "__quantum__qis__cnot__body",
		"__quantum__qis__reset__body", "__quantum__qis__mz__body"} {
		if !strings.Contains(llvm, want) {
			t.Errorf("IR must declare+emit %s", want)
		}
	}
	// Every emitted call resolves: no call without a declare.
	declares := map[string]bool{}
	calls := map[string]bool{}
	for _, line := range strings.Split(llvm, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "declare ") {
			declares[line] = true
		}
		if strings.HasPrefix(line, "call ") {
			start := strings.Index(line, "@")
			end := strings.Index(line, "(")
			if start >= 0 && end > start {
				calls[line[start:end]] = true
			}
		}
	}
	for callee := range calls {
		found := false
		for d := range declares {
			if strings.Contains(d, callee) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("emitted call %s has no declare", callee)
		}
	}
}

func TestQIRFallbackRefusals(t *testing.T) {
	c := &Compiler{QIRCoreBinaryPath: "/nonexistent/qir-core-test-binary"}
	for _, tc := range []struct {
		name string
		qasm string
	}{
		{"u-gate", "OPENQASM 2.0;\nqreg q[1];\nu1(0.5) q[0];\n"},
		{"ch-gate", "OPENQASM 2.0;\nqreg q[2];\nch q[0], q[1];\n"},
		{"no-register", "OPENQASM 2.0;\nh q[0];\n"},
		{"bad-index", "OPENQASM 2.0;\nqreg q[1];\nh q[5];\n"},
		{"bad-angle", "OPENQASM 2.0;\nqreg q[1];\nrx(bogus) q[0];\n"},
	} {
		if _, err := c.Analyze(tc.qasm); err == nil {
			t.Errorf("%s must refuse", tc.name)
		}
		if _, err := c.LowerToLLVM(tc.qasm); err == nil {
			t.Errorf("%s lowering must refuse", tc.name)
		}
	}
}

func TestQIRFallbackOneLineAndWholeRegisterMeasure(t *testing.T) {
	c := &Compiler{QIRCoreBinaryPath: "/nonexistent/qir-core-test-binary"}
	qasm := `OPENQASM 2.0; include "qelib1.inc"; qreg q[2]; creg c[2]; h q[0]; cx q[0],q[1]; measure q -> c;`
	summary, err := c.Analyze(qasm)
	if err != nil {
		t.Fatalf("one-line analyze: %v", err)
	}
	if summary.NumQubits != 2 || summary.GateCount != 4 {
		t.Fatalf("one-line summary = %+v, want 2 qubits / 4 gates", summary)
	}
	llvm, err := c.LowerToLLVM(qasm)
	if err != nil {
		t.Fatalf("one-line lower: %v", err)
	}
	if strings.Count(llvm, "__quantum__qis__mz__body") < 2 {
		t.Errorf("whole-register measure must expand to two mz calls, got:\n%s", llvm)
	}
}

func TestQIRFallbackMultiRegisterOffsets(t *testing.T) {
	c := &Compiler{QIRCoreBinaryPath: "/nonexistent/qir-core-test-binary"}
	qasm := `qreg a[2];
qreg b[3];
h a[1];
h b[0];
`
	summary, err := c.Analyze(qasm)
	if err != nil {
		t.Fatalf("multi-register analyze: %v", err)
	}
	if summary.NumQubits != 5 || summary.GateCount != 2 {
		t.Fatalf("multi-register summary = %+v, want 5 qubits / 2 gates", summary)
	}
	llvm, err := c.LowerToLLVM(qasm)
	if err != nil {
		t.Fatalf("multi-register lower: %v", err)
	}
	if !strings.Contains(llvm, "i64 2 to %Qubit*") {
		t.Errorf("b[0] must lower to global qubit 2, got:\n%s", llvm)
	}
}

func TestQIRPreviewMetadataAndVersionRefusal(t *testing.T) {
	c := &Compiler{QIRCoreBinaryPath: "/nonexistent/qir-core-test-binary"}
	summary, err := c.Analyze("OPENQASM 2.0; qreg q[2]; creg c[2]; h q[0]; cx q[0], q[1]; measure q -> c;")
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	if summary.CompilerUsed != "go-fallback-estimate" || !summary.FallbackEstimate || !summary.PreviewEstimate || summary.LLVMValidated || summary.Validation == "" {
		t.Fatalf("fallback must be explicitly labeled as unvalidated preview: %+v", summary)
	}
	for _, bad := range []string{
		"OPENQASM 4.0; qreg q[1]; h q[0];",
		"OPENQASM 3.1; qubit[1] q; h q[0];",
		// QASM3 control-flow/opaque definitions outside the bounded subset refuse typed.
		"OPENQASM 3.0; qubit[2] q; if (true) { h q[0]; }",
	} {
		if _, err := c.Analyze(bad); err == nil {
			t.Fatalf("unsupported QASM must refuse: %q", bad)
		} else if strings.HasPrefix(bad, "OPENQASM 4") || strings.HasPrefix(bad, "OPENQASM 3.1") {
			if !strings.Contains(err.Error(), "unsupported_version") {
				t.Fatalf("version refusal must be typed: %v", err)
			}
		}
		if _, err := c.LowerToLLVM(bad); err == nil {
			t.Fatalf("unsupported QASM lowering must refuse: %q", bad)
		}
	}
}

func TestQIRExplicitLLVMVerifierValidation(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("KUBONA_LLVM_ALLOWED_DIRS", dir)
	qasm := "OPENQASM 2.0; qreg q[2]; h q[0]; cx q[0], q[1];"
	// opt-style verifier: succeeds only when explicitly configured and allowlisted.
	okScript := dir + "/opt"
	if err := os.WriteFile(okScript, []byte("#!/bin/sh\ncat >/dev/null\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	c := &Compiler{QIRCoreBinaryPath: "/nonexistent/qir-core", LLVMVerifierPath: okScript}
	summary, err := c.Analyze(qasm)
	if err != nil {
		t.Fatal(err)
	}
	if !summary.LLVMValidated || !strings.Contains(summary.Validation, "LLVM verifier accepted") {
		t.Fatalf("configured verifier success must set llvm_validated: %+v", summary)
	}
	if !summary.FallbackEstimate || !summary.PreviewEstimate {
		t.Fatalf("fallback metrics must stay labeled as source-parsed: %+v", summary)
	}
	// Verifier refusal is fail-closed: llvm_validated false + reject note.
	badScript := dir + "/opt-19"
	if err := os.WriteFile(badScript, []byte("#!/bin/sh\ncat >/dev/null\necho rejection >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cBad := &Compiler{QIRCoreBinaryPath: "/nonexistent/qir-core", LLVMVerifierPath: badScript}
	badSummary, err := cBad.Analyze(qasm)
	if err != nil {
		t.Fatal(err)
	}
	if badSummary.LLVMValidated || !strings.Contains(badSummary.Validation, "rejected") {
		t.Fatalf("verifier refusal must stay unvalidated: %+v", badSummary)
	}
	// llvm-as-style verifier emits bitcode and we record its SHA-256.
	asScript := dir + "/llvm-as"
	script := "#!/bin/sh\n# args: -o <path> -\nprintf 'BC\\x00\\x01' > \"$2\"\ncat >/dev/null\nexit 0\n"
	if err := os.WriteFile(asScript, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	cAs := &Compiler{QIRCoreBinaryPath: "/nonexistent/qir-core", LLVMVerifierPath: asScript}
	asSummary, err := cAs.Analyze(qasm)
	if err != nil {
		t.Fatal(err)
	}
	if !asSummary.LLVMValidated || len(asSummary.LLVMBitcodeSHA256) != 64 || !strings.Contains(asSummary.Validation, "llvm-as validated") {
		t.Fatalf("llvm-as bitcode verification not recorded: %+v", asSummary)
	}
	// Arbitrary binary name inside allowed dir must be refused.
	evilScript := dir + "/evil-llvm-as"
	if err := os.WriteFile(evilScript, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	evilSummary, err := (&Compiler{QIRCoreBinaryPath: "/nonexistent/qir-core", LLVMVerifierPath: evilScript}).Analyze(qasm)
	if err != nil {
		t.Fatal(err)
	}
	if evilSummary.LLVMValidated || !strings.Contains(evilSummary.Validation, "not an allowed LLVM verifier binary") {
		t.Fatalf("non-allowlisted binary name must be refused: %+v", evilSummary)
	}
	// Valid binary name outside allowed directories must be refused.
	outsideDir := t.TempDir()
	outsideAs := outsideDir + "/llvm-as"
	if err := os.WriteFile(outsideAs, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	outsideSummary, err := (&Compiler{QIRCoreBinaryPath: "/nonexistent/qir-core", LLVMVerifierPath: outsideAs}).Analyze(qasm)
	if err != nil {
		t.Fatal(err)
	}
	if outsideSummary.LLVMValidated || !strings.Contains(outsideSummary.Validation, "outside allowlist") {
		t.Fatalf("binary outside allowlist must be refused: %+v", outsideSummary)
	}
	// LLVM 17+ opaque-pointer retry: an llvm-as rejecting typed pointers succeeds on retry with opaque ptr.
	opaqueAs := dir + "/llvm-as-19"
	opaqueScript := "#!/bin/sh\nin=$(cat)\nif echo \"$in\" | grep -q '%Qubit\\*'; then echo 'error: typed pointers are no longer supported' >&2; exit 1; fi\nprintf 'BC\\x00\\x13' > \"$2\"\nexit 0\n"
	if err := os.WriteFile(opaqueAs, []byte(opaqueScript), 0o755); err != nil {
		t.Fatal(err)
	}
	opaqueSummary, err := (&Compiler{QIRCoreBinaryPath: "/nonexistent/qir-core", LLVMVerifierPath: opaqueAs}).Analyze(qasm)
	if err != nil {
		t.Fatal(err)
	}
	if !opaqueSummary.LLVMValidated || len(opaqueSummary.LLVMBitcodeSHA256) != 64 {
		t.Fatalf("LLVM 17+ opaque-pointer retry must validate bitcode: %+v", opaqueSummary)
	}
}
