'use client';

import React, { useState } from 'react';
import { KeyRound, Radio } from 'lucide-react';
import {
  fetchJob,
  jobStatusLabel,
  launchQAOAHardware,
  launchPESHardware,
  launchSpinChainHardware,
  launchVQEHardware,
  prepareQAOAHardware,
  preparePESHardware,
  prepareSpinChainHardware,
  prepareVQEHardware,
  type FrontierQemOptions,
  type HardwarePrepareResult,
} from '@/lib/api';
import { createSignedSpendMandateWithCustody } from '@/lib/mandates';
import { verifySpendMandate } from '@/lib/api';
import { publishInvalidation, subscribeInvalidation } from '@/domain/invalidation';
import { Badge } from '@/components/ui/Badge';
import { Button } from '@/components/ui/Button';
import { Checkbox, Field, Select } from '@/components/ui/Forms';
import ConfirmDialog from '@/components/common/ConfirmDialog';
import type { Job } from '@/types';
import { formatDecimal, formatUSD } from '@/lib/format-science';

const FRONTIER_QEM_OPTIONS = [
  { value: 'NONE', label: 'None (raw baseline)' },
  { value: 'AUTO', label: 'AUTO (autonomous power-gated advisor)' },
  { value: 'CDR', label: 'CDR (ISA virtual-RZ Clifford regression)' },
  { value: 'VNCDR', label: 'vnCDR (variable-noise CDR)' },
  { value: 'VD', label: 'VD + M3 (transversal virtual distillation)' },
  { value: 'EV', label: 'EV + M3 (echo verification)' },
  { value: 'SQD', label: 'SQD (sample-based quantum diagonalization)' },
  { value: 'QSE', label: 'QSE (quantum subspace expansion)' },
  { value: 'PEA', label: 'PEA (probabilistic error amplification)' },
  { value: 'PEC', label: 'PEC (probabilistic error cancellation)' },
  { value: 'ZNE', label: 'ZNE (legacy stratified folding)' },
];

/** Operator-facing governed launch for a measured source job.
 * Preparation returns the exact parent binding; the browser key signs only
 * that binding, and the Go rail remains the authority on mandate admission,
 * fidelity, spend, and settlement. */
export function HardwareLaunchPanel({
  sessionId,
  tenantId,
  sourceJob,
}: {
  sessionId: string | null;
  tenantId?: string | null;
  sourceJob: Job | null;
}) {
  const [backend, setBackend] = useState('ibm_fez');
  const [jurisdiction, setJurisdiction] = useState('ZM');
  const [budget, setBudget] = useState('1.00');
  const [shots, setShots] = useState('1024');
  const [loop, setLoop] = useState(false);
  const [mitigation, setMitigation] = useState('NONE');
  const [cdrMode, setCdrMode] = useState<'global' | 'per_group'>('global');
  const [ansatzFamily, setAnsatzFamily] = useState<'' | 'givens' | 'lucj' | 'hea'>('');
  const [liveReadoutCal, setLiveReadoutCal] = useState(false);
  const [symmetryVerification, setSymmetryVerification] = useState(false);
  const [qwcGrouping, setQwcGrouping] = useState(false);
  const [enforcePowerGate, setEnforcePowerGate] = useState(true);
  const [prepared, setPrepared] = useState<HardwarePrepareResult | null>(null);
  const [preparedFingerprint, setPreparedFingerprint] = useState<string | null>(null);
  const [launched, setLaunched] = useState<Job | null>(null);
  const [busy, setBusy] = useState(false);
  const [confirmLaunch, setConfirmLaunch] = useState(false);
  const [watchJobId, setWatchJobId] = useState<string | null>(null);
  const [note, setNote] = useState<string | null>(null);
  const mountedRef = React.useRef(true);
  const cancelPollRef = React.useRef(false);

  React.useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      cancelPollRef.current = true;
    };
  }, []);

  const currentFingerprint = JSON.stringify({
    sessionId,
    sourceJobId: sourceJob?.id ?? null,
    backend: backend.trim(),
    jurisdiction: jurisdiction.trim(),
    budget,
    shots,
    loop,
    mitigation,
    cdrMode,
    ansatzFamily,
    liveReadoutCal,
    symmetryVerification,
    qwcGrouping,
    enforcePowerGate,
  });
  const bindingFresh = Boolean(prepared && preparedFingerprint === currentFingerprint);

  React.useEffect(() => {
    if (!watchJobId || !sessionId) return;
    let alive = true;
    const refresh = async () => {
      const updated = await fetchJob(watchJobId, sessionId);
      if (!alive || !updated) return;
      setLaunched(updated);
      const st = jobStatusLabel(updated.status).toUpperCase();
      if (st !== 'QUEUED' && st !== 'RUNNING') {
        setWatchJobId(null);
      }
    };
    const unsub = subscribeInvalidation(['jobs'], refresh);
    void refresh();
    const timer = setTimeout(() => {
      if (alive) setNote('The hardware job is still queued or running; the server will refresh this card when it settles.');
    }, 120_000);
    return () => { alive = false; unsub(); clearTimeout(timer); };
  }, [watchJobId, sessionId]);

  if (!sourceJob || jobStatusLabel(sourceJob.status) !== 'COMPLETED') return null;
  const result = sourceJob.result_json && typeof sourceJob.result_json === 'object'
    ? sourceJob.result_json as Record<string, unknown>
    : {};
  const sourceKind = sourceJob.job_type;
  if (!['spin_chain', 'vqe_run', 'qaoa_run', 'vqe_pes'].includes(sourceKind)) return null;
  if (sourceKind === 'spin_chain' && result.state_mode === 'exact') {
    return (
      <div className="rounded-card border border-border bg-surface p-4 text-[12px] text-muted">
        Exact-state spin sources are simulator-only: their QASM contains reset gates that QASM2 cannot carry to hardware. Use a VQE-mode source for governed QPU launch.
      </div>
    );
  }

  const maxBudget = Number(budget);
  const canPrepare = Boolean(sessionId && backend.trim() && Number.isFinite(maxBudget) && maxBudget > 0 && Number(shots) >= 128);
  const canSign = Boolean(bindingFresh && tenantId && sessionId && canPrepare);
  const effectiveMitigation = loop || mitigation === 'NONE' ? false : mitigation;

  const qemOptions = (): FrontierQemOptions | undefined => {
    if (sourceKind !== 'vqe_run' || loop) return undefined;
    const opts: FrontierQemOptions = {};
    if (effectiveMitigation && (mitigation === 'CDR' || mitigation === 'VNCDR' || mitigation === 'AUTO') && cdrMode !== 'global') {
      opts.cdrMode = cdrMode;
    }
    if (ansatzFamily) opts.ansatzFamily = ansatzFamily;
    if (liveReadoutCal) opts.liveReadoutCal = true;
    if (symmetryVerification) opts.symmetryVerification = true;
    if (qwcGrouping) opts.qwcGrouping = true;
    if (!enforcePowerGate) opts.enforcePowerGate = false;
    return Object.keys(opts).length > 0 ? opts : undefined;
  };

  const prepare = async () => {
    if (!sessionId || !canPrepare) return;
    setBusy(true); setNote(null); setLaunched(null);
    try {
      const opts = qemOptions();
      const prep = sourceKind === 'vqe_run'
        ? prepareVQEHardware(sessionId, sourceJob.id, backend.trim(), Number(shots), loop, effectiveMitigation, opts)
        : sourceKind === 'qaoa_run'
          ? prepareQAOAHardware(sessionId, sourceJob.id, backend.trim(), Number(shots), loop)
          : sourceKind === 'vqe_pes'
            ? preparePESHardware(sessionId, sourceJob.id, backend.trim(), Number(shots), effectiveMitigation)
            : prepareSpinChainHardware(sessionId, sourceJob.id, backend.trim(), Number(shots));
      const prepResult = await prep;
      if (!mountedRef.current) return;
      setPrepared(prepResult);
      setPreparedFingerprint(currentFingerprint);
    } catch (err) {
      if (mountedRef.current) setNote(err instanceof Error ? err.message : String(err));
    } finally {
      if (mountedRef.current) setBusy(false);
    }
  };

  const signAndLaunch = async () => {
    if (!prepared || !bindingFresh || !sessionId || !tenantId || !canPrepare) {
      setNote('Launch parameters changed after Prepare binding. Re-prepare the binding before signing.');
      return;
    }
    cancelPollRef.current = false;
    setBusy(true); setNote(null);
    try {
      const mandate = await createSignedSpendMandateWithCustody({
        tenantId, jobHash: prepared.binding, maxBudgetUsd: maxBudget, ttlSeconds: 900,
      });
      const verified = await verifySpendMandate(mandate);
      if (!verified.valid || !verified.receipt) {
        throw new Error(verified.error || 'mandate verification returned no ledger receipt');
      }
      const opts = qemOptions();
      const launch = sourceKind === 'vqe_run'
        ? launchVQEHardware(sessionId, sourceJob.id, verified.receipt, backend.trim(), Number(shots), maxBudget, `ui-vqe-hw-${Date.now()}`, jurisdiction.trim() || 'ZM', loop, effectiveMitigation, opts)
        : sourceKind === 'qaoa_run'
          ? launchQAOAHardware(sessionId, sourceJob.id, verified.receipt, backend.trim(), Number(shots), maxBudget, `ui-qaoa-hw-${Date.now()}`, jurisdiction.trim() || 'ZM', loop)
          : sourceKind === 'vqe_pes'
            ? launchPESHardware(sessionId, sourceJob.id, verified.receipt, backend.trim(), Number(shots), maxBudget, `ui-pes-hw-${Date.now()}`, jurisdiction.trim() || 'ZM', effectiveMitigation)
            : launchSpinChainHardware(sessionId, sourceJob.id, verified.receipt, backend.trim(), Number(shots), maxBudget, `ui-spin-hw-${Date.now()}`, jurisdiction.trim() || 'ZM');
      const job = await launch;
      if (!job) throw new Error('launch returned no job');
      if (mountedRef.current) setLaunched(job);
      setWatchJobId(job.id);
      publishInvalidation(new Set(['campaign', 'jobs', 'obligations', 'loops', 'cost']));
    } catch (err) {
      if (mountedRef.current) setNote(err instanceof Error ? err.message : String(err));
    } finally {
      if (mountedRef.current) setBusy(false);
    }
  };



  const launchedResult = launched?.result_json && typeof launched.result_json === 'object'
    ? launched.result_json as Record<string, unknown>
    : null;
  const powerGate = launchedResult?.power_gate && typeof launchedResult.power_gate === 'object'
    ? launchedResult.power_gate as Record<string, unknown>
    : null;

  return (
    <div className="rounded-card border border-warning-edge bg-warning-wash p-4 space-y-3" aria-label="Governed hardware launch">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          <Radio className="w-4 h-4 text-warning-ink" />
          <span className="text-label font-semibold text-text">Governed QPU launch</span>
        </div>
        {effectiveMitigation && <Badge tone="info">QEM: {effectiveMitigation}</Badge>}
      </div>
      <p className="text-[12px] text-muted">Prepares the exact {sourceKind === 'vqe_run' ? 'VQE' : sourceKind === 'qaoa_run' ? 'QAOA' : sourceKind === 'vqe_pes' ? 'PES' : 'spin-chain'} parent binding, signs it with the browser WebCrypto key, then submits through mandate, fidelity, reservation, and settlement gates. Nothing here bypasses the Go rail.</p>
      <div className="grid grid-cols-2 gap-2 text-[12px]">
        <Field label="Backend" aria-label="Hardware backend" value={backend} onChange={(e) => setBackend(e.target.value)} />
        <Field label="Max budget USD" aria-label="Hardware max budget" value={budget} onChange={(e) => setBudget(e.target.value)} />
        <Field label="Shots" aria-label="Hardware shots" value={shots} onChange={(e) => setShots(e.target.value)} />
        <Field label="Jurisdiction" aria-label="Hardware jurisdiction" value={jurisdiction} onChange={(e) => setJurisdiction(e.target.value)} />
        {sourceKind !== 'spin_chain' && sourceKind !== 'vqe_pes' && (
          <div className="col-span-2">
            <Checkbox
              label="Hardware-in-the-loop optimizer (bounded)"
              aria-label="Hardware loop"
              checked={loop}
              onChange={(e) => {
                setLoop(e.target.checked);
                if (e.target.checked) setMitigation('NONE');
              }}
            />
          </div>
        )}
        {sourceKind !== 'spin_chain' && sourceKind !== 'qaoa_run' && (
          <div className="col-span-2 space-y-2">
            <Select
              label="Frontier QEM strategy"
              aria-label="Frontier QEM strategy"
              value={mitigation}
              disabled={loop}
              onChange={(e) => setMitigation(e.target.value)}
              options={FRONTIER_QEM_OPTIONS}
            />
            {sourceKind === 'vqe_run' && !loop && (
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                <Select
                  label="Ansatz family"
                  aria-label="Hardware ansatz family"
                  value={ansatzFamily}
                  onChange={(e) => setAnsatzFamily(e.target.value as '' | 'givens' | 'lucj' | 'hea')}
                  options={[
                    { value: '', label: 'Source job ansatz (default)' },
                    { value: 'givens', label: 'Givens (2-CX minimal H2)' },
                    { value: 'lucj', label: 'LUCJ (fermionic active space)' },
                    { value: 'hea', label: 'HEA (hardware-efficient)' },
                  ]}
                />
                {(mitigation === 'CDR' || mitigation === 'VNCDR' || mitigation === 'AUTO') && (
                  <Select
                    label="CDR regression mode"
                    aria-label="CDR regression mode"
                    value={cdrMode}
                    onChange={(e) => setCdrMode(e.target.value as 'global' | 'per_group')}
                    options={[
                      { value: 'global', label: 'Global ODR CDR' },
                      { value: 'per_group', label: 'Per-QWC-group CDR' },
                    ]}
                  />
                )}
                <div className="sm:col-span-2 flex flex-wrap gap-3 pt-1">
                  <Checkbox label="Live 4×4 readout cal" checked={liveReadoutCal} onChange={(e) => setLiveReadoutCal(e.target.checked)} />
                  <Checkbox label="Z2 symmetry filter" checked={symmetryVerification} onChange={(e) => setSymmetryVerification(e.target.checked)} />
                  <Checkbox label="QWC Pauli grouping" checked={qwcGrouping} onChange={(e) => setQwcGrouping(e.target.checked)} />
                  <Checkbox label="Enforce statistical power gate" checked={enforcePowerGate} onChange={(e) => setEnforcePowerGate(e.target.checked)} />
                </div>
              </div>
            )}
          </div>
        )}
      </div>
      <p className="text-[12px] text-muted">Vendor price is not exposed before dispatch. Set the operator max budget explicitly; the parent rail enforces it against the signed mandate, reserving it before any QPU batch.</p>
      {!tenantId && <p role="alert" className="text-[12px] text-warning-ink">No lab tenant on this session: signing is disabled.</p>}
      {note && <p role="alert" className="text-[12px] text-danger-ink">{note}</p>}
      <div className="flex flex-wrap gap-2">
        <Button size="compact" variant="secondary" onClick={() => void prepare()} disabled={busy || !canPrepare}>
          <Radio className="w-3.5 h-3.5" /> Prepare binding
        </Button>
        <Button size="compact" variant="primary" onClick={() => setConfirmLaunch(true)} disabled={busy || !canSign}>
          <KeyRound className="w-3.5 h-3.5" /> Sign &amp; launch
        </Button>
        {busy && launched && (
          <Button
            size="compact"
            variant="ghost"
            onClick={() => {
              cancelPollRef.current = true;
              setNote('Stopped watching job status locally; check Jobs in Inspector for final settlement.');
            }}
          >
            Stop watching
          </Button>
        )}
      </div>
      {prepared && !bindingFresh && (
        <p role="status" className="text-[12px] text-warning-ink">
          Parameters changed since Prepare binding — re-prepare before signing.
        </p>
      )}
      {prepared && (
        <div className="rounded-row bg-card border border-border p-2 text-[12px] font-code space-y-1 break-all">
          <div>binding {prepared.binding.slice(0, 22)}…</div>
          <div>backend {String(prepared.spec.requested_backend || backend)} · shots {String(prepared.spec.shots || shots)} · max ${String(prepared.spec.max_cost_usd || budget)}</div>
          {prepared.pricing && (
            <div>
              {prepared.pricing.available === true
                ? `pricing ${String(prepared.pricing.plan || 'reviewed')} · ${String(prepared.pricing.pricing_type || 'rate')} · estimated $${String(prepared.pricing.estimated_usd ?? 'unknown')}`
                : `pricing unavailable · ${String(prepared.pricing.reason || 'no reviewed QPU rate row')}`}
            </div>
          )}
        </div>
      )}
      {launched && (
        <div className="rounded-row bg-card border border-border p-2 text-[12px] space-y-0.5">
          <div>
            hardware job {launched.id.slice(0, 8)} · {launched.status}
            {typeof launchedResult?.mitigation_method === 'string' && launchedResult.mitigation_method
              ? ` · ${launchedResult.mitigation_method}`
              : ''}
          </div>
          {jobStatusLabel(launched.status) === 'COMPLETED' && typeof launchedResult?.hardware_job_id === 'string' && (
            <div>vendor job {String(launchedResult.hardware_job_id)}</div>
          )}
          {powerGate && (
            <div className="font-code text-muted">
              power gate: {String(
                powerGate.verdict
                ?? (typeof powerGate.power_ok === 'boolean' ? (powerGate.power_ok ? 'PASS' : 'UNDERPOWERED')
                  : (powerGate.sufficient ? 'PASS' : 'UNDERPOWERED')),
              )}
              {typeof (powerGate.predicted_se_mha ?? powerGate.estimated_se_mha) === 'number'
                ? ` · est SE ${formatDecimal(Number(powerGate.predicted_se_mha ?? powerGate.estimated_se_mha), 2)} mHa`
                : ''}
              {typeof powerGate.recommendation === 'string' && powerGate.recommendation
                ? ` — ${powerGate.recommendation}`
                : ''}
            </div>
          )}
          {jobStatusLabel(launched.status) === 'FAILED' && <div className="text-danger-ink">failed — see the job record</div>}
          {jobStatusLabel(launched.status) === 'INTERRUPTED' && <div className="text-warning-ink">interrupted — this host stopped before the run finished</div>}
          {jobStatusLabel(launched.status) === 'OUTCOME_UNKNOWN' && <div className="text-warning-ink">outcome unknown — the vendor was not confirmed, and the reservation is held</div>}
        </div>
      )}
      <ConfirmDialog
        open={confirmLaunch}
        title="Sign and launch on hardware?"
        body={`This signs a spend mandate up to ${formatUSD(Number(maxBudget))} and reserves it before any QPU batch on ${backend.trim() || 'the selected backend'}. Vendor price is not exposed before dispatch; the reservation is a ceiling, not a bill.`}
        requireText="launch"
        confirmLabel="Sign and launch"
        danger
        busy={busy}
        error={note}
        onCancel={() => setConfirmLaunch(false)}
        onConfirm={async () => {
          setConfirmLaunch(false);
          await signAndLaunch();
        }}
      />
    </div>
  );
}
