'use client';

import React, { useCallback, useEffect, useState } from 'react';
import { API_BASE, apiFetch, authHeaders, createSessionDiscoveryClaim, evaluateCodesignArtifact, evaluateCodesignBatch, fetchCodesignPacks, fetchCodesignRuns, fetchCodesignVerified, fetchSessions, hasOperatorBearer, rerunCodesignProposal, runFamilySearch, scoreCodesignBudget } from '@/lib/api';
import { useAuthPhase, useMultiLabAuthRequired } from '@/domain/auth-state';
import type { CodesignBudgetResult, CodesignFamiliesResult, CodesignFrontierResult, CodesignPacksResult, CodesignRerunResult, CodesignVerifiedResult } from '@/lib/api';
import type { Session } from '@/types';
import { Chart } from '@/components/data/LazyChart';
import { CircuitDiagram } from '@/components/common/CircuitDiagram';
import { Field, Select, TextArea } from '@/components/ui/Forms';
import { fetchJobs, fetchQecRuns, type Job, type QecRunRecord } from '@/domain/research';
import { Button } from '@/components/ui/Button';
import type { ChartSpec } from '@/components/data/chart';
import { useWriteSettlement } from '@/domain/use-write-settlement';
import { writeSettlementLabel } from '@/domain/write-settlement';

const LazyBloodShaderViewport = React.lazy(() => import('@/components/common/BloodShaderViewport'));
const LazyBloodDiffViewer = React.lazy(() => import('@/components/chromosphere/BloodDiffViewer'));

const DEFAULT_QASM_INPUT = `OPENQASM 2.0;
include "qelib1.inc";
qreg q[4];
h q[0];
cx q[0],q[1];
rz(0.785398) q[1];
cx q[1],q[2];
t q[2];`;

// Circuit co-design cockpit (read-only scoring).
// Talks only to Go (:8080) read-only routes; validity ground truth stays
// Python-owned (kickmix evaluator). No job-submission endpoints (hard rule).
// Local-classical only; unreproduced paper gains are labeled as claimed.

// Client-side range gate (Wave-2): malformed numerics are refused here with
// a named-field error and never sent. The server stays the source of truth
// — a well-formed send can still be refused verbatim by the rail.
const MAX_COUNT = 1000000000;

function namedInt(raw: string, field: string, min: number, max: number): { ok: true; value: number } | { ok: false; error: string } {
  const t = raw.trim();
  if (t === '') return { ok: false, error: `${field} is empty — enter an integer ${min}..${max}: refusing to send` };
  const v = Number(t);
  if (!Number.isInteger(v) || v < min || v > max) {
    return { ok: false, error: `${field} must be an integer ${min}..${max} (got "${t.slice(0, 40)}"): refusing to send` };
  }
  return { ok: true, value: v };
}

function namedNum(raw: string, field: string, min: number, max: number): { ok: true; value: number } | { ok: false; error: string } {
  const t = raw.trim();
  if (t === '') return { ok: false, error: `${field} is empty — enter a number ${min}..${max}: refusing to send` };
  const v = Number(t);
  if (!Number.isFinite(v) || v < min || v > max) {
    return { ok: false, error: `${field} must be a number ${min}..${max} (got "${t.slice(0, 40)}"): refusing to send` };
  }
  return { ok: true, value: v };
}

function DqiBoundWidget() {
  const [eps, setEps] = useState('0.002434');
  const [f, setF] = useState('0.5763');
  const e = eps.trim() === '' ? NaN : Number(eps);
  const fv = f.trim() === '' ? NaN : Number(f);
  const epsOk = Number.isFinite(e) && e >= 0 && e <= 1;
  const fOk = Number.isFinite(fv) && fv >= 0;
  const loss = epsOk && fOk ? 4 * e * fv : null;
  const epsErr = epsOk ? null : `Epsilon must be a number 0..1 (got "${eps.trim().slice(0, 40)}"): local estimate withheld`;
  const fErr = fOk ? null : `F value must be a finite number ≥ 0 (got "${f.trim().slice(0, 40)}"): local estimate withheld`;
  return (
    <div className="mt-3 flex flex-wrap items-center gap-2">
      <input aria-label="Epsilon" value={eps} onChange={(ev) => setEps(ev.target.value)} aria-invalid={!epsOk} className="w-28 rounded-control-compact bg-field border border-border text-text px-2 py-1 text-label font-mono" />
      <input aria-label="F value" value={f} onChange={(ev) => setF(ev.target.value)} aria-invalid={!fOk} className="w-28 rounded-control-compact bg-field border border-border text-text px-2 py-1 text-label font-mono" />
      {loss !== null && <span className="text-label text-text font-mono">loss ≤ {loss.toExponential(3)}</span>}
      {(epsErr || fErr) && (
        <span role="alert" className="text-label text-danger-ink">
          {[epsErr, fErr].filter(Boolean).join(' ')}
        </span>
      )}
    </div>
  );
}

export function artifactToQasm(artifact: unknown): string {
  if (!Array.isArray(artifact)) return '';
  const gates = artifact.filter((g): g is [string, number[], number[]?] => Array.isArray(g) && typeof g[0] === 'string');
  const maxQubit = gates.reduce((m, g) => Math.max(m, ...(Array.isArray(g[1]) ? g[1] : [0])), 0);
  const lines = ['OPENQASM 2.0;', 'include "qelib1.inc";', `qreg q[${maxQubit + 1}];`];
  for (const [name, qubits, params] of gates) {
    const q = (qubits || []).map((x) => `q[${Number(x)}]`).join(',');
    const p = (params || []).length > 0 ? `(${(params || []).join(',')})` : '';
    lines.push(`${String(name).toLowerCase()}${p} ${q};`);
  }
  return lines.join('\n');
}

export function CodesignCockpit({ sessionId, accessReady = true }: { sessionId?: string | null; accessReady?: boolean } = {}) {
  const authPhase = useAuthPhase();
  const multiLabRequired = useMultiLabAuthRequired();
  // Session-scoped receipts/jobs/QEC reads are open in single-lab local mode
  // but require a real identity in multi-lab; never fire anonymous 401s before access resolves.
  const canReadScoped =
    accessReady &&
    authPhase !== 'checking' &&
    (!multiLabRequired ||
      authPhase === 'authenticated' ||
      (typeof hasOperatorBearer === 'function' && hasOperatorBearer()));
  const [toffoli, setToffoli] = useState('5');
  const [qubits, setQubits] = useState('10');
  const [kappa, setKappa] = useState('1');
  const [tq, setTq] = useState<number | null>(null);
  const [tqError, setTqError] = useState<string | null>(null);
  const [batch, setBatch] = useState('5,10\n4,12\n1348,115');
  const [sweep, setSweep] = useState<{ k1: number; k2: number; k3: number } | null>(null);
  const [sweepError, setSweepError] = useState<string | null>(null);
  const [budgetRows, setBudgetRows] = useState('carry,0.0000005,40\nhistory,0.0000024,2');
  const [budget, setBudget] = useState<CodesignBudgetResult | null>(null);
  const [budgetError, setBudgetError] = useState<string | null>(null);
  const [budgetBusy, setBudgetBusy] = useState(false);
  const [frontier, setFrontier] = useState<CodesignFrontierResult | null>(null);
  const [qecJoint, setQecJoint] = useState<QecRunRecord[]>([]);
  const [settledJobs, setSettledJobs] = useState<Job[]>([]);
  const [frontierError, setFrontierError] = useState<string | null>(null);
  const [verified, setVerified] = useState<CodesignVerifiedResult | null>(null);
  const [verifiedError, setVerifiedError] = useState<string | null>(null);
  const [packs, setPacks] = useState<CodesignPacksResult | null>(null);
  const [packsError, setPacksError] = useState<string | null>(null);
  const [evalSpec, setEvalSpec] = useState('and2');
  const [evalArtifact, setEvalArtifact] = useState('[["ccx",[0,1,2],[]]]');
  const [evalTests, setEvalTests] = useState('64');
  const [evalKappa, setEvalKappa] = useState('1');
  const [evalSeed, setEvalSeed] = useState('7');
  const [evalFactory, setEvalFactory] = useState('');
  const [evalDistance, setEvalDistance] = useState('');
  const [evalCycle, setEvalCycle] = useState('');
  const [evalRes, setEvalRes] = useState<Record<string, unknown> | null>(null);
  const [evalRunId, setEvalRunId] = useState<string | null>(null);
  const [evalSpecKind, setEvalSpecKind] = useState<string | null>(null);
  const [recentRuns, setRecentRuns] = useState<Array<Record<string, unknown>>>([]);
  const [evalError, setEvalError] = useState<string | null>(null);
  const [evalBusy, setEvalBusy] = useState(false);
  // PC-5: Custom Truth-Table Builder + Pack Promotion state
  const [useTruthTable, setUseTruthTable] = useState(false);
  const [ttInputs, setTtInputs] = useState('2');
  const [ttOutputs, setTtOutputs] = useState('1');
  const [ttBits, setTtBits] = useState('0,0,0,1');
  const [promotePackName, setPromotePackName] = useState('');
  const [promoteAnchorRef, setPromoteAnchorRef] = useState('');
  const [promoteProofRef, setPromoteProofRef] = useState('');
  const [promoteMsg, setPromoteMsg] = useState<string | null>(null);
  const [promoteBusy, setPromoteBusy] = useState(false);
  const [qasmImportText, setQasmImportText] = useState('');
  const [qasmImportError, setQasmImportError] = useState<string | null>(null);
  const [claimBusy, setClaimBusy] = useState(false);
  const [claimNotice, setClaimNotice] = useState<string | null>(null);

  const importQasmToArtifact = () => {
    setQasmImportError(null);
    const gates: Array<[string, number[], number[]]> = [];
    const allowed = new Set(['ccx', 'cx', 'cz', 'x', 'y', 'z', 'h', 's', 'sdg', 't', 'tdg', 'swap']);
    for (const rawLine of qasmImportText.split(/[\n;]+/)) {
      const line = rawLine.replace(/\/\/.*$/, '').trim();
      if (!line || /^(OPENQASM|include|qreg|creg|barrier|measure)\b/i.test(line)) continue;
      const m = line.match(/^([a-zA-Z]+)\s+(.+)$/);
      if (!m) continue;
      const gate = m[1].toLowerCase();
      if (!allowed.has(gate)) {
        setQasmImportError(`Unsupported gate "${gate}" for co-design artifact importer.`);
        return;
      }
      const qMatches = [...m[2].matchAll(/\[(\d+)\]/g)].map((x) => Number(x[1]));
      if (qMatches.length === 0) {
        setQasmImportError(`Could not parse qubit indices in "${line}".`);
        return;
      }
      gates.push([gate, qMatches, []]);
    }
    if (gates.length === 0) {
      setQasmImportError('No supported OpenQASM gates found (example: ccx q[0],q[1],q[2];).');
      return;
    }
    setEvalArtifact(JSON.stringify(gates));
  };

  const recordCircuitClaim = async () => {
    const activeSid = (sessionId || rerunSessionId || '').trim();
    if (!activeSid || !evalRes || !evalRes.valid) return;
    if (!evalRunId) {
      setClaimNotice('Run an evaluation with an active campaign session first to mint a durable receipt run_id.');
      return;
    }
    setClaimBusy(true);
    setClaimNotice(null);
    try {
      const specLabel = (evalSpecKind || evalSpec || 'circuit').replace(/[^a-zA-Z0-9_-]/g, '_');
      const res = await createSessionDiscoveryClaim(activeSid, {
        kind: 'circuit',
        claim_id: `circuit_${specLabel}_${Date.now().toString(36)}`,
        code_name: specLabel,
        eval_run_id: evalRunId,
      });
      if (!res.ok) setClaimNotice(`CircuitClaim refused: ${res.error}`);
      else setClaimNotice(`Recorded CircuitClaim ${String(res.claim?.claim_id ?? res.claim?.id ?? 'ok')} (receipt ${evalRunId}).`);
    } finally {
      setClaimBusy(false);
    }
  };
  const [batchArtifacts, setBatchArtifacts] = useState('[[["ccx",[0,1,2],[]]],[["cx",[0,2],[]]]]');
  const [batchRes, setBatchRes] = useState<{ spec_kind: string; frontier: Record<string, unknown>; details: Array<Record<string, unknown>> } | null>(null);
  const [batchError, setBatchError] = useState<string | null>(null);
  const [batchBusy, setBatchBusy] = useState(false);
  const [famSpec, setFamSpec] = useState('and2');
  const [famFamilies, setFamFamilies] = useState('direct,tower,mbu');
  const [famOffers, setFamOffers] = useState('[{"family":"direct","artifact":[["ccx",[0,1,2],[]]]},{"family":"tower","artifact":[["cx",[0,2],[]]]},{"family":"mbu","artifact":[["ccx",[0,1,2],[]]]}]');
  const [famRounds, setFamRounds] = useState('1');
  const [famKappa, setFamKappa] = useState('1');
  const [famRes, setFamRes] = useState<CodesignFamiliesResult | null>(null);
  const [famError, setFamError] = useState<string | null>(null);
  const [famBusy, setFamBusy] = useState(false);
  // C5b proposer rerun: session-scoped, BYOK estimate, sealed receipt.
  const [rerunSessions, setRerunSessions] = useState<Session[]>([]);
  const [rerunSessionId, setRerunSessionId] = useState('');
  const [rerunSpec, setRerunSpec] = useState('and2');
  const [rerunSteps, setRerunSteps] = useState('2');
  const [rerunTokens, setRerunTokens] = useState('128');
  const [rerunTests, setRerunTests] = useState('16');
  const [rerunSeed, setRerunSeed] = useState('7');
  const [rerunMaxUsd, setRerunMaxUsd] = useState('0.50');
  const [rerunRequestId, setRerunRequestId] = useState('');
  const [rerunBusy, setRerunBusy] = useState(false);
  const [rerunError, setRerunError] = useState<string | null>(null);
  const [rerunRes, setRerunRes] = useState<CodesignRerunResult | null>(null);
  const rerunWrite = useWriteSettlement();

  useEffect(() => {
    let live = true;
    fetchCodesignVerified().then((out) => {
      if (!live) return;
      if (out.ok) setVerified(out.result);
      else setVerifiedError(out.error);
    });
    fetchCodesignPacks().then((out) => {
      if (!live) return;
      if (out.ok) setPacks(out.result);
      else setPacksError(out.error);
    });
    if (canReadScoped) {
      fetchSessions().then((list) => {
        if (!live) return;
        setRerunSessions(list);
        setRerunSessionId((cur) => cur || list[0]?.id || '');
      });
    } else {
      queueMicrotask(() => {
        if (!live) return;
        setRerunSessions([]);
        setRerunSessionId('');
      });
    }
    return () => {
      live = false;
    };
  }, [canReadScoped]);

  // PC-5: Hydrate durable codesign_runs on mount and whenever active session changes.
  useEffect(() => {
    const activeSid = (sessionId || rerunSessionId || '').trim();
    if (!activeSid || !canReadScoped) {
      if (!canReadScoped) queueMicrotask(() => setRecentRuns([]));
      return;
    }
    let live = true;
    void fetchCodesignRuns(activeSid).then((r) => {
      if (live && r.ok) setRecentRuns(r.runs);
    });
    return () => {
      live = false;
    };
  }, [canReadScoped, sessionId, rerunSessionId]);

  const parseKappa = (): number | null => {
    const k = Number(kappa);
    return Number.isInteger(k) && k >= 1 && k <= 3 ? k : null;
  };

  // Presets are live-verified valid artifacts (measured, not assumed).
  const evalPresets: Record<string, string> = {
    'and2': '[["ccx",[0,1,2],[]]]',
    'cz-phase': '[["cz",[0,1],[]]]',
    'copy1': '[["cx",[0,1],[]]]',
    'xor2': '[["cx",[0,2],[]],["cx",[1,2],[]]]',
  };

  const pickEvalSpec = (kind: string) => {
    setEvalSpec(kind);
    setEvalArtifact(evalPresets[kind] ?? '[]');
    setEvalRes(null);
    setEvalSpecKind(null);
    setEvalError(null);
  };

  const runEval = async () => {
    setEvalError(null);
    setEvalRes(null);
    setEvalSpecKind(null);
    let artifact: unknown;
    try {
      artifact = JSON.parse(evalArtifact);
    } catch {
      setEvalError('artifact must be JSON: refusing to send');
      return;
    }
    if (!Array.isArray(artifact)) {
      setEvalError('artifact must be a JSON array of [name, qubits, cond]: refusing to send');
      return;
    }
    if (evalFactory && (!evalDistance.trim() || !evalCycle.trim())) {
      setEvalError('factory diagnostics need code_distance + cycle_us (no silent physics): refusing to send');
      return;
    }
    const tests = namedInt(evalTests, 'Number of tests', 1, 100000);
    if (!tests.ok) {
      setEvalError(tests.error);
      return;
    }
    const kappaEval = namedInt(evalKappa, 'Kappa (evaluation)', 1, 3);
    if (!kappaEval.ok) {
      setEvalError(kappaEval.error);
      return;
    }
    const seed = namedInt(evalSeed, 'Seed', Number.MIN_SAFE_INTEGER, Number.MAX_SAFE_INTEGER);
    if (!seed.ok) {
      setEvalError(seed.error);
      return;
    }
    let distance = 0;
    let cycle = 0;
    if (evalFactory) {
      const d = namedInt(evalDistance, 'Code distance', 1, MAX_COUNT);
      if (!d.ok) {
        setEvalError(d.error);
        return;
      }
      const c = namedNum(evalCycle, 'Cycle time us', 0, MAX_COUNT);
      if (!c.ok || !(Number(evalCycle) > 0)) {
        setEvalError(!c.ok ? c.error : `Cycle time us must be a number > 0 (got "${evalCycle.trim().slice(0, 40)}"): refusing to send`);
        return;
      }
      distance = d.value;
      cycle = c.value;
    }
    setEvalBusy(true);
    const activeSessionId = (sessionId || rerunSessionId || '').trim();
    try {
      const truthTablePayload = (() => {
        if (!useTruthTable) return { spec_kind: evalSpec };
        const nIn = Number(ttInputs);
        const nOut = Number(ttOutputs);
        const rawRows = ttBits.split(/[;\s]+/).map((r) => r.trim()).filter(Boolean);
        // Accept both the legacy flat list (m=1) and whitespace-separated
        // per-row groups (m>1): "0,1 1,0 0,0 1,1".
        const groups = nOut === 1
          ? ttBits.split(/[,\s]+/).filter(Boolean).map((x) => [x])
          : rawRows.map((r) => r.split(/[,\s]+/).filter(Boolean));
        if (!Number.isInteger(nIn) || nIn < 1 || nIn > 4 || !Number.isInteger(nOut) || nOut < 1 || nOut > 4) {
          throw new Error('Truth table requires 1–4 inputs and 1–4 outputs.');
        }
        if (groups.length !== (1 << nIn) || groups.some((g) => g.length !== nOut)) {
          throw new Error(`Truth table requires 2^${nIn} rows with ${nOut} output bit(s) each.`);
        }
        if (groups.some((g) => g.some((v) => v !== '0' && v !== '1'))) {
          throw new Error('Truth table entries must be binary (0 or 1).');
        }
        const outputQubits = Array.from({ length: nOut }, (_, o) => nIn + o);
        const table: Record<string, { out: Record<string, number> }> = {};
        for (let idx = 0; idx < groups.length; idx += 1) {
          const bits = idx.toString(2).padStart(nIn, '0');
          const out: Record<string, number> = {};
          outputQubits.forEach((q, o) => { out[String(q)] = Number(groups[idx][o]); });
          table[bits] = { out };
        }
        return {
          spec_kind: 'table',
          spec_table: {
            num_qubits: nIn + nOut,
            inputs: Array.from({ length: nIn }, (_, b) => b),
            outputs: outputQubits,
            table,
          },
        };
      })();
      const out = await evaluateCodesignArtifact({
        ...truthTablePayload,
        artifact,
        num_tests: tests.value,
        max_failures: 0,
        kappa: kappaEval.value,
        seed: seed.value,
        ...(activeSessionId ? { session_id: activeSessionId } : {}),
        ...(evalFactory
          ? { factory: evalFactory, code_distance: distance, cycle_us: cycle }
          : {}),
      });
      if (!out.ok) {
        setEvalError(out.error);
        return;
      }
      setEvalSpecKind(out.spec_kind);
      setEvalRunId(out.run_id ?? null);
      setEvalRes(out.result);
      if (activeSessionId) {
        void fetchCodesignRuns(activeSessionId).then((r) => {
          if (r.ok) setRecentRuns(r.runs);
        });
      }
    } finally {
      setEvalBusy(false);
    }
  };

  const newRerunRequestId = () => {
    if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
      return crypto.randomUUID();
    }
    return `rerun-${Date.now()}-${Math.floor(Math.random() * 1e9)}`;
  };

  const runRerun = async () => {
    setRerunError(null);
    setRerunRes(null);
    if (!rerunSessionId) {
      setRerunError('pick a session first — create one in the Recorder, then retry');
      return;
    }
    const steps = namedInt(rerunSteps, 'Proposer steps', 1, 48);
    if (!steps.ok) { setRerunError(steps.error); return; }
    const tokens = namedInt(rerunTokens, 'Max tokens per step', 1, 1024);
    if (!tokens.ok) { setRerunError(tokens.error); return; }
    const tests = namedInt(rerunTests, 'Number of tests', 1, 512);
    if (!tests.ok) { setRerunError(tests.error); return; }
    const seed = namedInt(rerunSeed, 'Seed', 0, Number.MAX_SAFE_INTEGER);
    if (!seed.ok) { setRerunError(seed.error); return; }
    const kappa = namedInt(evalKappa, 'Kappa (rerun)', 1, 3);
    if (!kappa.ok) { setRerunError(kappa.error); return; }
    const maxUsd = namedNum(rerunMaxUsd, 'Per-run budget USD', 0, 1000);
    if (!maxUsd.ok) { setRerunError(maxUsd.error); return; }
    const requestId = rerunRequestId || newRerunRequestId();
    setRerunRequestId(requestId);
    const writeId = rerunWrite.begin('codesign rerun');
    setRerunBusy(true);
    try {
      const out = await rerunCodesignProposal({
        session_id: rerunSessionId,
        request_id: requestId,
        spec_kind: rerunSpec,
        budget_steps: steps.value,
        seed: seed.value,
        num_tests: tests.value,
        max_failures: 0,
        kappa: kappa.value,
        max_tokens_per_step: tokens.value,
        max_usd: maxUsd.value,
      });
      if (!out.ok) {
        rerunWrite[out.unknown ? 'unknown' : 'refused'](writeId, out.error);
        setRerunError(out.error);
        return;
      }
      rerunWrite.applied(writeId, 'codesign rerun sealed');
      setRerunRes(out.result);
      setRerunRequestId('');
    } finally {
      setRerunBusy(false);
    }
  };

  const scoreTQ = async () => {
    setTqError(null);
    if (parseKappa() === null) {
      setTq(null);
      setTqError('kappa must be 1, 2, or 3: refusing to score as κ=1');
      return;
    }
    const t = namedInt(toffoli, 'Toffoli count', 0, MAX_COUNT);
    if (!t.ok) {
      setTq(null);
      setTqError(t.error);
      return;
    }
    const q = namedInt(qubits, 'Qubit count', 1, MAX_COUNT);
    if (!q.ok) {
      setTq(null);
      setTqError(q.error);
      return;
    }
    try {
      const res = await apiFetch(
        `${API_BASE}/api/codesign/tq?toffoli=${encodeURIComponent(toffoli.trim())}&qubits=${encodeURIComponent(qubits.trim())}&kappa=${encodeURIComponent(kappa)}`,
        { cache: 'no-store', headers: authHeaders() }
      );
      if (!res.ok) {
        setTq(null);
        setTqError(`refused (HTTP ${res.status})`);
        return;
      }
      const data = await res.json();
      setTq(data.tq);
    } catch (err) {
      setTq(null);
      setTqError(String(err).slice(0, 200));
    }
  };

  const scoreFrontier = async () => {
    setFrontierError(null);
    if (parseKappa() === null) {
      setFrontier(null);
      setFrontierError('kappa must be 1, 2, or 3: refusing to score as κ=1');
      return;
    }
    try {
      const lines = batch.split('\n').map((l) => l.trim()).filter(Boolean);
      if (lines.length === 0) {
        setFrontier(null);
        setFrontierError('Frontier batch lists no entries — enter one T,Q per line: refusing to send');
        return;
      }
      if (lines.length > 64) {
        setFrontier(null);
        setFrontierError(`Frontier batch holds ${lines.length} entries (max 64): refusing to send`);
        return;
      }
      const entries: Array<{ toffoli: number; qubits: number }> = [];
      for (let i = 0; i < lines.length; i += 1) {
        const parts = lines[i].split(',');
        if (parts.length !== 2) {
          setFrontier(null);
          setFrontierError(`Frontier batch line ${i + 1} ("${lines[i].slice(0, 40)}") must be "toffoli,qubits": refusing to send`);
          return;
        }
        const t = namedInt(parts[0], `Frontier batch Toffoli count (line ${i + 1})`, 0, MAX_COUNT);
        if (!t.ok) {
          setFrontier(null);
          setFrontierError(t.error);
          return;
        }
        const q = namedInt(parts[1], `Frontier batch Qubit count (line ${i + 1})`, 1, MAX_COUNT);
        if (!q.ok) {
          setFrontier(null);
          setFrontierError(q.error);
          return;
        }
        entries.push({ toffoli: t.value, qubits: q.value });
      }
      const res = await apiFetch(`${API_BASE}/api/codesign/frontier`, {
        method: 'POST',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify({ entries, kappa: Number(kappa) || 1 }),
      });
      if (!res.ok) {
        setFrontier(null);
        setFrontierError(`refused (HTTP ${res.status})`);
        return;
      }
      const data = await res.json();
      setFrontier({ kappa: data.kappa, best: data.best, entries: data.entries || [], cells: data.cells });
    } catch (err) {
      setFrontier(null);
      setFrontierError(String(err).slice(0, 200));
    }
  };

  const runBatch = async () => {
    setBatchError(null);
    setBatchRes(null);
    let artifacts: unknown;
    try {
      artifacts = JSON.parse(batchArtifacts);
    } catch {
      setBatchError('artifacts must be a JSON array of artifacts: refusing to send');
      return;
    }
    if (!Array.isArray(artifacts)) {
      setBatchError('artifacts must be a JSON array: refusing to send');
      return;
    }
    const kappa = namedInt(evalKappa, 'Kappa (batch)', 1, 3);
    if (!kappa.ok) { setBatchError(kappa.error); return; }
    setBatchBusy(true);
    try {
      const out = await evaluateCodesignBatch({ spec_kind: evalSpec, artifacts, kappa: kappa.value });
      if (!out.ok) { setBatchError(out.error); return; }
      setBatchRes({ spec_kind: out.spec_kind, frontier: out.frontier, details: out.details });
    } finally {
      setBatchBusy(false);
    }
  };

  const runFamilies = async () => {
    setFamError(null);
    setFamRes(null);
    let offers: unknown;
    try {
      offers = JSON.parse(famOffers);
    } catch {
      setFamError('offers must be JSON: refusing to send');
      return;
    }
    if (!Array.isArray(offers)) {
      setFamError('offers must be a JSON array of {family, artifact}: refusing to send');
      return;
    }
    const families = famFamilies.split(',').map((s) => s.trim()).filter(Boolean);
    if (families.length === 0) {
      setFamError('Families (comma list) names no family — enter at least one: refusing to send');
      return;
    }
    const rounds = namedInt(famRounds, 'Share rounds', 0, 1024);
    if (!rounds.ok) {
      setFamError(rounds.error);
      return;
    }
    const kappaFam = namedInt(famKappa, 'Kappa (families)', 1, 3);
    if (!kappaFam.ok) {
      setFamError(kappaFam.error);
      return;
    }
    setFamBusy(true);
    try {
      const out = await runFamilySearch({
        spec_kind: famSpec,
        families,
        kappa: kappaFam.value,
        offers,
        share_rounds: rounds.value,
      });
      if (!out.ok) {
        setFamError(out.error);
        return;
      }
      setFamRes(out.result);
    } finally {
      setFamBusy(false);
    }
  };

  const scoreSweep = async () => {
    setSweepError(null);
    const t = namedInt(toffoli, 'Toffoli count', 0, MAX_COUNT);
    if (!t.ok) {
      setSweep(null);
      setSweepError(t.error);
      return;
    }
    const q = namedInt(qubits, 'Qubit count', 1, MAX_COUNT);
    if (!q.ok) {
      setSweep(null);
      setSweepError(q.error);
      return;
    }
    try {
      const qs = (k: number) =>
        apiFetch(
          `${API_BASE}/api/codesign/tq?toffoli=${encodeURIComponent(toffoli)}&qubits=${encodeURIComponent(qubits)}&kappa=${k}`,
          { cache: 'no-store', headers: authHeaders() }
        );
      const [r1, r2, r3] = await Promise.all([qs(1), qs(2), qs(3)]);
      if (!r1.ok || !r2.ok || !r3.ok) {
        setSweep(null);
        setSweepError('refused by the scoring rail');
        return;
      }
      const [d1, d2, d3] = await Promise.all([r1.json(), r2.json(), r3.json()]);
      setSweep({ k1: d1.tq, k2: d2.tq, k3: d3.tq });
    } catch (err) {
      setSweep(null);
      setSweepError(String(err).slice(0, 200));
    }
  };

  const scoreBudgetServer = async () => {
    // Server-sealed Table-S4 bound (Python math behind the Go rail).
    // Shape is parsed client-side; the union is never computed locally.
    setBudgetError(null);
    setBudget(null);
    const entries: Array<{ source: string; per_use_rate: number; uses: number }> = [];
    try {
      const lines = budgetRows.split('\n').map((l) => l.trim()).filter(Boolean);
      if (lines.length === 0) {
        throw new Error('Budget rows list no entries — enter one source,rate,uses per line');
      }
      for (let i = 0; i < lines.length; i += 1) {
        const t = lines[i];
        const [src, rateS, usesS] = t.split(',').map((s) => s.trim());
        if (!src || rateS === undefined || usesS === undefined) throw new Error(`Budget row ${i + 1} ("${t.slice(0, 40)}") must be "source,per_use_rate,uses"`);
        const rate = namedNum(rateS, `Budget row ${i + 1} per-use rate`, 0, 1);
        if (!rate.ok) throw new Error(rate.error.replace(': refusing to send', ''));
        const uses = namedInt(usesS, `Budget row ${i + 1} uses`, 0, MAX_COUNT);
        if (!uses.ok) throw new Error(uses.error.replace(': refusing to send', ''));
        entries.push({ source: src, per_use_rate: rate.value, uses: uses.value });
      }
    } catch (err) {
      setBudgetError(`${err instanceof Error ? err.message : String(err).slice(0, 200)}: refusing to send`);
      return;
    }
    setBudgetBusy(true);
    try {
      const out = await scoreCodesignBudget(entries);
      if (!out.ok) {
        setBudgetError(out.error);
        return;
      }
      setBudget(out.result);
    } finally {
      setBudgetBusy(false);
    }
  };

  useEffect(() => {
    if (!sessionId || !canReadScoped) { queueMicrotask(() => { setQecJoint([]); setSettledJobs([]); }); return; }
    let alive = true;
    void fetchQecRuns({ session_id: sessionId, limit: 12 }).then((runs) => {
      if (alive) setQecJoint(runs);
    });
    void fetchJobs(sessionId).then((rows) => {
      if (alive) setSettledJobs(rows.filter((j) => j.status === 'completed'));
    }).catch(() => {});
    return () => { alive = false; };
  }, [canReadScoped, sessionId]);

  const frontierSpec: ChartSpec | undefined =
    frontier && frontier.entries.length > 0
      ? {
          kind: 'bars',
          title: 'MAP-Elites frontier TQ by cell',
          series: [
            {
              name: 'TQ',
              points: (frontier.entries ?? []).slice(0, 12).map((entry) => ({
                x: `${entry.toffoli}T×${entry.qubits}Q`,
                y: entry.tq,
                display: String(entry.tq),
              })),
            },
          ],
          x: { label: 'Cell (T×Q)', kind: 'category' },
          y: { label: 'TQ', format: 'number' },
          headline: frontier.best ? { label: 'best TQ', value: String(frontier.best.tq) } : undefined,
          basis: `Python evaluator Map-Elites frontier (κ=${frontier.kappa}, ${frontier.cells} cells). Read-only; validity stays Python-owned.`,
          detail: 'full',
        }
      : undefined;

  return (
    <div className="space-y-6">
      <div className="rounded-card border border-success-edge bg-success-wash p-4">
        <div className="text-label font-semibold text-text">Verified RS decoder — read-only{verified ? ` · v${verified.version} · ${verified.generated}` : ''}</div>
        {!verified && !verifiedError && <div className="mt-2 text-[12px] text-muted">Loading verified results…</div>}
        {verifiedError && <div className="mt-2 text-label text-danger-ink">{verifiedError}</div>}
        {verified && (
          <div className="mt-2 text-label text-label-secondary">
            <div className="font-mono">
              {(verified.total?.toffoli ?? 0).toLocaleString('en-US')}T × {(verified.total?.qubits ?? 0).toLocaleString('en-US')}Q — composed end-to-end
            </div>
            <ul className="mt-2 space-y-0.5 font-mono text-[12px]">
              {(verified.components ?? []).map((c) => (
                <li key={c.name} title={c.pin}>
                  {c.name}: {(c.toffoli ?? 0).toLocaleString('en-US')}T · {c.scope}
                </li>
              ))}
            </ul>
            <div className="mt-2 text-[12px] text-muted">{(verified.labels ?? []).join(' · ')}</div>
            <details className="mt-2">
              <summary className="cursor-pointer text-[12px] text-info-ink">Proofs ({(verified.proofs ?? []).length})</summary>
              <ul className="mt-1 space-y-0.5 text-[12px] text-label-secondary">
                {(verified.proofs ?? []).map((p, i) => (
                  <li key={i}>{p}</li>
                ))}
              </ul>
            </details>
          </div>
        )}
      </div>

      <div className="rounded-card border border-border bg-surface p-4">
        <div className="text-label font-semibold text-text">TQ scoring — read-only</div>
        <div className="text-[12px] text-muted">TQ = T × Q^κ (κ∈[1,3]). Golden 5×10=50 pinned both sides. Unreproduced gains labeled claimed.</div>
        <div className="mt-3 flex flex-wrap gap-2 items-center">
          <input aria-label="Toffoli count" value={toffoli} onChange={(e) => setToffoli(e.target.value)} className="w-28 rounded-control-compact bg-field border border-border text-text px-2 py-1 text-label" />
          <input aria-label="Qubit count" value={qubits} onChange={(e) => setQubits(e.target.value)} className="w-28 rounded-control-compact bg-field border border-border text-text px-2 py-1 text-label" />
          <label className="flex items-center gap-2 text-[12px] text-muted">
            κ
            <input aria-label="Kappa" type="range" min={1} max={3} step={1} value={kappa} onChange={(e) => setKappa(e.target.value)} className="w-20 accent-accent" />
            <span className="font-mono text-text">{parseKappa() ?? '—'}</span>
          </label>
          <button onClick={scoreTQ} className="rounded-control-compact bg-info-wash border border-info-edge px-3 py-1 text-label text-info-ink">Score</button>
        </div>
        {tq !== null && <div className="mt-2 text-label text-text">TQ = {tq}</div>}
        {tqError && <div role="alert" className="mt-2 text-label text-danger-ink">{tqError}</div>}
      </div>

      <div className="rounded-card border border-border bg-surface p-4">
        <div className="text-label font-semibold text-text">MAP-Elites frontier — read-only batch (≤64)</div>
        <div className="text-[12px] text-muted">One T,Q per line. Min-TQ per cell survives. Paper reference points: HHL 1348/115, Gaussian 1583/139.</div>
        <textarea aria-label="Frontier batch" value={batch} onChange={(e) => setBatch(e.target.value)} rows={4} className="mt-3 w-full rounded-control-compact bg-field border border-border text-text px-2 py-1 text-label font-mono" />
        <button onClick={scoreFrontier} className="mt-2 rounded-control-compact bg-info-wash border border-info-edge px-3 py-1 text-label text-info-ink">Score frontier</button>
        {frontierError && <div role="alert" className="mt-2 text-label text-danger-ink">{frontierError}</div>}
        {frontier && (
          <div className="mt-2 text-label text-label-secondary">
            <div>cells: {frontier.cells} · best: {frontier.best ? `${frontier.best.toffoli}T × ${frontier.best.qubits}Q = ${frontier.best.tq}` : 'none'}</div>
            <ul className="mt-1 space-y-0.5 font-mono">
              {(frontier.entries ?? []).slice(0, 12).map((e, i) => (
                <li key={i}>{e.toffoli}T × {e.qubits}Q = {e.tq}</li>
              ))}
            </ul>
            {frontierSpec && <Chart spec={frontierSpec} className="mt-3" />}
          </div>
        )}
      </div>

      <div className="rounded-card border border-border bg-surface p-4">
        <div className="text-label font-semibold text-text">Evaluator runs — read-only (validity stays Python-owned)</div>
        <div className="text-[12px] text-muted">Named spec or truth table, artifact as JSON. Factory diagnostics attach the literature model (G3) — needs code distance + cycle time, no silent defaults.</div>
        <div className="mt-3 flex flex-wrap gap-2 items-center">
          <select aria-label="Spec kind" value={evalSpec} onChange={(e) => pickEvalSpec(e.target.value)} disabled={useTruthTable} className="rounded-control-compact bg-field border border-border px-2 py-1 text-label text-text disabled:opacity-50">
            {['and2', 'cz-phase', 'copy1', 'xor2'].map((k) => (
              <option key={k} value={k} className="bg-surface text-text">{k}</option>
            ))}
          </select>
          <label className="flex items-center gap-1.5 text-[12px] text-muted">
            <input type="checkbox" checked={useTruthTable} onChange={(e) => setUseTruthTable(e.target.checked)} />
            Custom Truth Table
          </label>
          <input aria-label="Number of tests" value={evalTests} onChange={(e) => setEvalTests(e.target.value)} className="w-20 rounded-control-compact bg-field border border-border text-text px-2 py-1 text-label font-mono" />
          <label className="flex items-center gap-1 text-[12px] text-muted">
            κ
            <input aria-label="Kappa" type="range" min={1} max={3} step={1} value={evalKappa} onChange={(e) => setEvalKappa(e.target.value)} className="w-16 accent-accent" />
          </label>
          <input aria-label="Seed" value={evalSeed} onChange={(e) => setEvalSeed(e.target.value)} className="w-20 rounded-control-compact bg-field border border-border text-text px-2 py-1 text-label font-mono" />
        </div>
        {useTruthTable && (
          <div className="mt-2 flex flex-wrap items-center gap-2 rounded-control border border-border bg-field p-2 text-[12px]">
            <label className="flex items-center gap-1 text-muted">
              Inputs (1–4)
              <input aria-label="Truth table inputs" value={ttInputs} onChange={(e) => setTtInputs(e.target.value)} className="w-14 rounded bg-surface border border-border px-1.5 py-0.5 font-mono text-text" />
            </label>
            <label className="flex items-center gap-1 text-muted">
              Outputs (1–4)
              <input aria-label="Truth table outputs" value={ttOutputs} onChange={(e) => setTtOutputs(e.target.value)} className="w-14 rounded bg-surface border border-border px-1.5 py-0.5 font-mono text-text" />
            </label>
            <label className="flex flex-1 items-center gap-1 text-muted min-w-[180px]">
              Output bits per row
              <input aria-label="Truth table bits" value={ttBits} onChange={(e) => setTtBits(e.target.value)} placeholder="0,1 1,0 0,0 1,1" className="flex-1 rounded bg-surface border border-border px-2 py-0.5 font-mono text-text" />
            </label>
          </div>
        )}
        {useTruthTable && (() => {
          const nIn = Number(ttInputs);
          const nOut = Number(ttOutputs);
          if (!Number.isInteger(nIn) || nIn < 1 || nIn > 4 || !Number.isInteger(nOut) || nOut < 1 || nOut > 4) return null;
          const rows = ttBits.split(/[;\s]+/).map((r) => r.trim()).filter(Boolean);
          const groups = nOut === 1
            ? ttBits.split(/[,\s]+/).filter(Boolean).map((x) => [x])
            : rows.map((r) => r.split(/[,\s]+/).filter(Boolean));
          if (groups.length !== (1 << nIn) || groups.some((g) => g.length !== nOut)) return null;
          return (
            <div className="mt-2 overflow-x-auto rounded-control border border-border bg-surface p-2" data-testid="truth-table-grid">
              <table className="font-mono text-caption text-text">
                <thead>
                  <tr className="text-muted">
                    {Array.from({ length: nIn }, (_, i) => <th key={`in-${i}`} className="px-1">in{i}</th>)}
                    {Array.from({ length: nOut }, (_, o) => <th key={`out-${o}`} className="px-1">out{nIn + o}</th>)}
                  </tr>
                </thead>
                <tbody>
                  {groups.map((g, idx) => (
                    <tr key={`row-${idx}`}>
                      {idx.toString(2).padStart(nIn, '0').split('').map((b, i) => <td key={`b-${i}`} className="px-1 text-center">{b}</td>)}
                      {g.map((b, o) => <td key={`o-${o}`} className="px-1 text-center">{b}</td>)}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          );
        })()}
        <details className="mt-2 rounded-control border border-border bg-field px-2.5 py-1.5 text-[12px]">
          <summary className="cursor-pointer font-medium text-text">Import OpenQASM / Gate List → Artifact JSON</summary>
          <div className="mt-2 space-y-1.5">
            <textarea
              aria-label="OpenQASM import"
              rows={2}
              placeholder="ccx q[0],q[1],q[2];"
              value={qasmImportText}
              onChange={(e) => setQasmImportText(e.target.value)}
              className="w-full rounded-control-compact bg-surface border border-border px-2 py-1 font-mono text-text"
            />
            <div className="flex items-center gap-2">
              <Button size="compact" variant="secondary" onClick={importQasmToArtifact}>
                Convert QASM to Artifact
              </Button>
              {qasmImportError && <span role="alert" className="text-danger-ink">{qasmImportError}</span>}
            </div>
          </div>
        </details>
        <textarea aria-label="Artifact JSON" value={evalArtifact} onChange={(e) => setEvalArtifact(e.target.value)} rows={2} className="mt-2 w-full rounded-control-compact bg-field border border-border text-text px-2 py-1 text-label font-mono" />
        <div className="mt-2 flex flex-wrap gap-2 items-center">
          <select aria-label="Factory (optional)" value={evalFactory} onChange={(e) => setEvalFactory(e.target.value)} className="rounded-control-compact bg-field border border-border px-2 py-1 text-label text-text">
            <option value="" className="bg-surface text-text">no factory</option>
            <option value="gf2019_ccz" className="bg-surface text-text">gf2019_ccz</option>
          </select>
          <input aria-label="Code distance" value={evalDistance} onChange={(e) => setEvalDistance(e.target.value)} placeholder="d" className="w-16 rounded-control-compact bg-field border border-border text-text px-2 py-1 text-label font-mono" />
          <input aria-label="Cycle time us" value={evalCycle} onChange={(e) => setEvalCycle(e.target.value)} placeholder="µs" className="w-16 rounded-control-compact bg-field border border-border text-text px-2 py-1 text-label font-mono" />
          <button onClick={runEval} disabled={evalBusy} className="rounded-control-compact bg-info-wash border border-info-edge px-3 py-1 text-label text-info-ink disabled:opacity-50">
            {evalBusy ? 'Running…' : 'Run evaluation'}
          </button>
        </div>
        {evalError && <div role="alert" className="mt-2 text-label text-danger-ink">{evalError}</div>}
        {evalRes && (
          <div className="mt-2 text-label text-label-secondary font-mono">
            <div>
              {evalRes.valid ? (
                <span className="text-success-ink">VALID</span>
              ) : (
                <span className="text-danger-ink">INVALID (refused, never scored)</span>
              )}
              {' '}{String(evalRes.toffoli)}T × {String(evalRes.peak_qubits)}Q
              {evalRes.verification_method === 'exhaustive' ? (
                <span className="text-success-ink"> · Exhaustive (ε = 0)</span>
              ) : (
                typeof evalRes.eps_bound_97_5 === 'number' && <span> · ε ≤ {evalRes.eps_bound_97_5.toExponential(3)}</span>
              )}
            </div>
              <div className="mt-1 text-[12px] text-muted">
                depth {String(evalRes.depth)} · Toffoli-depth {String(evalRes.toffoli_depth)} · active {String(evalRes.active_qubits)} · spec {evalSpecKind}
                {evalRunId && <span className="ml-2 text-info-ink">· receipt {evalRunId}</span>}
              </div>
              {typeof evalRes.failures === 'number' && evalRes.failures > 0 && (
                <div className="mt-1 text-[12px] text-danger-ink">
                  {String(evalRes.failures)} failure{evalRes.failures === 1 ? '' : 's'}
                  {Array.isArray(evalRes.failure_details) && evalRes.failure_details.length > 0 && (() => {
                    const d = evalRes.failure_details[0] as Record<string, unknown>;
                    return <> — first: trial {String(d.t)}, input {JSON.stringify(d.input)}, {String(d.reason).slice(0, 120)}</>;
                  })()}
                  {evalRes.failure_details_capped === true && <span className="text-muted"> (showing first 32 of {String(evalRes.failures)} — counts authoritative)</span>}
                </div>
              )}
            {!!evalRes.factory && typeof evalRes.factory === 'object' && (
              <div className="mt-1 text-[12px] text-label-secondary">
                factory {(evalRes.factory as Record<string, unknown>).factory as string}:{' '}
                {String((evalRes.factory as Record<string, unknown>).serial_seconds_est)}s serial ·{' '}
                {(evalRes.factory as Record<string, unknown>).within_failure_budget ? 'within accuracy budget' : 'EXCEEDS accuracy budget'}
              </div>
            )}
            <div className="mt-2 flex flex-wrap gap-1.5">
              <Button
                size="compact"
                variant="ghost"
                onClick={() => {
                  if (typeof navigator !== 'undefined' && navigator.clipboard) {
                    void navigator.clipboard.writeText(evalArtifact);
                  }
                }}
              >
                Copy artifact
              </Button>
              <Button
                size="compact"
                variant="ghost"
                onClick={() => {
                  const blob = new Blob([JSON.stringify({ spec_kind: evalSpecKind, artifact: evalArtifact, result: evalRes }, null, 2)], { type: 'application/json' });
                  const url = URL.createObjectURL(blob);
                  const a = document.createElement('a');
                  a.href = url;
                  a.download = `codesign-${evalSpecKind || 'eval'}.json`;
                  a.click();
                  URL.revokeObjectURL(url);
                }}
              >
                Download JSON
              </Button>
              {(() => {
                let gates: unknown = Array.isArray(evalRes.artifact) && evalRes.artifact.length > 0 ? evalRes.artifact : null;
                if (!gates) {
                  try {
                    const parsed = JSON.parse(evalArtifact) as unknown;
                    if (Array.isArray(parsed) && parsed.length > 0) gates = parsed;
                  } catch {
                    gates = null;
                  }
                }
                const qasmText = gates ? artifactToQasm(gates) : '';
                if (!qasmText) return null;
                return (
                  <Button
                    size="compact"
                    variant="ghost"
                    onClick={() => {
                      const blob = new Blob([qasmText], { type: 'text/plain;charset=utf-8' });
                      const url = URL.createObjectURL(blob);
                      const a = document.createElement('a');
                      a.href = url;
                      a.download = `codesign-${evalSpecKind || 'eval'}.qasm`;
                      a.click();
                      URL.revokeObjectURL(url);
                    }}
                  >
                    Download OpenQASM
                  </Button>
                );
              })()}
              {(() => {
                let gates: unknown = Array.isArray(evalRes.artifact) && evalRes.artifact.length > 0 ? evalRes.artifact : null;
                if (!gates) {
                  try {
                    const parsed = JSON.parse(evalArtifact) as unknown;
                    if (Array.isArray(parsed) && parsed.length > 0) gates = parsed;
                  } catch {
                    gates = null;
                  }
                }
                const qasmText = gates ? artifactToQasm(gates) : '';
                if (!qasmText) return null;
                return (
                  <div className="mt-2 rounded-row border border-border bg-surface p-2">
                    <div className="text-caption font-semibold text-text">Artifact circuit</div>
                    <CircuitDiagram qasm={qasmText} />
                  </div>
                );
              })()}
              {qecJoint.length > 0 && (
                <div className="mt-2 rounded-row border border-border bg-surface p-2" aria-label="QEC joint evidence">
                  <div className="text-caption font-semibold text-text">QEC joint evidence ({qecJoint.length})</div>
                  <ul className="mt-1 space-y-0.5 text-caption font-code text-label-secondary">
                    {qecJoint.slice(0, 4).map((r) => (
                      <li key={r.run_id}>{r.code_family} [[{r.n},{r.k},{r.d_proved > 0 ? r.d_proved : '?'}]] · LER {Number(r.logical_error_rate).toExponential(2)} · {r.decoder}</li>
                    ))}
                  </ul>
                </div>
              )}
              {Boolean(evalRes.valid) && Boolean((sessionId || rerunSessionId || '').trim()) && (
                <Button
                  size="compact"
                  variant="secondary"
                  pending={claimBusy}
                  disabled={!evalRunId}
                  title={!evalRunId ? 'Requires a receipted evaluation run_id' : 'Record server-verified CircuitClaim'}
                  onClick={() => void recordCircuitClaim()}
                >
                  Record CircuitClaim
                </Button>
              )}
            </div>
            {claimNotice && <div role="status" className="mt-1.5 text-[12px] text-info-ink">{claimNotice}</div>}
          </div>
        )}
        {recentRuns.length > 0 && (
          <details className="mt-3 text-[12px] text-label-secondary">
            <summary className="cursor-pointer text-info-ink">Persisted receipts ({recentRuns.length})</summary>
            <ul className="mt-1 space-y-1 font-mono">
              {recentRuns.slice(0, 10).map((r, i) => {
                const tqNum = Number(r.tq);
                const tqInvalid = r.valid === false || !Number.isFinite(tqNum) || tqNum >= 1e18;
                return (
                  <li key={String(r.run_id ?? i)}>
                    {String(r.run_id)} · {String(r.spec_kind)} · TQ={tqInvalid ? 'invalid (refused)' : String(r.tq)} · {String(r.verification_method || 'n/a')}
                  </li>
                );
              })}
            </ul>
          </details>
        )}
      </div>

      <div className="rounded-card border border-warning-edge bg-warning-wash p-4">
        <div className="text-label font-semibold text-text">Governed proposer rerun — LLM spend, not QPU</div>
        <div className="text-[12px] text-muted">
          Calls <span className="font-mono">POST /api/codesign/rerun</span>: session-scoped, idempotent, bounded. Local providers cost $0;
          cloud is BYOK (provider bills your key, Kubona records an estimate) and never debits the QPU session cap.
        </div>
        <div className="mt-3 flex flex-wrap gap-2 items-center">
          <select aria-label="Rerun session" value={rerunSessionId} onChange={(e) => { setRerunSessionId(e.target.value); setRerunRequestId(''); }} className="max-w-[18rem] rounded-control-compact bg-field border border-border px-2 py-1 text-label text-text">
            {rerunSessions.length === 0 && <option value="" className="bg-surface text-text">no sessions — create one in Campaigns</option>}
            {rerunSessions.map((s) => (
              <option key={s.id} value={s.id} className="bg-surface text-text">{s.title || s.id.slice(0, 8)}</option>
            ))}
          </select>
          <select aria-label="Rerun spec" value={rerunSpec} onChange={(e) => { setRerunSpec(e.target.value); setRerunRequestId(''); }} className="rounded-control-compact bg-field border border-border px-2 py-1 text-label text-text">
            {['and2', 'cz-phase', 'copy1', 'xor2'].map((k) => (
              <option key={k} value={k} className="bg-surface text-text">{k}</option>
            ))}
          </select>
          <input aria-label="Proposer steps" value={rerunSteps} onChange={(e) => { setRerunSteps(e.target.value); setRerunRequestId(''); }} className="w-16 rounded-control-compact bg-field border border-border text-text px-2 py-1 text-label font-mono" title="steps 1..48" />
          <input aria-label="Max tokens per step" value={rerunTokens} onChange={(e) => { setRerunTokens(e.target.value); setRerunRequestId(''); }} className="w-20 rounded-control-compact bg-field border border-border text-text px-2 py-1 text-label font-mono" title="tokens 1..1024" />
          <input aria-label="Rerun tests" value={rerunTests} onChange={(e) => { setRerunTests(e.target.value); setRerunRequestId(''); }} className="w-16 rounded-control-compact bg-field border border-border text-text px-2 py-1 text-label font-mono" title="tests 1..512" />
          <input aria-label="Rerun seed" value={rerunSeed} onChange={(e) => { setRerunSeed(e.target.value); setRerunRequestId(''); }} className="w-16 rounded-control-compact bg-field border border-border text-text px-2 py-1 text-label font-mono" />
          <input aria-label="Per-run budget USD" value={rerunMaxUsd} onChange={(e) => { setRerunMaxUsd(e.target.value); setRerunRequestId(''); }} className="w-20 rounded-control-compact bg-field border border-border text-text px-2 py-1 text-label font-mono" title="USD cap for cloud BYOK" />
          <button onClick={runRerun} disabled={rerunBusy || rerunSessions.length === 0} className="rounded-control-compact bg-warning-wash border border-warning-edge px-3 py-1 text-label text-warning-ink disabled:opacity-50">
            {rerunBusy ? 'Running…' : rerunRequestId ? 'Retry same request' : 'Run proposer'}
          </button>
        </div>
        {rerunRequestId && (
          <div className="mt-2 text-[12px] text-muted">
            request_id <span className="font-mono">{rerunRequestId}</span> is pinned for retry;{' '}
            <button onClick={() => { setRerunRequestId(''); setRerunError(null); }} className="underline text-info-ink">start a new request</button>{' '}
            after changing inputs.
          </div>
        )}
        {rerunError && <div role="alert" className="mt-2 text-label text-danger-ink">{rerunError}</div>}
        {writeSettlementLabel(rerunWrite.write) && (
          <p role="status" className="mt-2 text-label font-mono text-muted">{writeSettlementLabel(rerunWrite.write)}</p>
        )}
        {rerunRes && (
          <div className="mt-2 text-label text-label-secondary font-mono">
            <div>run {rerunRes.run_id} · {rerunRes.provider}/{rerunRes.model} · billing {rerunRes.billing} ({rerunRes.payer})</div>
            <div>est ${rerunRes.estimated_usd.toFixed(4)} / budget ${rerunRes.budget_usd.toFixed(2)} · steps {rerunRes.steps} · provenance {rerunRes.provenance_status}</div>
            <div>
              best: {rerunRes.best
                ? `${rerunRes.best.toffoli}T × ${rerunRes.best.peak_qubits}Q = ${rerunRes.best.tq}`
                : 'none'} · {rerunRes.stopped_reason || 'ok'}
            </div>
            <details className="mt-1">
              <summary className="cursor-pointer text-[12px] text-info-ink">Trials ({rerunRes.trials.length})</summary>
              <ul className="mt-1 space-y-0.5 text-[12px] text-label-secondary">
                {rerunRes.trials.map((t) => (
                  <li key={t.step}>
                    step {t.step}: {t.valid ? `${t.toffoli}T × ${t.peak_qubits}Q = ${t.tq}` : 'invalid'} · {t.reason}
                  </li>
                ))}
              </ul>
            </details>
          </div>
        )}
      </div>

      <div className="rounded-card border border-border bg-surface p-4">
        <div className="text-label font-semibold text-text">Batch evaluation + frontier (≤64 artifacts) — read-only</div>
        <div className="text-[12px] text-muted">Each artifact is scored by the Python evaluator; the returned frontier is the evaluator&apos;s Map-Elites cells, not a client-side summary.</div>
        <textarea aria-label="Batch artifacts JSON" value={batchArtifacts} onChange={(e) => setBatchArtifacts(e.target.value)} rows={3} className="mt-2 w-full rounded-control-compact bg-field border border-border text-text px-2 py-1 text-label font-mono" />
        <button onClick={() => void runBatch()} disabled={batchBusy} className="mt-2 rounded-control-compact bg-info-wash border border-info-edge px-3 py-1 text-label text-info-ink disabled:opacity-50">
          {batchBusy ? 'Scoring…' : 'Run batch'}
        </button>
        {batchError && <div role="alert" className="mt-2 text-label text-danger-ink">{batchError}</div>}
        {batchRes && (
          <div className="mt-2 text-label text-label-secondary font-mono">
            <div>spec {batchRes.spec_kind} · artifacts {batchRes.details.length} · valid {batchRes.details.filter((d) => d.valid === true).length}</div>
            <div className="mt-1 text-[12px] text-muted">frontier {JSON.stringify(batchRes.frontier).slice(0, 500)}</div>
            <ul className="mt-1 max-h-40 overflow-y-auto space-y-0.5 text-[12px]">
              {batchRes.details.slice(0, 20).map((d, i) => (
                <li key={i}>{d.valid === true ? `${String(d.toffoli)}T × ${String(d.peak_qubits)}Q = ${String(d.tq)}` : 'invalid'} · ε {String(d.eps_bound_97_5 ?? '—')}</li>
              ))}
            </ul>
          </div>
        )}
      </div>

      <div className="rounded-card border border-border bg-surface p-4">
        <div className="text-label font-semibold text-text">Families (anti-caution fix) — read-only</div>
        <div className="text-[12px] text-muted">N tracks mature separately on one spec, elites cross-pollinate, the widen-nudge names the most stagnant track. Human nudge reads the output — never auto-prompt-injection.</div>
        <div className="mt-3 flex flex-wrap gap-2">
          <select aria-label="Family spec" value={famSpec} onChange={(e) => setFamSpec(e.target.value)} className="rounded-control-compact bg-field border border-border px-2 py-1 text-label text-text">
            {['and2', 'cz-phase', 'copy1', 'xor2'].map((k) => (
              <option key={k} value={k} className="bg-surface text-text">{k}</option>
            ))}
          </select>
          <input aria-label="Families (comma list)" value={famFamilies} onChange={(e) => setFamFamilies(e.target.value)} className="w-40 rounded-control-compact bg-field border border-border text-text px-2 py-1 text-label font-mono" />
          <input aria-label="Share rounds" value={famRounds} onChange={(e) => setFamRounds(e.target.value)} className="w-16 rounded-control-compact bg-field border border-border text-text px-2 py-1 text-label font-mono" />
          <label className="flex items-center gap-1 text-[12px] text-muted">
            κ
            <input aria-label="Kappa" type="range" min={1} max={3} step={1} value={famKappa} onChange={(e) => setFamKappa(e.target.value)} className="w-16 accent-accent" />
          </label>
          <button onClick={runFamilies} disabled={famBusy} className="rounded-control-compact bg-info-wash border border-info-edge px-3 py-1 text-label text-info-ink disabled:opacity-50">
            {famBusy ? 'Running…' : 'Run families'}
          </button>
        </div>
        <textarea aria-label="Family offers JSON" value={famOffers} onChange={(e) => setFamOffers(e.target.value)} rows={3} className="mt-2 w-full rounded-control-compact bg-field border border-border text-text px-2 py-1 text-label font-mono" />
        {famError && <div role="alert" className="mt-2 text-label text-danger-ink">{famError}</div>}
          {famRes && (
            <div className="mt-2 text-label text-label-secondary">
              <div className="font-mono">
                offers: {famRes.offers.map((o) => `${o.family} ${o.valid ? `${o.toffoli}T ${o.improved ? '✓' : '='}` : 'invalid'}`).join(' · ')}
              </div>
              <div className="mt-1 font-mono">elites: {Object.entries(famRes.elites).map(([f, e]) => `${f} ${e.toffoli}T×${e.qubits}Q`).join(' · ') || 'none yet'}</div>
            <div className="mt-1 font-mono text-[12px] text-muted">
              stagnation: {Object.entries(famRes.stagnation).map(([f, s]) => `${f}:${s}`).join(' ')} · lineage {famRes.lineage_len}
            </div>
            <div className="mt-1 text-[12px] text-warning-ink">widen-nudge: {famRes.widen_nudge.nudge} ({famRes.widen_nudge.offers_since_improvement} offers since improvement)</div>
            <div className="mt-1 text-[12px] text-label-secondary">
              sharing: {famRes.shares.map((s, i) => `round ${i + 1}: ${s.offers} offers → ${s.improvements} improvements`).join('; ') || 'no share rounds'}
            </div>
            <details className="mt-1">
              <summary className="cursor-pointer text-[12px] text-info-ink">Lineage ({famRes.lineage_len} events{famRes.lineage.length < famRes.lineage_len ? `, showing last ${famRes.lineage.length}` : ''})</summary>
              <ul className="mt-1 space-y-0.5 font-mono text-[12px] text-muted">
                {famRes.lineage.map((e, i) => (
                  <li key={i}>
                    {String(e.family)} · {String(e.toffoli)}T {e.improved ? 'improved' : 'no improvement'}
                    {typeof e.parent === 'string' && e.parent !== '' ? ` · ← ${e.parent}` : ''}
                  </li>
                ))}
              </ul>
            </details>
          </div>
        )}
      </div>

      <div className="rounded-card border border-border bg-surface p-4">
        <div className="text-label font-semibold text-text">Kappa sweep + failure-budget — read-only</div>
        <div className="text-[12px] text-muted">κ=1..3 via the Go rail (same formula both sides). Sweep always covers all three κ — the κ field above is not used here. Budget is the server-sealed Table-S4 union bound (Python math, Go rail).</div>
        <div className="mt-3 flex flex-wrap gap-2">
          <button onClick={scoreSweep} className="rounded-control-compact bg-info-wash border border-info-edge px-3 py-1 text-label text-info-ink">Sweep κ=1..3</button>
          {sweep && <span className="text-label text-text font-mono">κ1={sweep.k1} κ2={sweep.k2} κ3={sweep.k3}</span>}
          {sweepError && <span role="alert" className="text-label text-danger-ink">{sweepError}</span>}
        </div>
        <textarea aria-label="Budget rows" value={budgetRows} onChange={(e) => setBudgetRows(e.target.value)} rows={2} className="mt-3 w-full rounded-control-compact bg-field border border-border text-text px-2 py-1 text-label font-mono" />
        <button onClick={scoreBudgetServer} disabled={budgetBusy} className="mt-2 rounded-control-compact bg-info-wash border border-info-edge px-3 py-1 text-label text-info-ink disabled:opacity-50">
          {budgetBusy ? 'Scoring…' : 'Seal union bound'}
        </button>
        {budget && (
          <div className="mt-2 text-label text-text font-mono">
            <ul className="space-y-0.5">
              {budget.rows.map((r, i) => (
                <li key={i}>
                  {r.per_use_rate != null && r.uses != null
                    ? `${r.source}: ${r.per_use_rate} × ${r.uses} = ${r.contribution.toExponential(3)}`
                    : `${r.source}: ${r.contribution.toExponential(3)}`}
                </li>
              ))}
            </ul>
            <div className="mt-1">union ≤ {budget.union_bound.toExponential(3)} (server-sealed)</div>
          </div>
        )}
        {budgetError && <div role="alert" className="mt-2 text-label text-danger-ink">{budgetError}</div>}
      </div>

      <details className="rounded-card border border-border bg-surface p-4">
        <summary className="cursor-pointer text-label font-semibold text-text">DQI loss bound (Eq 25) — local estimate</summary>
        <div className="text-[12px] text-muted mt-1">|⟨f⟩impl−⟨f⟩| ≤ 4ε⟨f⟩. Paper gate 100/100k → ε≤2.434e−3; RS 0.5763/Prange 0.5009 → ≤7.4% of advantage.</div>
        <DqiBoundWidget />
      </details>

      <details className="rounded-card border border-border bg-surface p-4 text-[12px] text-label-secondary">
        <summary className="cursor-pointer text-label font-semibold text-text">Domain packs — live registry (served, never hand-typed)</summary>
        {!packs && !packsError && <div className="mt-1 text-muted">Loading pack registry…</div>}
        {packsError && <div className="mt-1 text-danger-ink">{packsError}</div>}
        {packs && (
          <ul className="mt-1 space-y-1 font-mono">
            {(packs.order ?? []).map((name) => {
              const p = (packs.packs ?? []).find((x) => x.name === name);
              if (!p) return null;
              return (
                <li key={name} title={(p.evidence_reqs ?? []).join('; ')}>
                  {p.name} · v{p.version} · {p.status} · anchor-required{p.anchor_ref ? ` · ${p.anchor_ref}` : ''}{p.proof_ref ? ` · ${p.proof_ref}` : ''}
                </li>
              );
            })}
          </ul>
        )}
        <div className="mt-1 text-muted">Promotion to active needs anchor_ref + proof_ref in the ledger. A pack name is not a result.</div>
        {packs && (packs.order ?? []).length > 0 && (
          <div className="mt-3 pt-2 border-t border-border flex flex-wrap items-center gap-2">
            <select
              aria-label="Pack to promote"
              value={promotePackName || (packs.order ?? [])[0] || ''}
              onChange={(e) => setPromotePackName(e.target.value)}
              className="rounded-control-compact bg-field border border-border px-2 py-1 text-text"
            >
              {(packs.order ?? []).map((name) => (
                <option key={name} value={name} className="bg-surface text-text">{name}</option>
              ))}
            </select>
            {(recentRuns.length > 0 || settledJobs.length > 0 || qecJoint.length > 0) ? (
              <Select
                label="Anchor run (ledger)"
                hideLabel
                value={promoteAnchorRef}
                onChange={(e) => setPromoteAnchorRef(e.target.value)}
                options={[
                  { value: '', label: 'anchor_ref (resolved ledger run)…' },
                  ...recentRuns.map((r) => ({
                    value: String(r.run_id ?? ''),
                    label: `${String(r.run_id ?? '')} · ${String(r.spec_kind ?? 'run')}${r.valid === true ? ' · valid' : ''}`,
                  })),
                  ...settledJobs
                    .filter((j) => /^(vqe|qec_|thermodynamic_limit|spin_chain|qaoa|geometry_optimization|reaction|excited_state)/.test(j.job_type))
                    .map((j) => ({
                      value: j.id,
                      label: `${j.job_type} · ${j.id.slice(0, 12)} · settled`,
                    })),
                  ...qecJoint.map((q) => ({
                    value: q.run_id,
                    label: `QEC ${q.code_family || 'css'} [[${q.n},${q.k},${q.d_proved || '?'}]] · ${q.run_id.slice(0, 12)}`,
                  })),
                ]}
              />
            ) : (
              <Field label="Anchor ref" hideLabel placeholder="anchor_ref (run id)" value={promoteAnchorRef} onChange={(e) => setPromoteAnchorRef(e.target.value)} />
            )}
            {(recentRuns.some((r) => r.valid === true) || settledJobs.length > 0 || qecJoint.length > 0) ? (
              <Select
                label="Proof run (ledger, verified)"
                hideLabel
                value={promoteProofRef}
                onChange={(e) => setPromoteProofRef(e.target.value)}
                options={[
                  { value: '', label: 'proof_ref (verified ledger run)…' },
                  ...qecJoint.filter((q) => q.d_proved > 0).map((q) => ({
                    value: q.run_id,
                    label: `QEC PROVED ${q.code_family || 'css'} [[${q.n},${q.k},${q.d_proved}]] · ${q.run_id.slice(0, 12)}`,
                  })),
                  ...recentRuns.filter((r) => r.valid === true).map((r) => ({
                    value: String(r.run_id ?? ''),
                    label: `${String(r.run_id ?? '')} · ${String(r.spec_kind ?? 'run')} · verified`,
                  })),
                  ...settledJobs
                    .filter((j) => /^(qec_code_eval|qec_distance|qec_magic_state_search|vqe_run|qec_memory_sim)/.test(j.job_type))
                    .map((j) => ({
                      value: j.id,
                      label: `${j.job_type} · ${j.id.slice(0, 12)} · settled`,
                    })),
                  ...qecJoint.filter((q) => q.d_proved <= 0).map((q) => ({
                    value: q.run_id,
                    label: `QEC ${q.code_family || 'css'} [[${q.n},${q.k},?]] · ${q.run_id.slice(0, 12)}`,
                  })),
                ]}
              />
            ) : (
              <Field label="Proof ref" hideLabel placeholder="proof_ref (verified run id)" value={promoteProofRef} onChange={(e) => setPromoteProofRef(e.target.value)} />
            )}
            <button
              type="button"
              disabled={promoteBusy || !promoteAnchorRef.trim() || !promoteProofRef.trim()}
              onClick={async () => {
                const targetPack = promotePackName || packs.order[0];
                setPromoteBusy(true);
                setPromoteMsg(null);
                try {
                  const res = await apiFetch(`${API_BASE}/api/codesign/packs/${encodeURIComponent(targetPack)}/promote`, {
                    method: 'POST',
                    headers: authHeaders({ 'Content-Type': 'application/json' }),
                    body: JSON.stringify({ anchor_ref: promoteAnchorRef.trim(), proof_ref: promoteProofRef.trim() }),
                  });
                  const body = (await res.json().catch(() => ({}))) as Record<string, unknown>;
                  if (!res.ok) {
                    setPromoteMsg(`Refused: ${String(body.message ?? body.error ?? `HTTP ${res.status}`)}`);
                  } else {
                    setPromoteMsg(`Promoted pack ${targetPack} to active.`);
                    const refreshed = await fetchCodesignPacks();
                    if (refreshed.ok) setPacks(refreshed.result);
                  }
                } finally {
                  setPromoteBusy(false);
                }
              }}
              className="rounded-control-compact bg-info-wash border border-info-edge px-3 py-1 text-info-ink disabled:opacity-40"
            >
              {promoteBusy ? 'Promoting…' : 'Promote pack'}
            </button>
            {promoteMsg && <span role="status" className="font-mono text-info-ink">{promoteMsg}</span>}
          </div>
        )}
      </details>

      {/* Instrument 3: BB-[[72,12,6]] Tanner Lattice & Parity Matrix (Chromosphere WebGPU) */}
      <div className="space-y-2" data-testid="bb72-tanner-panel">
        <React.Suspense fallback={<div className="text-caption text-muted">Loading BB-[[72,12,6]] Tanner lattice…</div>}>
          <LazyBloodShaderViewport defaultShader="bb72_tanner_lattice" compact />
        </React.Suspense>
      </div>

      {/* PROD-19: Live QASM -> Native QIR BaseProfile Compiler + Blood Myers Diff + AST Stats */}
      <LiveQasmQirDiffSection />

      <div className="rounded-card border border-warning-edge bg-warning-wash p-4 text-[12px] text-warning-ink">
        Validity ground truth is the Python kickmix evaluator (simulator-only, Aer local). This cockpit scores numbers only — never verdicts. Paper gains (12×/32×/39×/…) are Anthropic-claimed until independently rerun.
      </div>
    </div>
  );
}

function LiveQasmQirDiffSection() {
  const [bloodCapable, setBloodCapable] = useState(false);
  const [qasmInput, setQasmInput] = useState(DEFAULT_QASM_INPUT);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [compiled, setCompiled] = useState<{
    source_qasm: string;
    compiled_qir: string;
    num_qubits: number;
    gate_depth: number;
    total_gates: number;
    ast_tokens: number;
  } | null>(null);

  const runCompileDiff = useCallback(async () => {
    setBusy(true);
    setError(null);
    try {
      const { API_BASE } = await import('@/lib/api');
      const res = await fetch(`${API_BASE}/api/visual/qasm-compile-diff`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ qasm: qasmInput }),
      });
      if (!res.ok) throw new Error(`QIR compile-diff refused (HTTP ${res.status})`);
      const data = (await res.json()) as {
        ok?: boolean;
        source_qasm?: string;
        compiled_qir?: string;
        num_qubits?: number;
        gate_depth?: number;
        total_gates?: number;
        ast_tokens?: number;
      };
      if (data.ok && data.compiled_qir) {
        setCompiled({
          source_qasm: data.source_qasm ?? qasmInput,
          compiled_qir: data.compiled_qir,
          num_qubits: data.num_qubits ?? 0,
          gate_depth: data.gate_depth ?? 0,
          total_gates: data.total_gates ?? 0,
          ast_tokens: data.ast_tokens ?? 0,
        });
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : 'QIR compilation unavailable');
    } finally {
      setBusy(false);
    }
  }, [qasmInput]);

  useEffect(() => {
    let cancelled = false;
    void import('@/lib/blood-capability').then(({ probeBloodVisualCapability }) =>
      probeBloodVisualCapability().then((ok) => {
        if (cancelled || !ok) return;
        setBloodCapable(true);
        void runCompileDiff();
      }),
    );
    return () => {
      cancelled = true;
    };
    // Run initial capability probe + compile-diff once on mount
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  if (!bloodCapable) return null;

  return (
    <details open className="rounded-card border border-border bg-surface p-3 space-y-2.5" data-testid="codesign-qasm-diff-ast">
      <summary className="cursor-pointer text-label font-semibold text-text">
        Live OpenQASM ↔ Native QIR BaseProfile Compilation Diff &amp; AST (kubona-qir-core + Blood pkg/diff)
      </summary>
      <div className="space-y-2 pt-1">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span className="font-mono text-caption text-muted">
            {compiled
              ? `${compiled.num_qubits} qubits · depth ${compiled.gate_depth} · ${compiled.total_gates} gates · ${compiled.ast_tokens} AST tokens`
              : 'Ready to compile OpenQASM via kubona-qir-core'}
          </span>
          <Button size="compact" variant="secondary" disabled={busy} onClick={() => void runCompileDiff()}>
            {busy ? 'Compiling…' : 'Compile QIR & Diff'}
          </Button>
        </div>
        <TextArea
          label="OpenQASM circuit input"
          value={qasmInput}
          onChange={(e) => setQasmInput(e.target.value)}
          rows={5}
          spellCheck={false}
          className="font-mono text-caption"
        />
        {error && <p role="status" className="text-caption font-mono text-warning-ink">{error}</p>}
        {compiled && (
          <React.Suspense fallback={<div className="text-caption text-muted">Loading Blood QASM/QIR diff…</div>}>
            <LazyBloodDiffViewer
              baselineText={compiled.source_qasm}
              candidateText={compiled.compiled_qir}
              title="Live OpenQASM vs Compiled QIR BaseProfile LLVM IR"
              baselineLabel="OpenQASM Source"
              candidateLabel="Native QIR LLVM IR"
            />
          </React.Suspense>
        )}
      </div>
    </details>
  );
}
