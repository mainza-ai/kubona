'use client';

import { useCallback, useEffect, useState } from 'react';
import { Badge } from '@/components/ui/Badge';
import { Button } from '@/components/ui/Button';
import { Field } from '@/components/ui/Forms';
import { API_BASE, apiFetch, authHeaders } from '@/lib/api';
import { saveMission } from '@/lib/missions';

interface MapStatus {
  lacuna_enabled: boolean;
  lacuna_env_opt_in: boolean;
  air_gapped: boolean;
  default_posture: string;
  redaction_active: boolean;
  cache_ttl_hours: number;
  quantum_rerank: boolean;
  alien_sampler_ready: boolean;
  mcp_literature_tools: number;
}

interface AtomItem {
  atom_id: string;
  atom_type: string;
  label: string;
  is_negative?: boolean;
}

interface AlienProposalItem {
  proposal_id: string;
  statement: string;
  falsifier: string;
  spec_patch: Record<string, unknown>;
  coherence: number;
  cognitive_availability: number;
  execution_availability: number;
  alienness_score: number;
  dual_use_status: string;
  tractability_notes?: string[];
  atoms: AtomItem[];
}

const DEFAULT_SEED_RECORDS = [
  { id: 'seed-qec-1', source_kind: 'qec_run', code_family: 'weight5_bb', decoder: 'bposd', noise_model: 'si1000', backend: 'stim', status: 'completed' },
  { id: 'seed-qec-2', source_kind: 'qec_run', code_family: 'bb_72_12_6', decoder: 'coset_ensemble', noise_model: 'si1000', backend: 'stim', status: 'completed' },
  { id: 'seed-vqe-1', source_kind: 'vqe_run', molecule: 'H2', ansatz: 'givens_1cz', mitigation: 'isa_rz_cdr', backend: 'qiskit_aer', status: 'completed' },
  { id: 'seed-vqe-2', source_kind: 'vqe_run', molecule: 'H2', ansatz: 'hea', mitigation: 'zne', backend: 'ibm_fez', status: 'failed', failure_mode: 'non_increasing_zne_axis' },
  { id: 'seed-vqe-3', source_kind: 'vqe_run', molecule: 'LiH', ansatz: 'lucj', mitigation: 'vd_m3', backend: 'qiskit_aer', status: 'completed' },
  { id: 'seed-thm-1', source_kind: 'claim', theorem_family: 'css_orthogonality', statement: 'McWeeny 1-RDM and CSS orthogonality verified on local_simulator', verdict: 'verified' },
];

export function ResearchMapPanel({ sessionId }: { sessionId?: string }) {
  const [status, setStatus] = useState<MapStatus | null>(null);
  const [beta, setBeta] = useState('1.5');
  const [countK, setCountK] = useState('5');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [atoms, setAtoms] = useState<AtomItem[]>([]);
  const [proposals, setProposals] = useState<AlienProposalItem[]>([]);
  const [vendi, setVendi] = useState<number | null>(null);
  const [collapseWarn, setCollapseWarn] = useState(false);

  const loadStatus = useCallback(async () => {
    try {
      const res = await apiFetch(`${API_BASE}/api/literature/map/status`, {
        method: 'GET',
        cache: 'no-store',
        headers: authHeaders(),
      });
      if (res.ok) {
        setStatus((await res.json()) as MapStatus);
      }
    } catch {
      // Leave status null on transport error
    }
  }, []);

  useEffect(() => {
    void loadStatus();
  }, [loadStatus]);

  const handleSample = async () => {
    if (!sessionId) {
      setError('Select an active campaign session before running the Alien Sampler.');
      return;
    }
    setBusy(true);
    setError('');
    setNotice('');
    try {
      const res = await apiFetch(`${API_BASE}/api/sampler/propose`, {
        method: 'POST',
        cache: 'no-store',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify({
          session_id: sessionId,
          k: Math.max(1, Math.min(10, Number(countK) || 5)),
          beta: Math.max(0.2, Math.min(4.0, Number(beta) || 1.5)),
          budget_usd: 0.0,
          records: DEFAULT_SEED_RECORDS,
        }),
      });
      const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
      if (!res.ok) {
        setError(String(payload.message ?? payload.error ?? `HTTP ${res.status}`));
      } else {
        setAtoms(Array.isArray(payload.atoms) ? (payload.atoms as AtomItem[]) : []);
        setProposals(Array.isArray(payload.proposals) ? (payload.proposals as AlienProposalItem[]) : []);
        setVendi(typeof payload.vendi_diversity === 'number' ? payload.vendi_diversity : null);
        setCollapseWarn(payload.mode_collapse_warning === true);
        setNotice(`Sampled ${Array.isArray(payload.proposals) ? payload.proposals.length : 0} alien hypotheses ($0.00 QPU spend).`);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  };

  const handleSendToMission = async (p: AlienProposalItem) => {
    if (!sessionId) return;
    setBusy(true);
    setError('');
    const domain = p.spec_patch.kind === 'qec_memory_sim'
      ? 'qec'
      : p.spec_patch.kind === 'conjecture'
        ? 'math'
        : 'experiment';
    const res = await saveMission(sessionId, {
      mission_id: `mis_${p.proposal_id.replace(/^alp_/, '')}`,
      session_id: sessionId,
      objective: p.statement,
      domain,
      novelty_class: 'frontier_hypothesis',
      status: 'draft',
      spec: p.spec_patch,
    });
    if (!res.ok) {
      setError(res.error);
    } else {
      setNotice(`Promoted ${p.proposal_id} to Mission Control draft ${res.mission_id}.`);
    }
    setBusy(false);
  };

  return (
    <div className="space-y-4" data-testid="research-map-panel">
      {/* L0/L1 Lacuna Sidecar Policy Card */}
      <div className="rounded-row border border-border bg-surface p-3.5 space-y-2">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <div className="text-label font-semibold text-text">Lacuna Literature Sidecar &amp; Sovereign Policy (L0/L1)</div>
            <p className="text-caption text-muted">
              Default-off under sovereign posture (Q-70). Outbound queries are secret-redacted, SQLite TTL cached (24h), and quantum-domain reranked.
            </p>
          </div>
          <div className="flex flex-wrap items-center gap-1.5">
            <Badge tone={status?.lacuna_enabled ? 'success' : 'neutral'}>
              {status?.lacuna_enabled ? 'Lacuna enabled' : 'Lacuna default-off'}
            </Badge>
            <Badge tone={status?.air_gapped ? 'warning' : 'info'}>
              {status?.air_gapped ? 'Air-gap active' : 'Local network ok'}
            </Badge>
            <Badge tone="success">
              {status?.mcp_literature_tools ?? 10} MCP tools
            </Badge>
          </div>
        </div>
      </div>

      {/* L3a/L4 Experiment Atoms & Kubona Alien Sampler */}
      <div className="rounded-row border border-border bg-card p-3.5 space-y-3">
        <div className="flex flex-wrap items-start justify-between gap-2">
          <div>
            <div className="text-label font-semibold text-text">Experiment Atoms &amp; Kubona Alien Sampler (F_β + Vendi Diversity)</div>
            <p className="text-caption text-muted">
              Decomposes this tenant&rsquo;s QEC, VQE, failed-run, and claim ledger into typed Experiment Atoms and samples coherent, under-explored, locally executable triples.
            </p>
          </div>
          {vendi !== null && (
            <div className="flex items-center gap-1.5">
              <Badge tone={collapseWarn ? 'warning' : 'success'}>
                Vendi diversity: {vendi.toFixed(2)}
              </Badge>
              {collapseWarn && <Badge tone="warning">collapse warning</Badge>}
            </div>
          )}
        </div>

        <div className="grid grid-cols-1 sm:grid-cols-3 gap-2 items-end">
          <Field
            label="Alienness weight (β)"
            value={beta}
            onChange={(e) => setBeta(e.target.value)}
            placeholder="1.5"
          />
          <Field
            label="Proposals (K)"
            value={countK}
            onChange={(e) => setCountK(e.target.value)}
            placeholder="5"
          />
          <Button size="compact" variant="primary" pending={busy} onClick={() => void handleSample()}>
            Sample Alien Hypotheses
          </Button>
        </div>

        {error && <p role="alert" className="text-caption text-danger">{error}</p>}
        {notice && <p role="status" className="text-caption font-code text-info-ink">{notice}</p>}

        {atoms.length > 0 && (
          <div className="space-y-1">
            <div className="text-caption font-semibold text-muted">Extracted Experiment Atoms ({atoms.length})</div>
            <div className="flex flex-wrap gap-1.5">
              {atoms.map((a) => (
                <Badge key={a.atom_id} tone={a.is_negative ? 'warning' : 'neutral'}>
                  {a.atom_type}:{a.label}{a.is_negative ? ' (neg)' : ''}
                </Badge>
              ))}
            </div>
          </div>
        )}

        {proposals.length > 0 && (
          <div className="space-y-2">
            {proposals.map((p) => (
              <article key={p.proposal_id} className="rounded-row border border-border bg-surface p-3 space-y-1.5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <span className="font-mono text-caption text-text">{p.proposal_id}</span>
                    <Badge tone="info">F_β {p.alienness_score.toFixed(3)}</Badge>
                    <Badge tone="neutral">coh {p.coherence.toFixed(2)}</Badge>
                    <Badge tone="neutral">A_cog {p.cognitive_availability.toFixed(2)}</Badge>
                    <Badge tone="success">A_exec {p.execution_availability.toFixed(2)}</Badge>
                  </div>
                  <Button size="compact" variant="secondary" disabled={busy} onClick={() => void handleSendToMission(p)}>
                    Send to Mission Draft
                  </Button>
                </div>
                <p className="text-label text-text">{p.statement}</p>
                <p className="text-caption text-muted">Falsifier: {p.falsifier}</p>
                <div className="flex flex-wrap gap-1">
                  {p.atoms.map((a) => (
                    <span key={a.atom_id} className="px-1.5 py-0.5 rounded-chip border border-border bg-card font-code text-[11px] text-label-secondary">
                      {a.atom_type}:{a.label}
                    </span>
                  ))}
                </div>
              </article>
            ))}
          </div>
        )}
      </div>
    </div>
  );
}
