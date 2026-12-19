'use client';

import React, { useCallback, useMemo, useState } from 'react';
import { Activity, AlertTriangle, Atom, Beaker, Check, FlaskConical, Play } from 'lucide-react';
import { Badge } from '@/components/ui/Badge';
import { Button } from '@/components/ui/Button';
import { Field, Select, TextArea } from '@/components/ui/Forms';
import { apiFetch, authHeaders } from '@/lib/api';
import { fetchJob, runExperiment } from '@/domain/research';
import {
  CHEMISTRY_BASES,
  buildChemistryProblemDraft,
  claimLadder,
  compareChemistryRuns,
  decodeChemistryResult,
  emptyChemistryDraft,
  formatHartree,
  formatMha,
  parseGeometryPreview,
  sampleChemistryDraft,
  type ChemistryBasis,
  type ChemistryDraft,
  type ChemistryRunRecord,
} from '@/lib/chemistry';
import type { Job } from '@/types';

type StudioTab = 'problem' | 'active-space' | 'spectrum' | 'export' | 'chem-bio';

function isTerminal(job: Job): boolean {
  return ['COMPLETED', 'FAILED', 'CANCELLED', 'INTERRUPTED'].includes(String(job.status));
}

async function postChemistry(path: string, body: Record<string, unknown>): Promise<{ ok: boolean; payload?: Record<string, unknown>; error?: string }> {
  try {
    const res = await apiFetch(path, {
      method: 'POST', cache: 'no-store',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify(body),
    });
    const text = await res.text();
    let parsed: unknown = {};
    try { parsed = text ? JSON.parse(text) : {}; } catch { parsed = { error: text }; }
    const rec = parsed && typeof parsed === 'object' && !Array.isArray(parsed) ? (parsed as Record<string, unknown>) : {};
    if (!res.ok) {
      const msg = typeof rec.message === 'string' ? rec.message : typeof rec.error === 'string' ? rec.error : `HTTP ${res.status}`;
      return { ok: false, error: msg };
    }
    return { ok: true, payload: rec };
  } catch (err) {
    return { ok: false, error: err instanceof Error ? err.message : String(err) };
  }
}

export function ChemistryStudio({ sessionId }: { sessionId: string | null }) {
  const [draft, setDraft] = useState<ChemistryDraft>(emptyChemistryDraft);
  const [tab, setTab] = useState<StudioTab>('problem');
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [runs, setRuns] = useState<ChemistryRunRecord[]>([]);
  const [selectedRunId, setSelectedRunId] = useState<string | null>(null);
  const [fragmentAtoms, setFragmentAtoms] = useState('0');
  const [proteinPdb, setProteinPdb] = useState('');
  const [ligandSmiles, setLigandSmiles] = useState('');
  const [ligandName, setLigandName] = useState('');
  const [cutoff, setCutoff] = useState('4.5');

  const built = useMemo(() => buildChemistryProblemDraft(draft), [draft]);
  const preview = useMemo(() => parseGeometryPreview(draft), [draft]);
  const selected = runs.find((r) => r.id === selectedRunId) ?? runs[runs.length - 1] ?? null;

  const update = useCallback(<K extends keyof ChemistryDraft>(key: K, value: ChemistryDraft[K]) => {
    setDraft((prev) => ({ ...prev, [key]: value }));
    setError(null); setNotice(null);
  }, []);

  const recordDecoded = useCallback((kind: string, payload: unknown, label: string) => {
    const decoded = decodeChemistryResult(kind, payload);
    if (!decoded.ok) {
      setError(decoded.error);
      return null;
    }
    const withLabel = { ...decoded.record, label };
    setRuns((prev) => [...prev.slice(-19), withLabel]);
    setSelectedRunId(withLabel.id);
    setNotice(`${label} completed; result is ${withLabel.claimable ? 'claimable' : 'not claimable'}.`);
    return withLabel;
  }, []);

  const runExperimentJob = useCallback(async (kind: string, extra: Record<string, unknown>, label: string) => {
    if (!sessionId) { setError('Select or create a session before running experiments.'); return; }
    if (!built.ok) { setError(built.error); return; }
    setBusy(kind); setError(null); setNotice(null);
    try {
      const spec: Record<string, unknown> = { kind, ...built.problem, ...extra };
      const submit = await runExperiment(sessionId, spec, `chem-${kind}-${Date.now()}`);
      if (!submit.ok || !submit.job) { setError(submit.error || 'experiment submission failed'); return; }
      let job: Job | null = submit.job;
      for (let i = 0; i < 80 && job && !isTerminal(job); i += 1) {
        await new Promise((resolve) => setTimeout(resolve, 250));
        job = await fetchJob(job.id, sessionId);
      }
      if (!job) { setError('job disappeared while polling'); return; }
      if (String(job.status) !== 'COMPLETED') {
        setError(`job ${job.id.slice(0, 8)} ended ${String(job.status)}`);
        return;
      }
      recordDecoded(kind, job.result_json, label);
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(null);
    }
  }, [built, recordDecoded, sessionId]);

  const runDirect = useCallback(async (path: string, kind: string, extra: Record<string, unknown>, label: string) => {
    if (!built.ok) { setError(built.error); return; }
    setBusy(label); setError(null); setNotice(null);
    try {
      const res = await postChemistry(path, { ...built.problem, ...extra });
      if (!res.ok) { setError(res.error || `${label} refused`); return; }
      recordDecoded(kind, res.payload, label);
    } finally {
      setBusy(null);
    }
  }, [built, recordDecoded]);

  const runChemBio = useCallback(async () => {
    setBusy('chem-bio'); setError(null); setNotice(null);
    try {
      const res = await postChemistry('/api/chemistry/chem-bio', {
        structure: proteinPdb, ligand_smiles: ligandSmiles, ligand_name: ligandName,
        contact_cutoff_angstrom: Number(cutoff),
      });
      if (!res.ok) { setError(res.error || 'chem-bio refused'); return; }
      recordDecoded('chem_bio_lead', res.payload, 'Chem-bio lead');
    } finally {
      setBusy(null);
    }
  }, [cutoff, ligandName, ligandSmiles, proteinPdb, recordDecoded]);

  const comparison = useMemo(() => {
    if (runs.length < 2) return null;
    return compareChemistryRuns(runs[runs.length - 2], runs[runs.length - 1]);
  }, [runs]);

  const ladder = selected ? claimLadder(selected) : [];

  return (
    <section className="space-y-4" aria-label="Chemistry Studio">
      <header className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 className="text-lg font-semibold flex items-center gap-2"><FlaskConical className="h-5 w-5" /> Chemistry Studio</h2>
          <p className="text-sm text-muted-foreground">Offline/runtime chemistry workbench. Results are computational evidence; only explicit measured hardware claims can be claimable.</p>
        </div>
        <div className="flex gap-2">
          <Button variant="secondary" size="compact" onClick={() => setDraft(sampleChemistryDraft())}>Load H2 example</Button>
          <Button variant="secondary" size="compact" onClick={() => { setDraft(emptyChemistryDraft()); setRuns([]); setSelectedRunId(null); setError(null); setNotice(null); }}>Clear</Button>
        </div>
      </header>

      <div role="tablist" aria-label="Chemistry Studio tabs" className="flex flex-wrap gap-1">
        {([
          ['problem', 'Problem & challenger'],
          ['active-space', 'Active space'],
          ['spectrum', 'QSE spectrum'],
          ['export', 'Export & provenance'],
          ['chem-bio', 'Chem-bio lead'],
        ] as Array<[StudioTab, string]>).map(([id, label]) => (
          <Button key={id} role="tab" aria-selected={tab === id} size="compact" variant={tab === id ? 'primary' : 'secondary'} onClick={() => setTab(id)}>
            {label}
          </Button>
        ))}
      </div>

      <div className="grid gap-4 lg:grid-cols-2">
        <div className="rounded-lg border p-4 space-y-3">
          <h3 className="font-medium flex items-center gap-2"><Atom className="h-4 w-4" /> Canonical problem</h3>
          <Field label="Formula label (optional)" value={draft.formula} onChange={(e) => update('formula', e.target.value)} placeholder="H2" />
          <Select label="Geometry format" value={draft.geometryFormat}
            options={[{ value: 'atom', label: 'atom' }, { value: 'smiles', label: 'smiles' }, { value: 'xyz', label: 'xyz' }]}
            onChange={(e) => update('geometryFormat', e.target.value as ChemistryDraft['geometryFormat'])} />
          <TextArea label="Geometry data" rows={3} value={draft.geometryData} onChange={(e) => update('geometryData', e.target.value)} placeholder="H 0 0 0; H 0 0 0.7414" />
          <div className="grid grid-cols-2 gap-2">
            <Select label="Basis" value={draft.basis} options={CHEMISTRY_BASES.map((b) => ({ value: b, label: b }))}
              onChange={(e) => update('basis', e.target.value as ChemistryBasis)} />
            <Field label="Charge" value={draft.charge} onChange={(e) => update('charge', e.target.value)} />
            <Field label="Spin (2S)" value={draft.spin} onChange={(e) => update('spin', e.target.value)} />
            <Field label="ncas" value={draft.ncas} onChange={(e) => update('ncas', e.target.value)} />
            <Field label="nelecas" value={draft.nelecas} onChange={(e) => update('nelecas', e.target.value)} />
            <Field label="Fragment atom indices" value={fragmentAtoms} onChange={(e) => setFragmentAtoms(e.target.value)} />
          </div>
          {!built.ok && draft.geometryData.trim() !== '' && <p className="text-xs text-warning" role="status">Input issue: {built.error}</p>}
          <div className="rounded border p-2" aria-label="Geometry preview">
            <p className="text-xs text-muted-foreground">{preview.note}</p>
            {preview.points.length > 0 && (
              <svg viewBox="-100 -100 200 200" className="w-full h-36" role="img" aria-label="Parsed geometry preview">
                {preview.points.map((p, idx) => (
                  <g key={idx}>
                    <circle cx={-p.x * 40 + 100} cy={-p.y * 40 + 100} r={7} fill="var(--color-info)" />
                    <text x={-p.x * 40 + 110} y={-p.y * 40 + 90} fontSize="10">{p.symbol}</text>
                  </g>
                ))}
              </svg>
            )}
          </div>
        </div>

        <div className="rounded-lg border p-4 space-y-3">
          {tab === 'problem' && (
            <div className="space-y-3">
              <h3 className="font-medium">Classical challenger & repeated VQE</h3>
              <p className="text-xs text-muted-foreground">Sends the canonical problem through the governed experiment rail (real PySCF ladder; classical evidence, claimable=false).</p>
              <Button disabled={!sessionId || !built.ok || busy !== null} onClick={() => runExperimentJob('classical_challenger', { methods: ['rhf', 'mp2', 'fci'] }, 'Classical challenger')}>
                <Play className="h-4 w-4 mr-1" /> Run classical challenger
              </Button>
              <Button disabled={!sessionId || !built.ok || busy !== null} variant="secondary" onClick={() => runExperimentJob('sqd_offline', { shots: 512, max_iterations: 20, sqd_iterations: 3, subspace_method: 'ext' }, 'Offline SQD')}>
                Run offline SQD (ExtSQD)
              </Button>
            </div>
          )}
          {tab === 'active-space' && (
            <div className="space-y-3">
              <h3 className="font-medium">Deterministic active-space workbench</h3>
              <p className="text-xs text-muted-foreground">Returns deterministic MP2 natural-orbital and canonical-frontier candidates with policy hash; advisory only, never auto-applied.</p>
              <Button disabled={!sessionId || !built.ok || busy !== null} onClick={() => runExperimentJob('chemistry_active_space', {}, 'Active-space selection')}>
                Select active space
              </Button>
              {selected && selected.kind === 'chemistry_active_space' && (
                <div className="text-sm space-y-1">
                  <p>Recommended: CAS({String((selected.payload.suggested_active_space as Record<string, unknown>)?.nelecas ?? '?')},
                    {String((selected.payload.suggested_active_space as Record<string, unknown>)?.ncas ?? '?')}) via {String((selected.payload.suggested_active_space as Record<string, unknown>)?.selection_method ?? '?')}</p>
                  <p className="break-all text-xs">policy hash: {String(selected.payload.active_space_policy_hash ?? '—')}</p>
                </div>
              )}
            </div>
          )}
          {tab === 'spectrum' && (
            <div className="space-y-3">
              <h3 className="font-medium flex items-center gap-2"><Activity className="h-4 w-4" /> Active-space QSE spectrum</h3>
              <p className="text-xs text-muted-foreground">Exact-determinant QSE emulation (ncas ≤ 4). Multi-root energies with exact CASCI comparison and root errors.</p>
              <Button disabled={!built.ok || busy !== null} onClick={() => runDirect('/api/chemistry/qse', 'qse_offline', { max_operators: 48, n_roots: 4 }, 'QSE spectrum')}>
                Run QSE spectrum
              </Button>
              {selected && selected.kind === 'qse_offline' && (
                <div className="text-sm space-y-1">
                  <p>Ground {formatHartree(selected.payload.ground_energy as number)} · gap {formatHartree(selected.payload.gap_hartree as number | null)}</p>
                  <p>Exact energies: {Array.isArray(selected.payload.exact_energies_hartree) ? (selected.payload.exact_energies_hartree as number[]).map((e) => e.toFixed(6)).join(', ') : '—'}</p>
                  <p>Root errors (mHa): {Array.isArray(selected.payload.root_errors_mha) ? (selected.payload.root_errors_mha as number[]).map((e) => e.toFixed(4)).join(', ') : '—'}</p>
                </div>
              )}
            </div>
          )}
          {tab === 'export' && (
            <div className="space-y-3">
              <h3 className="font-medium">Standard export & provenance bundle</h3>
              <div className="flex flex-wrap gap-2">
                <Button disabled={!built.ok || busy !== null} onClick={() => runDirect('/api/chemistry/export', 'chemistry_export', { format: 'qcschema' }, 'QCSchema export')}>
                  Export QCSchema projection
                </Button>
                <Button disabled={!built.ok || busy !== null} variant="secondary" onClick={() => runDirect('/api/chemistry/export', 'chemistry_export', { format: 'fcidump' }, 'FCIDUMP export')}>
                  Export FCIDUMP
                </Button>
                <Button disabled={!built.ok || busy !== null} variant="secondary" onClick={() => runDirect('/api/chemistry/vibrational', 'vibrational_analysis', { displacement_angstrom: 0.005 }, 'Vibrational analysis')}>
                  Vibrational analysis
                </Button>
              </div>
              {selected && selected.kind === 'chemistry_export' && (
                <div className="text-sm space-y-1">
                  <p>Format: {String(selected.payload.format)} · size {String(selected.payload.size_bytes)} bytes</p>
                  <p className="break-all text-xs">content sha256: {String(selected.payload.content_sha256 ?? '—')}</p>
                </div>
              )}
            </div>
          )}
          {tab === 'chem-bio' && (
            <div className="space-y-3">
              <h3 className="font-medium flex items-center gap-2"><Beaker className="h-4 w-4" /> Chem-bio computational lead</h3>
              <TextArea label="Protein PDB/mmCIF" rows={5} value={proteinPdb} onChange={(e) => setProteinPdb(e.target.value)} placeholder="ATOM ..." />
              <Field label="Ligand SMILES" value={ligandSmiles} onChange={(e) => setLigandSmiles(e.target.value)} placeholder="CCO" />
              <div className="grid grid-cols-2 gap-2">
                <Field label="Ligand name (optional)" value={ligandName} onChange={(e) => setLigandName(e.target.value)} />
                <Field label="Cutoff (Å)" value={cutoff} onChange={(e) => setCutoff(e.target.value)} />
              </div>
              <Button disabled={!proteinPdb.trim() || !ligandSmiles.trim() || busy !== null} onClick={runChemBio}>
                Run chem-bio contact & ADMET lead
              </Button>
              {selected && selected.kind === 'chem_bio_lead' && (
                <div className="text-sm space-y-1">
                  <p>Contacts: {String(selected.payload.contact_count ?? 0)} ({String(selected.payload.contact_atom_set ?? '')})</p>
                  <p>Binding: {String(selected.payload.binding_claim ?? 'not_assessed')} · computational lead only</p>
                  <p className="text-xs text-muted-foreground">Residues: {Array.isArray(selected.payload.contact_residues) ? (selected.payload.contact_residues as string[]).slice(0, 8).join(', ') || 'none' : 'none'}</p>
                </div>
              )}
            </div>
          )}
          {busy && <p className="text-xs text-info" role="status">Running {busy}…</p>}
          {error && <p className="text-xs text-danger flex items-center gap-1" role="alert"><AlertTriangle className="h-3 w-3" /> {error}</p>}
          {notice && <p className="text-xs text-success flex items-center gap-1" role="status"><Check className="h-3 w-3" /> {notice}</p>}
        </div>
      </div>

      {runs.length === 0 ? (
        <div className="rounded-lg border border-dashed p-6 text-sm text-muted-foreground">
          No chemistry result yet. Enter or load a canonical problem, then run a closed chemistry operation. No measured or computed result is pre-filled.
        </div>
      ) : (
        <div className="grid gap-4 lg:grid-cols-2">
          <div className="rounded-lg border p-4 space-y-2">
            <h3 className="font-medium">Run history & claim ladder</h3>
            <ul className="text-sm space-y-1">
              {runs.map((r) => (
                <li key={r.id}>
                  <button type="button" className={`underline ${selected?.id === r.id ? 'font-semibold' : ''}`} onClick={() => setSelectedRunId(r.id)}>
                    {r.label}: {formatHartree(r.energyHartree)} · Δ {formatMha(r.deltaMha)}
                  </button>
                </li>
              ))}
            </ul>
            {selected && (
              <div className="space-y-2">
                <p className="text-xs text-muted-foreground">Evidence class: {selected.evidenceClass}</p>
                <ul className="space-y-1" aria-label="Claim ladder">
                  {ladder.map((step) => (
                    <li key={step.label} className="text-xs flex items-center gap-2">
                      <span className={`inline-block h-2 w-2 rounded-full ${step.status === 'pass' ? 'bg-success' : step.status === 'fail' ? 'bg-danger' : 'bg-muted'}`} />
                      <strong>{step.label}</strong>: {step.detail}
                    </li>
                  ))}
                </ul>
                {selected.provenanceSchema ? (
                  <p className="text-xs break-all">provenance: {selected.provenanceSchema} · hash {selected.deterministicHash ?? 'n/a'}</p>
                ) : (
                  <p className="text-xs text-warning">No provenance marker on this record; not presented as verified.</p>
                )}
              </div>
            )}
          </div>
          <div className="rounded-lg border p-4 space-y-2">
            <h3 className="font-medium">Comparison (descriptive only)</h3>
            {comparison ? (
              <div className="text-sm space-y-1">
                <p>Energy Δ (latest − previous): {formatHartree(comparison.energyDeltaHartree as number | null)}</p>
                <p>Delta-to-anchor Δ: {formatMha(comparison.deltaMhaDelta as number | null)}</p>
                <p className="text-xs text-muted-foreground">{String(comparison.note)}</p>
              </div>
            ) : (
              <p className="text-sm text-muted-foreground">Run at least two operations to compare; comparison never asserts improvement or advantage.</p>
            )}
            {selected?.kind === 'classical_challenger' && Array.isArray(selected.payload.methods) && (
              <div className="text-xs space-y-1">
                <p className="font-medium">Classical method ladder</p>
                {(selected.payload.methods as Array<Record<string, unknown>>).map((m, idx) => (
                  <p key={idx}>{String(m.method)}: {m.success ? formatHartree(m.energy_hartree as number) : `failed (${String(m.error || 'error')})`}</p>
                ))}
              </div>
            )}
          </div>
        </div>
      )}
    </section>
  );
}
