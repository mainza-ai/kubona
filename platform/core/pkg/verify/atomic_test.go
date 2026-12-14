package verify

import "testing"

func TestDecomposeAtomicClaimsFlagsUnsupportedProse(t *testing.T) {
	prose := `
Givens ISA-RZ CDR achieved 0.82 mHa error on ibm_fez simulator stress.
Our method outperforms all surface codes by 99.9% on real 1000-qubit hardware.
`
	facts := []string{
		"Givens ISA-RZ CDR achieved 0.82 mHa error on ibm_fez simulator stress run.",
	}
	rep := DecomposeAtomicClaims(prose, facts)
	if rep.Total != 2 {
		t.Fatalf("expected 2 atomic claims, got %+v", rep)
	}
	if rep.Grounded != 1 || rep.Unsupported != 1 {
		t.Fatalf("expected 1 grounded and 1 unsupported claim, got %+v", rep)
	}
	if !rep.Claims[0].Grounded {
		t.Fatalf("expected first claim grounded: %+v", rep.Claims[0])
	}
	if rep.Claims[1].Grounded {
		t.Fatalf("expected fabricated comparative claim flagged unsupported: %+v", rep.Claims[1])
	}
}

func TestDecomposeAtomicClaimsIgnoresLaTeXEnvironmentBrackets(t *testing.T) {
	tex := `
\begin{table*}[htbp]
\centering
\toprule
\includegraphics[width=\linewidth]{figures/fig_energy_benchmark.png}
\bottomrule
\end{table*}
\begin{figure}[t]
\end{figure}
`
	rep := DecomposeAtomicClaims(tex, nil)
	if rep.Total != 0 {
		t.Fatalf("expected 0 claims from LaTeX structural directives/options, got %+v", rep)
	}
}
