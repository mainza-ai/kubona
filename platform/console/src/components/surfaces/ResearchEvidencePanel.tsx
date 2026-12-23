'use client';

import { useEffect, useState } from 'react';
import { Badge } from '@/components/ui/Badge';
import { Button } from '@/components/ui/Button';
import { Field, Select, TextArea } from '@/components/ui/Forms';
import { DiscoveryRigorPanel } from '@/components/surfaces/DiscoveryRigorPanel';
import { ResearchPipelinePanel } from '@/components/surfaces/ResearchPipelinePanel';
import { LiteraturePanel } from '@/components/surfaces/LiteraturePanel';
import { ResearchMapPanel } from './ResearchMapPanel';
import {
  fetchAllResearchCapabilities,
  runResearchEvidenceOp,
  sealResearchEvidenceReceipt,
  type ResearchCapability,
} from '@/lib/research-evidence';
import { API_BASE } from '@/lib/api';
import { fetchJobs } from '@/domain/jobs';
import { recordLabClaim } from '@/domain/research';
import { newWriteRequestId } from '@/domain/write-settlement';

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

const PRA_FIELD_SPECS: Record<string, Array<{ key: string; label: string; kind?: 'csv' | 'text' }>> = {
  conformal: [
    { key: 'residuals', label: 'Residuals (comma-separated)', kind: 'csv' },
    { key: 'predictions', label: 'Predictions (comma-separated)', kind: 'csv' },
    { key: 'alpha', label: 'Alpha' },
  ],
  symbolic_regression: [
    { key: 'x', label: 'x values', kind: 'csv' },
    { key: 'y', label: 'y values', kind: 'csv' },
    { key: 'max_terms', label: 'Max terms' },
    { key: 'threshold', label: 'Threshold' },
    { key: 'holdout', label: 'Holdout fraction' },
  ],
  qec_lab: [
    { key: 'distances', label: 'Distances', kind: 'csv' },
    { key: 'rounds', label: 'Rounds' },
    { key: 'shots', label: 'Shots' },
    { key: 'physical_error', label: 'Physical error' },
    { key: 'decoder', label: 'Decoder', kind: 'text' },
    { key: 'seed', label: 'Seed' },
  ],
  barren_plateau: [
    { key: 'n_qubits', label: 'Qubits' },
    { key: 'depth', label: 'Depth' },
    { key: 'samples', label: 'Samples' },
    { key: 'seed', label: 'Seed' },
  ],
  mitigation: [
    { key: 'two_qubit_error', label: 'Two-qubit error' },
    { key: 'readout_error', label: 'Readout error' },
    { key: 'drift', label: 'Drift' },
    { key: 'depth', label: 'Depth' },
  ],
};

function parseCsv(raw: string): number[] {
  return raw.split(',').map((v) => v.trim()).filter(Boolean).map(Number).filter((v) => Number.isFinite(v));
}

function initialFormValues(kind: string): Record<string, string> {
  const preset = PRA_PRESETS.find((p) => p.kind === kind);
  const spec = PRA_FIELD_SPECS[kind];
  if (!preset || !spec) return {};
  let sample: Record<string, unknown> = {};
  try { sample = JSON.parse(preset.sample) as Record<string, unknown>; } catch { return {}; }
  const out: Record<string, string> = {};
  for (const f of spec) {
    const v = sample[f.key];
    out[f.key] = Array.isArray(v) ? v.join(',') : v == null ? '' : String(v);
  }
  return out;
}

export function ResearchEvidencePanel({ sessionId }: { sessionId?: string } = {}) {
  const [sectionTab, setSectionTab] = useState<'rigor' | 'pipeline' | 'literature'>('rigor');
  const [caps, setCaps] = useState<ResearchCapability[]>([]);
  const [pythonCaps, setPythonCaps] = useState<string[]>([]);
  const [error, setError] = useState('');
  const [selectedKind, setSelectedKind] = useState(PRA_PRESETS[0].kind);
  const [payloadJson, setPayloadJson] = useState(PRA_PRESETS[0].sample);
  const [runBusy, setRunBusy] = useState(false);
  const [runError, setRunError] = useState<string | null>(null);
  const [runOutput, setRunOutput] = useState<Record<string, unknown> | null>(null);
  const [formValues, setFormValues] = useState<Record<string, string>>(() => initialFormValues(PRA_PRESETS[0].kind));
  const [claimNotice, setClaimNotice] = useState<string | null>(null);
  const [runDigest, setRunDigest] = useState<string | null>(null);
  const [copyNotice, setCopyNotice] = useState<string | null>(null);
  const [lastRun, setLastRun] = useState<{ kind: string; payload: Record<string, unknown> } | null>(null);
  const [praReceipt, setPraReceipt] = useState<Record<string, unknown> | null>(null);
  const [sealBusy, setSealBusy] = useState(false);
  const [sealError, setSealError] = useState<string | null>(null);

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
    setFormValues(initialFormValues(kind));
    setClaimNotice(null);
    setRunError(null);
    setRunDigest(null);
    setCopyNotice(null);
    setLastRun(null);
    setPraReceipt(null);
    setSealError(null);
  };

  const handleRun = async () => {
    setRunBusy(true);
    setRunError(null);
    setRunOutput(null);
    setPraReceipt(null);
    setSealError(null);
    setLastRun(null);
    try {
      let parsed: Record<string, unknown> = {};
      const spec = PRA_FIELD_SPECS[selectedKind];
      if (spec) {
        for (const f of spec) {
          const raw = formValues[f.key] ?? '';
          if (f.kind === 'csv') parsed[f.key] = parseCsv(raw);
          else if (f.kind === 'text') parsed[f.key] = raw;
          else if (raw.trim() !== '') parsed[f.key] = Number(raw);
        }
      } else if (payloadJson.trim()) {
        const raw = JSON.parse(payloadJson) as unknown;
        if (!raw || typeof raw !== 'object' || Array.isArray(raw)) {
          throw new Error('Payload must be a JSON object.');
        }
        parsed = raw as Record<string, unknown>;
      }
      const res = await runResearchEvidenceOp(selectedKind, parsed);
      if (!res.ok) setRunError(res.error);
      else {
        setRunOutput(res.data);
        setCopyNotice(null);
        try {
          const canonical = JSON.stringify(res.data);
          if (typeof crypto !== 'undefined' && crypto.subtle) {
            const digest = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(canonical));
            setRunDigest(Array.from(new Uint8Array(digest)).map((b) => b.toString(16).padStart(2, '0')).join(''));
          } else {
            setRunDigest(null);
          }
        } catch {
          setRunDigest(null);
        }
        setLastRun({ kind: selectedKind, payload: parsed });
      }
    } catch (e) {
      setRunError(e instanceof Error ? e.message : 'PRA execution failed');
    } finally {
      setRunBusy(false);
    }
  };

  const handleSealReceipt = async () => {
    if (!lastRun) {
      setSealError('Run a PRA operation before sealing a receipt.');
      return;
    }
    if (!sessionId) {
      setSealError('Select a campaign session before sealing a replay-verified receipt.');
      return;
    }
    setSealBusy(true);
    setSealError(null);
    const requestId = newWriteRequestId();
    const res = await sealResearchEvidenceReceipt(lastRun.kind, lastRun.payload, sessionId, requestId);
    setSealBusy(false);
    if (!res.ok) {
      setSealError(res.error || 'PRA receipt seal refused');
      return;
    }
    const receipt = res.data.pra_receipt;
    if (!receipt || typeof receipt !== 'object' || Array.isArray(receipt)) {
      setSealError('PRA receipt response omitted pra_receipt; refusing to show an unsealed result.');
      return;
    }
    const result = { ...res.data };
    delete result.pra_receipt;
    setRunOutput(result);
    setPraReceipt(receipt as Record<string, unknown>);
  };

  const loadFromSession = async () => {
    if (!sessionId) { setRunError('Select a campaign session first.'); return; }
    const jobs = await fetchJobs(sessionId);
    const settled = jobs.filter((j) => j.result_json && typeof j.result_json === 'object');
    const next: Record<string, string> = { ...formValues };
    const pairs = settled
      .map((j) => j.result_json as Record<string, unknown>)
      .filter((r) => typeof r.bond_distance === 'number' && typeof r.energy === 'number')
      .map((r) => [Number(r.bond_distance), Number(r.energy)] as const);
    if (selectedKind === 'symbolic_regression' && pairs.length >= 4) {
      next.x = pairs.map(([x]) => x).join(',');
      next.y = pairs.map(([, y]) => y).join(',');
    }
    if (selectedKind === 'conformal') {
      const residuals = settled
        .map((j) => j.result_json as Record<string, unknown>)
        .filter((r) => typeof r.delta_mha === 'number')
        .map((r) => Math.abs(Number(r.delta_mha)) / 1000);
      if (residuals.length >= 4) next.residuals = residuals.join(',');
    }
    setFormValues(next);
    setRunError(pairs.length === 0 && selectedKind === 'symbolic_regression'
      ? 'No settled jobs with bond_distance/energy in this session; nothing loaded.'
      : null);
  };

  const recordAsClaim = async () => {
    if (!runOutput) return;
    const numeric = Object.entries(runOutput).find(([, v]) => typeof v === 'number');
    const out = await recordLabClaim({
      session_id: sessionId || undefined,
      campaign_id: sessionId || 'default-research-campaign',
      subject: selectedKind,
      predicate: 'research_evidence_output',
      conditions: { operation: selectedKind, output: runOutput },
      value: numeric ? Number(numeric[1]) : undefined,
      has_value: Boolean(numeric),
      polarity: 'positive',
      evidence_run_ids: [],
      author: 'research-evidence-panel',
    });
    setClaimNotice(out.ok ? `Claim recorded: ${out.result.claim.claim_id}` : `Claim refused: ${out.error}`);
  };

  const numericSeries = runOutput
    ? Object.entries(runOutput).filter(([, v]) => Array.isArray(v) && v.length > 0 && v.every((x) => typeof x === 'number'))
    : [];

  return (
    <section aria-labelledby="research-evidence-title" className="space-y-4">
      <header className="space-y-3">
        <div>
          <h2 id="research-evidence-title" className="text-title font-semibold text-text">Research Evidence</h2>
          <p className="text-body text-muted">
            Backend-measured PRA evidence kernel (Go + gRPC-bridged Python workers), Hypothesis/Plan Pipeline, Research Map, and Literature Workspace. Zero QPU spend.
          </p>
        </div>
        <div role="tablist" aria-label="Research workspace sections" className="flex flex-wrap gap-1.5 border-b border-border pb-2">
          {([
            ['rigor', 'Rigor, PRA Kernel & Map'],
            ['pipeline', 'Pipeline, Hypotheses & Plans'],
            ['literature', 'Literature & BibTeX'],
          ] as const).map(([id, label]) => (
            <Button
              key={id}
              size="compact"
              variant={sectionTab === id ? 'primary' : 'secondary'}
              role="tab"
              aria-selected={sectionTab === id}
              onClick={() => setSectionTab(id)}
            >
              {label}
            </Button>
          ))}
        </div>
      </header>

      {sectionTab === 'pipeline' && <ResearchPipelinePanel sessionId={sessionId ?? null} />}
      {sectionTab === 'literature' && <LiteraturePanel sessionId={sessionId ?? null} />}
      {sectionTab === 'rigor' && (
        <>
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
        {PRA_FIELD_SPECS[selectedKind] ? (
          <div className="grid grid-cols-1 sm:grid-cols-3 gap-2">
            {PRA_FIELD_SPECS[selectedKind].map((f) => (
              <Field
                key={f.key}
                label={f.label}
                value={formValues[f.key] ?? ''}
                onChange={(e) => setFormValues((prev) => ({ ...prev, [f.key]: e.target.value }))}
              />
            ))}
          </div>
        ) : (
          <TextArea
            label="JSON Payload"
            rows={3}
            value={payloadJson}
            onChange={(e) => setPayloadJson(e.target.value)}
          />
        )}
        <div className="flex flex-wrap gap-1.5">
          <Button size="compact" variant="secondary" onClick={() => void loadFromSession()} disabled={!sessionId}>
            Load from session
          </Button>
          <Button size="compact" variant="secondary" onClick={() => void recordAsClaim()} disabled={!runOutput}>
            Record as claim
          </Button>
        </div>
        {claimNotice && <p role="status" className="text-caption font-code text-label-secondary">{claimNotice}</p>}
        {runError && <p role="alert" className="text-caption font-code text-danger-ink">{runError}</p>}
        {runOutput && (
          <>
            <pre className="rounded-control border border-border bg-page p-2.5 text-caption font-code overflow-x-auto max-h-60" data-testid="research-run-output">
              {JSON.stringify(runOutput, null, 2)}
            </pre>
            <div className="flex flex-wrap items-center gap-2 text-caption">
              <Button size="compact" variant="ghost" onClick={() => void (async () => {
                try {
                  await navigator.clipboard.writeText(JSON.stringify(runOutput, null, 2));
                  setCopyNotice('Copied PRA result JSON.');
                } catch {
                  setCopyNotice('Clipboard unavailable — select the JSON block manually.');
                }
              })()}>
                Copy result JSON
              </Button>
              <Button
                size="compact"
                variant="secondary"
                pending={sealBusy}
                disabled={!sessionId || !lastRun || sealBusy}
                title={!sessionId ? 'Select a campaign session to seal a ledger receipt.' : 'Recompute, verify replay hash parity, and seal a ledger receipt'}
                onClick={() => void handleSealReceipt()}
              >
                Seal &amp; replay-verify receipt
              </Button>
              {runDigest && (
                <span data-testid="pra-result-digest" className="font-code text-muted break-all">
                  local result sha256 {runDigest.slice(0, 16)}… · {praReceipt ? 'sealed via replay-verified receipt' : 'not yet ledger-sealed'}
                </span>
              )}
              {copyNotice && <span role="status" className="text-label-secondary">{copyNotice}</span>}
            </div>
            {sealError && <p role="alert" data-testid="pra-seal-error" className="text-caption text-danger-ink">{sealError}</p>}
            {praReceipt && (() => {
              const str = (key: string) => typeof praReceipt[key] === 'string' ? String(praReceipt[key]) : '';
              const receiptUrl = str('receipt_url');
              return (
                <div role="status" data-testid="pra-receipt" className="rounded-control border border-success-edge bg-success-wash p-2.5 text-caption text-success-ink space-y-1">
                  <div className="font-semibold">Replay-verified PRA receipt sealed in the ledger</div>
                  <div className="break-all text-label-secondary">
                    receipt {str('receipt_id')} · ledger event #{String(praReceipt.ledger_event_id ?? '—')} ·
                    {' '}replay_verified={String(praReceipt.replay_verified === true)}
                  </div>
                  <div className="break-all font-code text-muted">
                    input {str('input_sha256').slice(0, 16)}… · result {str('result_sha256').slice(0, 16)}… ·
                    {' '}replay {str('replay_sha256').slice(0, 16)}…
                  </div>
                  <div>{str('limitations')}</div>
                  {receiptUrl && (
                    <a className="underline font-medium" href={`${API_BASE}${receiptUrl}`} target="_blank" rel="noreferrer" data-testid="pra-receipt-link">
                      Open sealed receipt JSON
                    </a>
                  )}
                </div>
              );
            })()}
          </>
        )}
        {numericSeries.length > 0 && (
          <div className="space-y-1" aria-label="Research result series">
            {numericSeries.slice(0, 4).map(([key, values]) => {
              const arr = values as number[];
              const max = Math.max(...arr.map((v) => Math.abs(v)), 1e-12);
              return (
                <div key={key}>
                  <div className="text-caption font-code text-muted">{key}</div>
                  <div className="flex items-end gap-0.5 h-8">
                    {arr.map((v, i) => (
                      <span key={i} className="w-1.5 bg-accent" style={{ height: `${Math.max(2, (Math.abs(v) / max) * 32)}px` }} title={String(v)} />
                    ))}
                  </div>
                </div>
              );
            })}
          </div>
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
        </>
      )}
    </section>
  );
}
