'use client';

import { useEffect, useState } from 'react';
import { Badge } from '@/components/ui/Badge';
import { Button } from '@/components/ui/Button';
import { Select, TextArea } from '@/components/ui/Forms';
import { DiscoveryRigorPanel } from '@/components/surfaces/DiscoveryRigorPanel';
import { ResearchMapPanel } from './ResearchMapPanel';
import {
  fetchAllResearchCapabilities,
  runResearchEvidenceOp,
  type ResearchCapability,
} from '@/lib/research-evidence';

const PRA_PRESETS: Array<{ kind: string; label: string; runtime: 'go' | 'python'; sample: string }> = [
  {
    kind: 'conformal',
    label: 'PRA-01 · Split Conformal Interval (Go)',
    runtime: 'go',
    sample: '{"residuals":[0.12,0.18,0.09,0.21,0.15,0.11,0.14,0.19,0.13,0.16,0.10,0.17,0.12,0.15,0.18,0.11,0.14,0.16,0.13,0.12],"predictions":[0.82],"alpha":0.05}',
  },
  {
    kind: 'selector',
    label: 'PRA-04 · GP-EI Experiment Selector (Go)',
    runtime: 'go',
    sample: '{"observations":[{"x":[0.6],"y":-0.85,"cost":1.0},{"x":[0.74],"y":-0.95,"cost":1.0},{"x":[1.0],"y":-0.80,"cost":1.0}],"candidates":[{"id":"r_068","x":[0.68],"cost":1.0},{"id":"r_075","x":[0.75],"cost":1.0},{"id":"r_085","x":[0.85],"cost":1.0}],"cost_weight":0.1,"maximize":false}',
  },
  {
    kind: 'qec_lab',
    label: 'PRA-16 · QEC Decoder Benchmark Worker (Python gRPC)',
    runtime: 'python',
    sample: '{"distances":[3,5],"rounds":2,"shots":128,"physical_error":0.003,"decoder":"pymatching","seed":7}',
  },
  {
    kind: 'barren_plateau',
    label: 'PRA-19 · Barren Plateau Variance Probe (Python gRPC)',
    runtime: 'python',
    sample: '{"n_qubits":4,"depth":2,"samples":16,"seed":7}',
  },
  {
    kind: 'mitigation',
    label: 'PRA-20 · Frontier QEM Strategy Advisor (Go)',
    runtime: 'go',
    sample: '{"two_qubit_error":0.008,"readout_error":0.02,"drift":0.03,"depth":18}',
  },
  {
    kind: 'mlip',
    label: 'PRA-21 · Equivariant GNN-MLIP Surrogate (Python gRPC)',
    runtime: 'python',
    sample: '{"train_graphs":[{"id":"g_060","coords":[[0,0,0],[0,0,0.6]],"charges":[1,1]},{"id":"g_074","coords":[[0,0,0],[0,0,0.74]],"charges":[1,1]},{"id":"g_100","coords":[[0,0,0],[0,0,1.0]],"charges":[1,1]},{"id":"g_140","coords":[[0,0,0],[0,0,1.4]],"charges":[1,1]}],"train_energies":[-0.86,-0.98,-0.82,-0.71],"candidates":[{"id":"g_080","coords":[[0,0,0],[0,0,0.8]],"charges":[1,1]},{"id":"g_120","coords":[[0,0,0],[0,0,1.2]],"charges":[1,1]}],"top_k":2,"hidden":16}',
  },
  {
    kind: 'symbolic_regression',
    label: 'PRA-23 · Symbolic Regression Discovery (Python gRPC)',
    runtime: 'python',
    sample: '{"x":[0.2,0.4,0.6,0.8,1.0,1.2,1.4,1.6,1.8,2.0],"y":[0.04,0.16,0.36,0.64,1.0,1.44,1.96,2.56,3.24,4.0],"max_terms":3,"threshold":0.05,"holdout":0.25}',
  },
  {
    kind: 'coset_ensemble',
    label: 'F-03 · Coset-Ensemble QEC Decoder (Python gRPC)',
    runtime: 'python',
    sample: '{"distance":3,"rounds":2,"shots":64,"physical_error":0.003,"seed":7}',
  },
  {
    kind: 'mission_blame',
    label: 'F-01 · Blame-Before-Repair Classifier (Python gRPC)',
    runtime: 'python',
    sample: '{"reason":"request timed out after 30s","completed_cleanly":false}',
  },
  {
    kind: 'mcweeny_purify',
    label: 'QEM-RDM · McWeeny 1-RDM Purification (Python gRPC)',
    runtime: 'python',
    sample: '{"mode":"1rdm","rdm1":[[0.95,0.05],[0.05,0.05]],"n_electrons":1}',
  },
];

export function ResearchEvidencePanel({ sessionId }: { sessionId?: string } = {}) {
  const [caps, setCaps] = useState<ResearchCapability[]>([]);
  const [pythonCaps, setPythonCaps] = useState<string[]>([]);
  const [error, setError] = useState('');
  const [selectedKind, setSelectedKind] = useState(PRA_PRESETS[0].kind);
  const [payloadJson, setPayloadJson] = useState(PRA_PRESETS[0].sample);
  const [runBusy, setRunBusy] = useState(false);
  const [runError, setRunError] = useState<string | null>(null);
  const [runOutput, setRunOutput] = useState<Record<string, unknown> | null>(null);

  useEffect(() => {
    let cancelled = false;
    (async () => {
      try {
        const catalog = await fetchAllResearchCapabilities();
        if (!cancelled) {
          setCaps(catalog.go);
          setPythonCaps(catalog.python);
        }
      } catch (e) {
        if (!cancelled) setError(e instanceof Error ? e.message : 'research capability read failed');
      }
    })();
    return () => { cancelled = true; };
  }, []);

  const handlePresetChange = (kind: string) => {
    setSelectedKind(kind);
    const preset = PRA_PRESETS.find((p) => p.kind === kind);
    if (preset) setPayloadJson(preset.sample);
    setRunError(null);
  };

  const handleRun = async () => {
    setRunBusy(true);
    setRunError(null);
    setRunOutput(null);
    try {
      let parsed: Record<string, unknown> = {};
      if (payloadJson.trim()) {
        const raw = JSON.parse(payloadJson) as unknown;
        if (!raw || typeof raw !== 'object' || Array.isArray(raw)) {
          throw new Error('Payload must be a JSON object.');
        }
        parsed = raw as Record<string, unknown>;
      }
      const res = await runResearchEvidenceOp(selectedKind, parsed);
      if (!res.ok) setRunError(res.error);
      else setRunOutput(res.data);
    } catch (e) {
      setRunError(e instanceof Error ? e.message : 'PRA execution failed');
    } finally {
      setRunBusy(false);
    }
  };

  return (
    <section aria-labelledby="research-evidence-title" className="space-y-4">
      <header>
        <h2 id="research-evidence-title" className="text-title font-semibold text-text">Research Evidence</h2>
        <p className="text-body text-muted">
          Backend-measured PRA evidence kernel (Go + gRPC-bridged Python workers). Values are computed
          live with zero QPU spend; this panel never invents a score or a model result.
        </p>
      </header>

      {/* P2 Statistical Rigor & P3 Closed-Loop Discovery Panel (GA-07) */}
      <DiscoveryRigorPanel sessionId={sessionId} />

      {/* Interactive PRA Runner */}
      <div className="rounded-row border border-border bg-card p-3 space-y-2.5" data-testid="research-runner">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="text-label font-semibold text-text">Interactive PRA Kernel Runner</div>
          {pythonCaps.length > 0 && (
            <Badge tone="info">Python workers bridged: {pythonCaps.join(', ')}</Badge>
          )}
        </div>
        <div className="grid grid-cols-1 md:grid-cols-2 gap-2">
          <Select
            label="PRA Operation"
            value={selectedKind}
            onChange={(e) => handlePresetChange(e.target.value)}
            options={PRA_PRESETS.map((p) => ({ value: p.kind, label: p.label }))}
          />
          <div className="flex items-end">
            <Button size="compact" variant="primary" pending={runBusy} onClick={() => void handleRun()}>
              Run PRA Operation
            </Button>
          </div>
        </div>
        <TextArea
          label="JSON Payload"
          rows={3}
          value={payloadJson}
          onChange={(e) => setPayloadJson(e.target.value)}
        />
        {runError && <p role="alert" className="text-caption font-code text-danger-ink">{runError}</p>}
        {runOutput && (
          <pre className="rounded-control border border-border bg-page p-2.5 text-caption font-code overflow-x-auto max-h-60" data-testid="research-run-output">
            {JSON.stringify(runOutput, null, 2)}
          </pre>
        )}
      </div>

      <ResearchMapPanel sessionId={sessionId} />

      {error ? (
        <p role="alert" className="text-body text-danger">Research evidence unavailable: {error}</p>
      ) : (
        <div className="grid gap-2 sm:grid-cols-2" data-testid="research-capabilities">
          {caps.map((cap) => (
            <article key={cap.id} className="rounded-row border border-border bg-surface p-3">
              <div className="flex items-center justify-between gap-2">
                <span className="font-mono text-label text-text">{cap.id}</span>
                <Badge tone="neutral">{cap.phase} · {cap.status}</Badge>
              </div>
              <h2 className="mt-1 text-label font-medium text-text">{cap.name}</h2>
              <p className="mt-1 text-caption text-muted">{cap.description}</p>
            </article>
          ))}
          {!error && caps.length === 0 && (
            <p className="text-body text-muted">No research capabilities reported.</p>
          )}
        </div>
      )}
    </section>
  );
}
