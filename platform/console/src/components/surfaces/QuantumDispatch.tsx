'use client';

import React, { useState, useEffect, useCallback, useMemo, useRef } from 'react';
import { acceptWrite, newWriteRequestId, settleWrite, writeSettlementLabel, IDLE_WRITE, type WriteSettlement } from '@/domain/write-settlement';
import { Zap, Play, Ban, RefreshCw, Receipt, FlaskConical, Upload, Download } from 'lucide-react';
import {
  submitQuantumJob,
  fetchCapabilities,
  fetchQuantumJob,
  cancelQuantumJob,
  fetchLedgerExport,
  fetchJobs,
  type CapabilitiesPayload,
} from '@/lib/api';
import type { Job } from '@/types';
import { CryptographicMandateCardWidget } from '@/components/widgets/CryptographicMandateCardWidget';
import { useQuantumSettingsProjection } from '@/domain/useQuantumSettingsProjection';
import { Button } from '@/components/ui/Button';
import { Checkbox, Field, Select } from '@/components/ui/Forms';
import { CircuitDiagram } from '@/components/common/CircuitDiagram';

const LazyBloodShaderViewport = React.lazy(() => import('@/components/common/BloodShaderViewport'));

const BELL_QASM = `OPENQASM 2.0;
include "qelib1.inc";
qreg q[2];
creg c[2];
h q[0];
cx q[0], q[1];
measure q -> c;`;

const DEFAULT_QUBO = `[
  [-1.0, 2.0],
  [0.0, -1.0]
]`;

// Human quantum dispatch (R-34 console surface). Flow: pick backend →
// estimate (dry-run: full validation, no spend, no enqueue) → mandate
// card when the estimate is non-zero → dispatch (idempotency key minted
// per human intent) → poll status → cancel if needed. Every refusal
// renders verbatim; nothing here can invent a result.

// Poll tuning: base cadence, backoff multiplier + ceiling (same shape as
// FleetRadar's 1.5×/15 s discipline), and the consecutive-transport-loss
// budget after which polling pauses with an explicit Resume.
const POLL_BASE_MS = 5000;
const POLL_BACKOFF_FACTOR = 1.5;
const POLL_MAX_DELAY_MS = 15000;
const POLL_MAX_TRANSPORT_FAILURES = 5;
export function QuantumDispatch({
  sessionId,
  tenantId,
}: {
  sessionId: string | null;
  tenantId?: string;
}) {
  const { data: quantumSettings } = useQuantumSettingsProjection();
  const backends = quantumSettings?.backends ?? [];
  const defaultProvider = typeof quantumSettings?.settings?.default_backend === 'string' ? quantumSettings.settings.default_backend : 'local-simulator';
  const [providerDraft, setProvider] = useState('');
  // F-22: route the estimate through a configured per-harness backend or declared capability harness.
  const harnessMap = (quantumSettings?.settings?.harness_backends ?? {}) as Record<string, string>;
  const [declaredHarnesses, setDeclaredHarnesses] = useState<string[]>([]);
  const [harness, setHarness] = useState('');
  const [mitigationAdvisor, setMitigationAdvisor] = useState<'AUTO' | 'NONE' | 'CDR' | 'VNCDR' | 'VD' | 'EV' | 'M3' | 'ZNE'>('AUTO');
  const [enforcePowerGate, setEnforcePowerGate] = useState(true);
  const provider = providerDraft || defaultProvider;
  useEffect(() => {
    let live = true;
    fetchCapabilities()
      .then((caps: CapabilitiesPayload | null) => {
        if (!live || !Array.isArray(caps?.harnesses)) return;
        const names = caps.harnesses
          .map((h) => (typeof h === 'string' ? h : typeof h === 'object' && h && 'name' in h ? String((h as { name?: unknown }).name ?? '') : ''))
          .filter(Boolean);
        setDeclaredHarnesses(names);
      })
      .catch(() => {});
    return () => { live = false; };
  }, []);
  const [qasm, setQasm] = useState(BELL_QASM);
  const [shots, setShots] = useState(1024);
  const [jurisdictions, setJurisdictions] = useState('US, UK, EU, CA, DE');
  const [exportClass, setExportClass] = useState('allied');
  const defaultsApplied = useRef(false);
  useEffect(() => {
    if (defaultsApplied.current) return;
    const sj = quantumSettings?.settings?.default_jurisdictions;
    const se = quantumSettings?.settings?.default_export_class;
    // Defer to a microtask so the async settings read never triggers a
    // synchronous cascading render inside the effect body.
    queueMicrotask(() => {
      if (defaultsApplied.current) return;
      let applied = false;
      if (Array.isArray(sj)) {
        setJurisdictions(sj.filter((x): x is string => typeof x === 'string').join(', '));
        applied = true;
      }
      if (typeof se === 'string' && se) {
        setExportClass(se);
        applied = true;
      }
      if (applied) defaultsApplied.current = true;
    });
  }, [quantumSettings?.settings]);
  const [estimating, setEstimating] = useState(false);
  const [estimate, setEstimate] = useState<Record<string, unknown> | null>(null);
  const [fidelity, setFidelity] = useState<Record<string, unknown> | null>(null);
  const [estimateError, setEstimateError] = useState<string | null>(null);
  const [mandateRef, setMandateRef] = useState<string | null>(null);
  const [dispatching, setDispatching] = useState(false);
  const [jobId, setJobId] = useState<string | null>(null);
  const [jobStatus, setJobStatus] = useState<string | null>(null);
  const [jobResult, setJobResult] = useState<Record<string, unknown> | null>(null);
  const [jobError, setJobError] = useState<string | null>(null);
  const [recentJobs, setRecentJobs] = useState<Job[]>([]);
  const [dispatchWrite, setDispatchWrite] = useState<WriteSettlement>(IDLE_WRITE);
  const [cancelWrite, setCancelWrite] = useState<WriteSettlement>(IDLE_WRITE);
  const [cancelNote, setCancelNote] = useState<string | null>(null);
  const [refunds, setRefunds] = useState<Array<Record<string, unknown>>>([]);
  // Poll discipline (mirrors FleetRadar): a chained setTimeout (never a
  // fixed setInterval) with exponential backoff on transport loss, a
  // visibility gate, and an explicit pause-with-resume after repeated
  // transport failures — a dead backend must not spin the loop forever.
  const [pollPaused, setPollPaused] = useState(false);
  const pollRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const pollFailsRef = useRef(0);
  const pollDelayRef = useRef(POLL_BASE_MS);
  const pollJobIdRef = useRef<string | null>(null);

  useEffect(() => {
    return () => {
      if (pollRef.current) clearTimeout(pollRef.current);
    };
  }, []);

  const stopPoll = useCallback(() => {
    if (pollRef.current) {
      clearTimeout(pollRef.current);
      pollRef.current = null;
    }
  }, []);

  const pollJob = useCallback((id: string) => {
    stopPoll();
    pollJobIdRef.current = id;
    pollFailsRef.current = 0;
    pollDelayRef.current = POLL_BASE_MS;
    setPollPaused(false);
    const schedule = (ms: number) => {
      pollRef.current = setTimeout(() => void tick(), ms);
    };
    const tick = async () => {
      // Visibility gate: no polling while the tab is hidden — reschedule
      // without counting a failure (same as FleetRadar / HF hub).
      if (typeof document !== 'undefined' && document.visibilityState === 'hidden') {
        if (pollJobIdRef.current === id) schedule(2000);
        return;
      }
      const st = await fetchQuantumJob(id);
      if (pollJobIdRef.current !== id) return;
      if (!st) {
        pollFailsRef.current += 1;
        if (pollFailsRef.current >= POLL_MAX_TRANSPORT_FAILURES) {
          stopPoll();
          setPollPaused(true);
          setJobError('backend unreachable — polling paused');
          return;
        }
        setJobError('Status fetch failed (transport).');
        pollDelayRef.current = Math.min(pollDelayRef.current * POLL_BACKOFF_FACTOR, POLL_MAX_DELAY_MS);
        schedule(pollDelayRef.current);
        return;
      }
      if (!st.ok) {
        setJobError(String(st.error ?? 'unknown status error'));
        stopPoll();
        return;
      }
      pollFailsRef.current = 0;
      pollDelayRef.current = POLL_BASE_MS;
      const status = String(st.status ?? 'unknown');
      setJobStatus(status);
      const rawResult =
        st.result && typeof st.result === 'object'
          ? (st.result as Record<string, unknown>)
          : null;
      if (rawResult) {
        setJobResult(rawResult);
      }
      if (status === 'failed' && rawResult && typeof rawResult.error === 'string') {
        setJobError(rawResult.error);
      }
      if (status !== 'queued' && status !== 'running') {
        stopPoll();
        return;
      }
      schedule(POLL_BASE_MS);
    };
    void tick();
  }, [stopPoll]);

  const [quoteFingerprint, setQuoteFingerprint] = useState<string | null>(null);
  const currentFingerprint = useMemo(
    () => JSON.stringify({ sessionId: sessionId ?? null, provider, qasm, shots, mitigationAdvisor, enforcePowerGate }),
    [sessionId, provider, qasm, shots, mitigationAdvisor, enforcePowerGate],
  );
  const quoteFresh = estimate != null && quoteFingerprint === currentFingerprint;

  const onEstimate = useCallback(async () => {
    setEstimating(true);
    setEstimateError(null);
    setEstimate(null);
    setFidelity(null);
    setMandateRef(null);
    setQuoteFingerprint(null);
    const fingerprint = JSON.stringify({ sessionId: sessionId ?? null, provider, qasm, shots, mitigationAdvisor, enforcePowerGate });
    const res = await submitQuantumJob({
      session_id: sessionId ?? undefined,
      qasm,
      provider,
      shots,
      idempotency_key: `estimate-${Date.now()}`,
      dry_run: true,
      mitigation: mitigationAdvisor,
      enforce_power_gate: enforcePowerGate,
      caller_jurisdictions: jurisdictions.split(',').map((x) => x.trim()).filter(Boolean),
      caller_export_class: exportClass,
    });
    setEstimating(false);
    if (!res.ok) {
      setEstimateError(res.error ?? 'Estimate refused.');
      return;
    }
    if (res.admitted === false) {
      setEstimateError(res.reason || res.error || 'Dry-run estimate refused by admission guardrail.');
      return;
    }
    setEstimate((res.estimate ?? {}) as Record<string, unknown>);
    setFidelity((res.fidelity ?? {}) as Record<string, unknown>);
    setQuoteFingerprint(fingerprint);
  }, [qasm, provider, shots, sessionId, jurisdictions, exportClass, mitigationAdvisor, enforcePowerGate]);

  // A quote is only valid for the exact provider/QASM/shots/session it was
  // produced from (2026-10-26 audit UI-01). Editing any of them makes the
  // quote stale: the mandate and Dispatch disable until a fresh estimate.
  const estCost = quoteFresh && typeof estimate?.estimated_usd === 'number'
    ? estimate.estimated_usd
    : null;

  // Wave-2 money copy: the Dispatch button restates the ALREADY-COMPUTED
  // estimate at 2dp with the provider — no new fetching, no invented
  // figure (falls back to the generic label while unpriced/stale).
  // Exception: the dry-run quote line above stays 6dp by spec.
  const dispatchPriced = quoteFresh && estCost != null;
  const dispatchLabel = dispatching
    ? dispatchPriced
      ? `Dispatching — $${(estCost as number).toFixed(2)} on ${provider}…`
      : 'Dispatching…'
    : dispatchPriced
      ? `Dispatch — $${(estCost as number).toFixed(2)} on ${provider}`
      : 'Dispatch job';
  const onDispatch = useCallback(async () => {
    if (!quoteFresh || estCost == null) {
      setJobError('The estimate is stale or unpriced: re-run Estimate for the current provider/QASM/shots/session.');
      return;
    }
    setDispatching(true);
    setJobError(null);
    setCancelNote(null);
    const key = newWriteRequestId();
    setDispatchWrite(acceptWrite(key, 'submitting job'));
    const res = await submitQuantumJob({
      session_id: sessionId ?? undefined,
      qasm,
      provider,
      shots,
      idempotency_key: key,
      dry_run: false,
      mitigation: mitigationAdvisor,
      enforce_power_gate: enforcePowerGate,
      mandate_ref: mandateRef ?? undefined,
      caller_jurisdictions: jurisdictions.split(',').map((x) => x.trim()).filter(Boolean),
      caller_export_class: exportClass,
    });
    setDispatching(false);
    if (!res.ok || !res.job_id) {
      setDispatchWrite(settleWrite(key, res.unknown ? 'unknown' : 'refused', res.error ?? 'dispatch not confirmed'));
      setJobError(res.error ?? 'Dispatch refused.');
      return;
    }
    setDispatchWrite(settleWrite(key, 'applied', `job ${res.job_id.slice(0, 8)} queued`));
    setJobId(res.job_id);
    setJobStatus('queued');
    setJobResult(null);
    pollJob(res.job_id);
  }, [qasm, provider, shots, sessionId, mandateRef, pollJob, quoteFresh, estCost, jurisdictions, exportClass, mitigationAdvisor, enforcePowerGate]);

  const onCancel = useCallback(async () => {
    if (!jobId) return;
    const requestId = newWriteRequestId();
    setCancelWrite(acceptWrite(requestId, 'cancel requested'));
    const res = await cancelQuantumJob(jobId, 'operator cancel from console');
    if (!res.ok) {
      setCancelWrite(settleWrite(requestId, res.unknown ? 'unknown' : 'refused', res.error ?? 'cancel not confirmed'));
      setCancelNote(`Cancel ${res.unknown ? 'unconfirmed' : 'refused'}: ${res.error ?? 'unknown'}`);
      return;
    }
    setCancelWrite(settleWrite(
      requestId,
      'applied',
      res.provider_recall_attempted ? 'fenced; vendor recall attempted' : 'fenced cooperatively',
    ));
    setCancelNote(
      res.provider_recall_attempted
        ? `Fenced + vendor recall attempted (${res.provider_recall_status ?? 'unknown'}). Re-check status — running work may complete underneath.`
        : 'Fenced cooperatively. Re-check status — running work may complete underneath.',
    );
    pollJob(jobId);
  }, [jobId, pollJob]);

  useEffect(() => {
    let cancelled = false;
    if (!sessionId) {
      queueMicrotask(() => { if (!cancelled) setRecentJobs([]); });
      return () => { cancelled = true; };
    }
    void fetchJobs(sessionId).then((all) => {
      if (cancelled || !Array.isArray(all)) return;
      setRecentJobs(all.filter((j) => j.job_type === 'circuit_run').slice(0, 10));
    }).catch(() => {});
    return () => { cancelled = true; };
  }, [sessionId, jobStatus]);

  const parsedCounts = useMemo(() => {
    const nested =
      jobResult?.result && typeof jobResult.result === 'object'
        ? (jobResult.result as Record<string, unknown>)
        : null;
    const rawCounts =
      jobResult?.counts && typeof jobResult.counts === 'object'
        ? (jobResult.counts as Record<string, unknown>)
        : nested?.counts && typeof nested.counts === 'object'
          ? (nested.counts as Record<string, unknown>)
          : null;
    if (!rawCounts) return [] as Array<{ bitstring: string; count: number; prob: number }>;
    const entries = Object.entries(rawCounts)
      .filter(([, v]) => typeof v === 'number' && Number.isFinite(v))
      .map(([bitstring, v]) => ({ bitstring, count: Number(v) }))
      .sort((a, b) => b.count - a.count);
    const total = entries.reduce((acc, e) => acc + e.count, 0) || 1;
    return entries.map((e) => ({ ...e, prob: e.count / total }));
  }, [jobResult]);

  const handleUploadProgram = (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    if (!file) return;
    void file.text().then((txt) => {
      setQasm(txt);
      setEstimate(null);
      setQuoteFingerprint(null);
    });
    e.target.value = '';
  };

  const downloadJobResultJson = () => {
    if (!jobResult || !jobId) return;
    const blob = new Blob([JSON.stringify({ job_id: jobId, status: jobStatus, result: jobResult }, null, 2)], {
      type: 'application/json;charset=utf-8',
    });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = `quantum-job-${jobId.slice(0, 12)}.json`;
    document.body.appendChild(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  };

  const loadRefunds = useCallback(() => {
    if (!sessionId) return;
    // setState lives in .then continuations only (lint-clean in effects).
    void fetchLedgerExport(sessionId).then((ex) => {
      if (!ex.ok || !ex.events) return;
      setRefunds(
        ex.events.filter((e) => String(e.event_type ?? e.type ?? '').includes('refund')),
      );
    });
  }, [sessionId]);

  useEffect(() => {
    void loadRefunds();
  }, [loadRefunds, jobStatus]);

  const backendReady = (b: { admission_ready?: boolean; dispatch_ready?: boolean; executable_now?: boolean }) =>
    b.admission_ready ?? b.dispatch_ready ?? b.executable_now;
  const executable = backends.filter(backendReady);
  const selectedBackend = backends.find((b) => b.provider === provider);
  const isQuboModality =
    provider === 'dwave-annealing' ||
    selectedBackend?.input_format === 'qubo' ||
    selectedBackend?.modality === 'annealing';

  const handleProviderChange = (nextProvider: string) => {
    setProvider(nextProvider);
    const nextBackend = backends.find((b) => b.provider === nextProvider);
    const nextIsQubo =
      nextProvider === 'dwave-annealing' ||
      nextBackend?.input_format === 'qubo' ||
      nextBackend?.modality === 'annealing';
    if (nextIsQubo && qasm.trim() === BELL_QASM.trim()) {
      setQasm(DEFAULT_QUBO);
    } else if (!nextIsQubo && qasm.trim() === DEFAULT_QUBO.trim()) {
      setQasm(BELL_QASM);
    }
  };

  return (
    <div className="relative rounded-sheet overflow-hidden bg-page border border-border shadow-xl p-7 space-y-5">
      <div className="flex items-center space-x-2.5">
        <Zap className="w-5 h-5 text-warning-ink" />
        <div>
          <h2 className="text-body-strong font-bold text-text font-mono tracking-tight">Human dispatch</h2>
          <p className="text-[12px] text-muted font-sans">
            Estimate first (no spend, no enqueue), mandate when non-zero, then dispatch. Async only — poll for results.
          </p>
        </div>
      </div>

      <div className="grid grid-cols-1 md:grid-cols-2 gap-3">
        <label className="block text-label font-mono text-label-secondary space-y-1.5">
          <span className="uppercase tracking-wider text-[12px]">Harness</span>
          <select
            aria-label="Harness"
            value={harness}
            onChange={(e) => {
              const next = e.target.value;
              setHarness(next);
              const mapped = harnessMap[next];
              if (mapped) setProvider(mapped);
            }}
            className="w-full bg-field border border-border rounded-row px-3 py-2 text-text"
          >
            <option value="">No harness override</option>
            {Array.from(new Set([...Object.keys(harnessMap), ...declaredHarnesses])).map((name) => {
              const mapped = harnessMap[name];
              return (
                <option key={name} value={name}>
                  {mapped ? `${name} → ${mapped}` : `${name} (default: ${defaultProvider})`}
                </option>
              );
            })}
          </select>
        </label>
        <Select
          label="Mitigation Advisor"
          value={mitigationAdvisor}
          onChange={(e) => setMitigationAdvisor(e.target.value as typeof mitigationAdvisor)}
          options={[
            { value: 'AUTO', label: 'AUTO (Autonomous QEM Advisor)' },
            { value: 'NONE', label: 'None (raw shots)' },
            { value: 'CDR', label: 'CDR (ISA Virtual-RZ)' },
            { value: 'VNCDR', label: 'vnCDR (Variable-Noise CDR)' },
            { value: 'VD', label: 'VD + M3 (Virtual Distillation + M3)' },
            { value: 'EV', label: 'EV + M3 (Echo Verification + M3)' },
            { value: 'M3', label: 'M3 (Matrix-Free Readout Mitigation)' },
            { value: 'ZNE', label: 'ZNE (Stratified All-Gate Folding)' },
          ]}
        />
        <Checkbox
          label="Enforce pre-dispatch Statistical Power Gate (blocks underpowered shot budgets before spend)"
          checked={enforcePowerGate}
          onChange={(e) => setEnforcePowerGate(e.target.checked)}
          className="text-label font-mono text-label-secondary md:col-span-2"
        />
        <label className="block text-label font-mono text-label-secondary space-y-1.5">
          <span className="uppercase tracking-wider text-[12px]">Backend</span>
          <select
            value={provider}
            onChange={(e) => handleProviderChange(e.target.value)}
            className="w-full bg-field border border-border rounded-row px-3 py-2 text-text"
          >
            {backends.map((b) => {
              const ready = backendReady(b);
              const stale = b.admission_ready === false && (b.dispatch_ready ?? b.executable_now);
              return (
                <option key={b.provider} value={b.provider} disabled={!ready}>
                  {b.display_name}{ready ? '' : stale ? ' (calibration stale — refresh required)' : ' (not executable)'}
                </option>
              );
            })}
          </select>
        </label>
        <Field
          label={isQuboModality ? 'Samples / Reads' : 'Shots'}
          type="number"
          min={1}
          value={shots}
          onChange={(e) => setShots(Math.max(1, Number(e.target.value) || 1))}
        />
        <Field label="Caller jurisdictions" value={jurisdictions} onChange={(e) => setJurisdictions(e.target.value)} />
        <Field label="Export class" value={exportClass} onChange={(e) => setExportClass(e.target.value)} />
      </div>

      <div className="flex flex-wrap gap-1.5" aria-label="Circuit presets">
        <Button type="button" className="rounded-control border border-border bg-tile px-2 py-1 text-caption" onClick={() => setQasm(BELL_QASM)}>Bell pair</Button>
        <Button type="button" className="rounded-control border border-border bg-tile px-2 py-1 text-caption" onClick={() => setQasm('OPENQASM 2.0;\ninclude "qelib1.inc";\nqreg q[3];\nh q[0];\ncx q[0],q[1];\ncx q[1],q[2];\n')}>GHZ-3</Button>
        <Button type="button" className="rounded-control border border-border bg-tile px-2 py-1 text-caption" onClick={() => setQasm('OPENQASM 2.0;\ninclude "qelib1.inc";\nqreg q[2];\nh q[0];\nrz(0.74) q[0];\ncx q[0],q[1];\n')}>H2-style ansatz</Button>
      </div>

      <div className="space-y-1.5">
        <div className="flex items-center justify-between gap-2">
          <span className="uppercase tracking-wider text-[12px] font-mono text-label-secondary">
            {isQuboModality ? 'QUBO matrix (JSON 2-D array)' : 'OpenQASM circuit'}
          </span>
          <label className="cursor-pointer inline-flex items-center gap-1.5 px-2.5 py-1 rounded-control-compact bg-tile border border-border text-[12px] font-mono text-label-secondary hover:bg-fill-hover">
            <Upload className="w-3.5 h-3.5" />
            <span>{isQuboModality ? 'Upload .json' : 'Upload .qasm'}</span>
            <input
              type="file"
              accept={isQuboModality ? '.json,.txt' : '.qasm,.txt'}
              onChange={handleUploadProgram}
              className="sr-only"
            />
          </label>
        </div>
        <textarea
          aria-label={isQuboModality ? 'QUBO matrix (JSON 2-D array)' : 'OpenQASM circuit'}
          value={qasm}
          onChange={(e) => setQasm(e.target.value)}
          rows={7}
          spellCheck={false}
          className="w-full bg-field border border-border rounded-row px-3 py-2 text-text font-mono text-[12px]"
        />
        {!isQuboModality && qasm.trim() && (
          <div className="rounded-row border border-border bg-surface p-2" data-testid="quantum-circuit-preview">
            <div className="text-caption font-semibold text-text">Circuit preview</div>
            <div className="mt-1 overflow-x-auto">
              <CircuitDiagram qasm={qasm} ariaLabel="Quantum dispatch circuit preview" />
            </div>
          </div>
        )}
      </div>

      <div className="flex items-center space-x-3">
        <Button
          onClick={() => void onEstimate()}
          disabled={estimating || executable.length === 0}
        >
          <FlaskConical className="w-4 h-4" />
          <span>{estimating ? 'Estimating…' : 'Estimate (dry run)'}</span>
        </Button>
        {!sessionId && (
          <span className="text-[12px] text-warning-ink font-mono">No session — estimates run on an implicit capped session.</span>
        )}
      </div>

      {estimateError && (
        <div className="p-3 rounded-row bg-danger-wash border border-danger-edge text-danger-ink text-[12px] font-mono">
          Estimate refused: {estimateError}
        </div>
      )}

      {estimate && (
        <div className="p-3 rounded-row bg-surface border border-border text-[12px] font-mono text-label-secondary space-y-1">
          <div>Estimated cost: <span className="text-text font-bold">{estCost == null ? 'UNPRICED — re-estimate' : `$${estCost.toFixed(6)}`}</span></div>
          <div>Fidelity: <span className="text-text">{fidelity?.admitted === true ? 'admitted' : fidelity?.admitted === false ? `refused — ${String(fidelity?.rejection_reason ?? 'see receipt').slice(0, 160)}` : String(fidelity?.skipped ?? 'unknown')}</span></div>
          <div className="text-muted">Dry run only — nothing enqueued, nothing spent.</div>
        </div>
      )}

      {estimate && !quoteFresh && (
        <div className="p-3 rounded-row bg-warning-wash border border-warning-edge text-warning-ink text-[12px] font-mono">
          Estimate is stale: the provider, program, shots, or session changed. Re-estimate before dispatch.
        </div>
      )}

      {quoteFresh && estCost != null && estCost > 0 && !mandateRef && (
        <CryptographicMandateCardWidget
          actionDescription={`Quantum job on ${provider} (${shots} shots)`}
          estimatedCostUsd={estCost ?? 0}
          targetBackend={provider}
          sessionId={sessionId ?? undefined}
          tenantId={tenantId}
          programQasm={qasm}
          onAuthorize={(mandateJson) => setMandateRef(mandateJson)}
        />
      )}

      <div className="flex items-center space-x-3">
        <Button
          variant="primary"
          onClick={() => void onDispatch()}
          disabled={dispatching || !quoteFresh || estCost == null || (estCost > 0 && !mandateRef)}
          title={!quoteFresh || estCost == null ? 'Re-estimate the current provider/QASM/shots/session' : estCost > 0 && !mandateRef ? 'Sign the mandate card first' : 'Dispatch'}
        >
          <Play className="w-4 h-4" />
          <span>{dispatchLabel}</span>
        </Button>
        {quoteFresh && estCost != null && estCost > 0 && !mandateRef && (
          <span className="text-[12px] text-warning-ink font-mono">Non-zero estimate: sign the mandate card above first.</span>
        )}
      </div>

      {dispatchWrite.phase !== 'idle' && (
        <p role="status" className="text-[12px] font-mono text-label-secondary">{writeSettlementLabel(dispatchWrite)}</p>
      )}
      {jobError && (
        <div className="p-3 rounded-row bg-danger-wash border border-danger-edge text-danger-ink text-[12px] font-mono">
          Dispatch refused: {jobError}
        </div>
      )}

      {jobId && (
        <div className="p-3 rounded-row bg-surface border border-border text-[12px] font-mono text-label-secondary space-y-3" data-testid="quantum-job-card">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div>
              Job <span className="text-text">{jobId}</span> — status:{' '}
              <span className="text-text font-bold">{jobStatus ?? '…'}</span>
              {typeof jobResult?.backend === 'string' && (
                <span className="text-muted"> · {jobResult.backend}</span>
              )}
              {typeof jobResult?.hardware_job_id === 'string' && jobResult.hardware_job_id && (
                <span className="text-muted"> · vendor {jobResult.hardware_job_id}</span>
              )}
            </div>
            <div className="flex items-center space-x-2">
              {(jobStatus === 'queued' || jobStatus === 'running') && (
                <Button size="compact" onClick={() => void onCancel()}>
                  <Ban className="w-3.5 h-3.5" />
                  <span>Cancel job</span>
                </Button>
              )}
              <Button size="compact" onClick={() => pollJob(jobId)}>
                <RefreshCw className="w-3.5 h-3.5" />
                <span>Refresh</span>
              </Button>
              {jobResult && (
                <Button size="compact" onClick={downloadJobResultJson}>
                  <Download className="w-3.5 h-3.5" />
                  <span>JSON</span>
                </Button>
              )}
            </div>
          </div>

          {parsedCounts.length > 0 && (
            <div className="space-y-1.5 border-t border-border pt-2" data-testid="quantum-bitstring-counts">
              <div className="text-caption uppercase tracking-wider text-muted">
                Measurement counts ({parsedCounts.reduce((a, b) => a + b.count, 0)} shots · {parsedCounts.length} outcomes)
              </div>
              <div className="space-y-1 max-h-48 overflow-y-auto">
                {parsedCounts.slice(0, 16).map((row) => (
                  <div key={row.bitstring} className="flex items-center gap-2">
                    <span className="w-20 shrink-0 text-text">|{row.bitstring}⟩</span>
                    <div className="flex-1 h-2 rounded-control-compact bg-tile overflow-hidden border border-border">
                      <div className="h-full bg-info" style={{ width: `${Math.max(1, row.prob * 100)}%` }} />
                    </div>
                    <span className="w-28 shrink-0 text-right text-muted">
                      {row.count} ({(row.prob * 100).toFixed(1)}%)
                    </span>
                  </div>
                ))}
              </div>
            </div>
          )}

          {jobResult && parsedCounts.length === 0 && (
            <pre className="max-h-40 overflow-auto rounded-control border border-border bg-field p-2 text-caption text-label-secondary">
              {JSON.stringify(jobResult, null, 2)}
            </pre>
          )}

          {pollPaused && (
            <div className="p-2.5 rounded-row bg-warning-wash border border-warning-edge text-warning-ink text-[12px] font-mono flex items-center justify-between gap-2">
              <span>backend unreachable — polling paused after repeated transport failures.</span>
              <Button size="compact" onClick={() => pollJob(jobId)} className="shrink-0">
                Resume
              </Button>
            </div>
          )}
          {writeSettlementLabel(cancelWrite) && (
            <p role="status" className="text-[12px] font-mono text-label-secondary">{writeSettlementLabel(cancelWrite)}</p>
          )}
          {cancelNote && <div className="text-warning-ink">{cancelNote}</div>}
        </div>
      )}

      {recentJobs.length > 0 && (
        <div className="space-y-1.5">
          <div className="text-[12px] font-mono uppercase tracking-wider text-muted">
            Recent circuit runs on this session ({recentJobs.length})
          </div>
          <div className="space-y-1">
            {recentJobs.map((rj) => (
              <Button
                key={rj.id}
                type="button"
                onClick={() => {
                  setJobId(rj.id);
                  setJobStatus(String(rj.status).toLowerCase());
                  setJobResult(rj.result_json && typeof rj.result_json === 'object' ? (rj.result_json as Record<string, unknown>) : null);
                  setJobError(null);
                  if (String(rj.status).toLowerCase() === 'queued' || String(rj.status).toLowerCase() === 'running') {
                    pollJob(rj.id);
                  }
                }}
                className="w-full flex items-center justify-between gap-2 rounded-control border border-border bg-surface hover:bg-fill-hover px-2.5 py-1.5 text-[12px] font-mono text-left"
              >
                <span className="text-text">{rj.id.slice(0, 12)}</span>
                <span className="text-muted">{String(rj.status)}</span>
              </Button>
            ))}
          </div>
        </div>
      )}

      {/* Instrument 2: 156-Qubit IBM Heron Cryostat & Heavy-Hex Topology (Chromosphere WebGPU) */}
      <div className="space-y-2" data-testid="heron-cryostat-panel">
        <React.Suspense fallback={<div className="text-caption text-muted">Loading IBM Heron 156-qubit cryostat…</div>}>
          <LazyBloodShaderViewport defaultShader="heron_cryostat_156q" compact />
        </React.Suspense>
      </div>

      <div className="space-y-2">
        <div className="text-[12px] font-mono uppercase tracking-wider text-muted flex items-center space-x-2">
          <Receipt className="w-4 h-4" />
          <span>Refunds on this session</span>
        </div>
        {refunds.length === 0 ? (
          <div className="text-[12px] text-muted font-mono">No refunds recorded. Refunds are requested out-of-band with an admin-signed envelope (see R-32) — they appear here once sealed.</div>
        ) : (
          refunds.map((r, i) => (
            <div key={i} className="p-2.5 rounded-row bg-success-wash border border-success-edge text-[12px] font-mono text-success-ink">
              refunded ${String((r.payload as Record<string, unknown> | undefined)?.amount_usd ?? (r as Record<string, unknown>).amount_usd ?? '?')} — {String((r.payload as Record<string, unknown> | undefined)?.reason ?? (r as Record<string, unknown>).reason ?? '')}
            </div>
          ))
        )}
      </div>
    </div>
  );
}
