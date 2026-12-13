'use client';

import { useEffect, useState } from 'react';
import { Badge } from '@/components/ui/Badge';
import { Button } from '@/components/ui/Button';
import { Field } from '@/components/ui/Forms';
import {
  fetchLiteratureMapStatus,
  proposeAlienHypotheses,
  type LiteratureMapStatus,
} from '@/lib/research-evidence';
import { saveMission } from '@/lib/missions';

type MapStatus = LiteratureMapStatus;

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
  const [pinnedAtomIds, setPinnedAtomIds] = useState<string[]>([]);

  useEffect(() => {
    let cancelled = false;
    void fetchLiteratureMapStatus().then((next) => {
      if (!cancelled && next) setStatus(next);
    });
    return () => {
      cancelled = true;
    };
  }, []);

  const handleSample = async () => {
    if (!sessionId) {
      setError('Select an active campaign session before running the Alien Sampler.');
      return;
    }
    setBusy(true);
    setError('');
    setNotice('');
    try {
      const res = await proposeAlienHypotheses({
        session_id: sessionId,
        k: Math.max(1, Math.min(10, Number(countK) || 5)),
        beta: Math.max(0.2, Math.min(4.0, Number(beta) || 1.5)),
        budget_usd: 0.0,
        records: [],
        ...(pinnedAtomIds.length > 0 ? { focus_atom_ids: pinnedAtomIds } : {}),
      });
      if (!res.ok) {
        setError(res.error);
      } else {
        const payload = res.data;
        const nextAtoms = Array.isArray(payload.atoms) ? (payload.atoms as AtomItem[]) : [];
        const nextProposals = Array.isArray(payload.proposals) ? (payload.proposals as AlienProposalItem[]) : [];
        setAtoms(nextAtoms);
        setProposals(nextProposals);
        setPinnedAtomIds([]);
        setVendi(typeof payload.vendi_diversity === 'number' ? payload.vendi_diversity : null);
        setCollapseWarn(payload.mode_collapse_warning === true);
        setNotice(
          nextAtoms.length === 0
            ? 'No settled jobs, QEC runs, or claims in this session yet — run at least one experiment first (synthetic seed records are disabled).'
            : `Sampled ${nextProposals.length} alien hypotheses from ${nextAtoms.length} real ledger atoms ($0.00 QPU spend).`,
        );
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  };

  const visibleProposals = pinnedAtomIds.length === 0
    ? proposals
    : proposals.filter((p) => p.atoms.some((a) => pinnedAtomIds.includes(a.atom_id)));

  const togglePin = (atomId: string) => {
    setPinnedAtomIds((prev) => prev.includes(atomId) ? prev.filter((id) => id !== atomId) : [...prev, atomId]);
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
            <Badge tone={status === null ? 'neutral' : status.lacuna_enabled ? 'success' : 'neutral'}>
              {status === null ? 'Lacuna status: unknown' : status.lacuna_enabled ? 'Lacuna enabled' : 'Lacuna default-off'}
            </Badge>
            <Badge tone={status === null ? 'neutral' : status.air_gapped ? 'warning' : 'info'}>
              {status === null ? 'Network status: unknown' : status.air_gapped ? 'Air-gap active' : 'Local network ok'}
            </Badge>
            <Badge tone={status === null ? 'neutral' : 'success'}>
              {status === null ? 'MCP tools: —' : `${status.mcp_literature_tools} MCP tools`}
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
              {atoms.map((a) => {
                const pinned = pinnedAtomIds.includes(a.atom_id);
                return (
                  <Button
                    key={a.atom_id}
                    type="button"
                    aria-pressed={pinned}
                    onClick={() => togglePin(a.atom_id)}
                    className={`rounded-capsule border px-2 py-0.5 text-caption ${pinned ? 'border-accent-edge bg-accent-soft text-accent-ink' : 'border-border bg-fill text-label-secondary'}`}
                  >
                    {a.atom_type}:{a.label}{a.is_negative ? ' (neg)' : ''}{pinned ? ' · pinned' : ''}
                  </Button>
                );
              })}
            </div>
          </div>
        )}

        {pinnedAtomIds.length > 0 && (
          <p className="text-caption text-muted" role="status">
            Pinned atoms constrain the view: showing {visibleProposals.length} of {proposals.length} proposal(s). {pinnedAtomIds.length} pin(s) are also sent with the next sample request.
          </p>
        )}
        {proposals.length > 0 && (
          <div className="space-y-2">
            <svg role="img" aria-label="Atom-proposal bipartite graph" width="100%" height={Math.max(80, Math.min(240, (atoms.length + proposals.length) * 14))} className="rounded border border-border bg-surface">
              {atoms.map((a, i) => (
                <g key={a.atom_id}>
                  <circle cx={18} cy={16 + i * 14} r={5} fill="currentColor" opacity={pinnedAtomIds.includes(a.atom_id) ? 1 : 0.55} />
                  <text x={28} y={20 + i * 14} fontSize={9} fill="currentColor">{a.atom_type}:{a.label.slice(0, 18)}</text>
                  {proposals.map((p, j) => p.atoms.some((x) => x.atom_id === a.atom_id) ? (
                    <line key={`${a.atom_id}-${p.proposal_id}`} x1={24} y1={16 + i * 14} x2="60%" y2={16 + j * 14} stroke="currentColor" strokeOpacity={0.3} />
                  ) : null)}
                </g>
              ))}
              {proposals.map((p, j) => (
                <g key={p.proposal_id}>
                  <circle cx="62%" cy={16 + j * 14} r={5} fill="currentColor" opacity={0.8} />
                  <text x="63%" y={20 + j * 14} fontSize={9} fill="currentColor">{p.proposal_id}</text>
                </g>
              ))}
            </svg>
            {visibleProposals.map((p) => (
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
                    <span key={a.atom_id} className="px-1.5 py-0.5 rounded-chip border border-border bg-card font-code text-caption text-label-secondary">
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
