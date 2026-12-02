'use client';

import { useEffect, useState } from 'react';
import { Badge } from '@/components/ui/Badge';
import { Button } from '@/components/ui/Button';
import { Select, TextArea } from '@/components/ui/Forms';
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
    sample: '{"residuals":[0.12,0.18,0.09,0.21,0.15],"prediction":-1.137,"alpha":0.05}',
  },
  {
    kind: 'selector',
    label: 'PRA-04 · GP-EI Experiment Selector (Go)',
    runtime: 'go',
    sample: '{"observed_x":[[0.6],[0.74],[1.0]],"observed_y":[-1.11,-1.137,-1.10],"candidates":[[0.68],[0.75],[0.85]],"minimize":true}',
  },
  {
    kind: 'mitigation',
    label: 'PRA-20 · Frontier QEM Strategy Advisor (Go)',
    runtime: 'go',
    sample: '{"qubits":4,"two_qubit_gates":12,"two_qubit_error":0.005,"shots":4096,"budget_usd":2.0}',
  },
  {
    kind: 'qec_lab',
    label: 'PRA-21 · QEC Decoder Benchmark Worker (Python gRPC)',
    runtime: 'python',
    sample: '{"distance":3,"p":0.003,"shots":256}',
  },
  {
    kind: 'barren_plateau',
    label: 'PRA-19 · Barren Plateau Variance Probe (Python gRPC)',
    runtime: 'python',
    sample: '{"n_qubits":4,"layers":2,"samples":16,"seed":7}',
  },
  {
    kind: 'symbolic_regression',
    label: 'PRA-10 · Symbolic Regression Discovery (Python gRPC)',
    runtime: 'python',
    sample: '{"x":[0.5,0.75,1.0,1.25,1.5],"y":[0.25,0.5625,1.0,1.5625,2.25]}',
  },
  {
    kind: 'mlip',
    label: 'PRA-16 · Equivariant MLIP Energy Surrogate (Python gRPC)',
    runtime: 'python',
    sample: '{"train_distances":[0.6,0.74,1.0,1.4],"train_energies":[-1.116,-1.137,-1.101,-1.015],"query_distances":[0.8,1.2]}',
  },
];

export function ResearchEvidencePanel() {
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
        <h1 id="research-evidence-title" className="text-title font-semibold text-text">Research Evidence</h1>
        <p className="text-body text-muted">
          Backend-measured PRA evidence kernel (Go + gRPC-bridged Python workers). Values are computed
          live with zero QPU spend; this panel never invents a score or a model result.
        </p>
      </header>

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
