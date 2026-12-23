'use client';

import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Badge } from '@/components/ui/Badge';
import { Button } from '@/components/ui/Button';
import { EmptyState } from '@/components/ui/EmptyState';
import { Field, Select, TextArea } from '@/components/ui/Forms';
import { QecDiscoveryStudio } from './QecDiscoveryStudio';
import { createManuscript } from '@/domain/publication';
import { buildFallbackDagLayout, parseDagInputs, type DagLayoutResult } from '@/components/sovereign/proof-dag-layout';
import type { ProofDagWorkerRequest, ProofDagWorkerResponse } from '@/components/sovereign/proof-dag.worker';
import {
  collapseHypothesis,
  createLabKnowledge,
  createPlan,
  executePlan,
  fetchHypotheses,
  fetchJobs,
  fetchLabKnowledge,
  fetchPlans,
  fetchResearchGraph,
  generateHypotheses,
  retractLabKnowledge,
  runHypothesisTournament,
  setHypothesisStatus,
  setPlanStatus,
  type ExperimentPlanRecord,
  type HypothesisRecord,
  type Job,
  type LabKnowledgeEntry,
  type ResearchGraphPayload,
} from '@/domain/research';

type PipelineTab = 'hypotheses' | 'plans' | 'graph' | 'knowledge' | 'qec';
const QEC_JOB_TYPES = new Set([
  'qec_code_eval',
  'qec_distance',
  'qec_memory_sim',
  'qec_campaign_a',
  'qec_campaign_b',
  'qec_magic_state_search',
]);

function defaultPlanSpecForMethod(method: string): Record<string, unknown> {
  switch (method) {
    case 'qaoa':
      return { kind: 'qaoa', layers: 2, shots: 2048, max_iterations: 40 };
    case 'spin_chain':
      return { kind: 'spin_chain', model: 'tfim', n_sites: 4, coupling: 1.0, field: 1.0, layers: 2, shots: 2048 };
    case 'pes':
      return { kind: 'pes', molecule: 'H2', r_min: 0.5, r_max: 2.0, steps: 5, layers: 2, shots: 4096 };
    case 'qec_memory_sim':
      return { kind: 'qec_memory_sim', code_family: 'surface_d3', distance: 3, rounds: 3, decoder: 'bplsd', p_physical: 0.003, shots: 2048 };
    case 'qec_code_eval':
      return { kind: 'qec_code_eval', code_family: 'weight5_bb', n: 72, k: 12, d: 6, decoder: 'bplsd', p_physical: 0.003, shots: 2048 };
    case 'qec_distance':
      return { kind: 'qec_distance', code_family: 'weight5_bb', n: 72, k: 12, d: 6, decoder: 'bplsd' };
    case 'qec_campaign_a':
      return { kind: 'qec_campaign_a', code_family: 'weight5_bb', generations: 2, p_physical: 0.003, shots: 2048 };
    case 'qec_campaign_b':
      return { kind: 'qec_campaign_b', code_family: 'weight5_bb', schedules: ['serial', 'parallel'], p_physical: 0.003, shots: 2048 };
    case 'qec_magic_state_search':
      return { kind: 'qec_magic_state_search', code_family: 'magic_15_1_3', p_physical: 0.001, shots: 2048 };
    case 'vqe_repeats':
      return { kind: 'vqe_repeats', molecule: 'H2', bond_distance: 0.7414, layers: 2, shots: 4096, repeats: 3 };
    case 'excited_state':
      return { kind: 'excited_state', molecule: 'H2', bond_distance: 0.7414, layers: 2, shots: 4096, penalty: 10.0 };
    default:
      return { kind: 'vqe', molecule: 'H2', bond_distance: 0.7414, layers: 2, shots: 4096, max_iterations: 40 };
  }
}

export function ResearchPipelinePanel({ sessionId }: { sessionId: string | null }) {
  const [tab, setTab] = useState<PipelineTab>('hypotheses');
  const [hypotheses, setHypotheses] = useState<HypothesisRecord[]>([]);
  const [plans, setPlans] = useState<ExperimentPlanRecord[]>([]);
  const [graph, setGraph] = useState<ResearchGraphPayload | null>(null);
  const [workerLayout, setWorkerLayout] = useState<{ key: string; layout: DagLayoutResult } | null>(null);
  const layoutSeqRef = useRef(0);
  const [knowledge, setKnowledge] = useState<LabKnowledgeEntry[]>([]);
  const [qecJobs, setQecJobs] = useState<Job[]>([]);
  const [goal, setGoal] = useState('');
  const [useLLM, setUseLLM] = useState(false);
  const [manualStmt, setManualStmt] = useState('');
  const [manualFalsifier, setManualFalsifier] = useState('');
  const [manualRationale, setManualRationale] = useState('');
  const [manualKind, setManualKind] = useState('vqe');
  const [planHypId, setPlanHypId] = useState('');
  const [planStatement, setPlanStatement] = useState('');
  const [planMethod, setPlanMethod] = useState('vqe');
  const [planSpecExtra, setPlanSpecExtra] = useState('');
  const [planMolecule, setPlanMolecule] = useState('');
  const [planBond, setPlanBond] = useState('');
  const [planShots, setPlanShots] = useState('');
  const [planObservable, setPlanObservable] = useState('energy');
  const [planMetric, setPlanMetric] = useState('fci_exact_energy');
  const [planTolerance, setPlanTolerance] = useState('0.01');
  const [planStopRule, setPlanStopRule] = useState('stop after 1 measured run');
  const [planBudget, setPlanBudget] = useState('1');
  const [priorNegativeGate, setPriorNegativeGate] = useState<string | null>(null);
  const [graphZoom, setGraphZoom] = useState(1);
  const [graphKindFilter, setGraphKindFilter] = useState<string>('all');
  const [selectedGraphNodeId, setSelectedGraphNodeId] = useState<string | null>(null);
  const [knowledgeQuery, setKnowledgeQuery] = useState('');
  const [knowledgeKind, setKnowledgeKind] = useState('negative_result');
  const [knowledgeTitle, setKnowledgeTitle] = useState('');
  const [knowledgeStatement, setKnowledgeStatement] = useState('');
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  const pipelineLayout = useMemo(() => {
    if (!graph) return null;
    const rawNodes = Array.isArray(graph.nodes) ? graph.nodes : [];
    const rawEdges = Array.isArray(graph.edges) ? graph.edges : [];
    const { nodes, edges } = parseDagInputs(rawNodes, rawEdges);
    return buildFallbackDagLayout(nodes, edges, []);
  }, [graph]);

  const layoutKey = useMemo(() => (pipelineLayout ? pipelineLayout.nodes.map((n) => n.id).join(',') : ''), [pipelineLayout]);

  useEffect(() => {
    if (!pipelineLayout || typeof Worker === 'undefined') return;
    const seq = (layoutSeqRef.current += 1);
    const activeKey = layoutKey;
    let worker: Worker | null = null;
    try {
      worker = new Worker(new URL('../sovereign/proof-dag.worker.ts', import.meta.url), { type: 'module' });
      worker.onmessage = (event: MessageEvent<ProofDagWorkerResponse>) => {
        if (event.data.seq !== seq) return;
        if ('layout' in event.data) setWorkerLayout({ key: activeKey, layout: event.data.layout });
      };
      const payload: ProofDagWorkerRequest = {
        seq, nodes: pipelineLayout.nodes, edges: pipelineLayout.edges, wireCuts: [], hasCycle: pipelineLayout.hasCycle,
      };
      worker.postMessage(payload);
    } catch {
      // The synchronous layout is already rendered.
    }
    return () => { worker?.terminate(); };
  }, [pipelineLayout, layoutKey]);

  const loadAll = useCallback(async () => {
    if (!sessionId) return;
    const [h, p, g, k, jobs] = await Promise.all([
      fetchHypotheses(sessionId),
      fetchPlans(sessionId),
      fetchResearchGraph(sessionId),
      fetchLabKnowledge(sessionId, knowledgeQuery.trim() || undefined),
      fetchJobs(sessionId),
    ]);
    if (h) setHypotheses(h.hypotheses ?? []);
    if (p) setPlans(p.plans ?? []);
    if (g) setGraph(g);
    if (k) setKnowledge(k.entries ?? []);
    setQecJobs((jobs ?? []).filter((j) => QEC_JOB_TYPES.has(j.job_type)));
  }, [sessionId, knowledgeQuery]);

  useEffect(() => {
    if (!sessionId) return;
    let active = true;
    void Promise.all([
      fetchHypotheses(sessionId),
      fetchPlans(sessionId),
      fetchResearchGraph(sessionId),
      fetchLabKnowledge(sessionId),
      fetchJobs(sessionId),
    ]).then(([h, p, g, k, jobs]) => {
      if (!active) return;
      if (h) setHypotheses(h.hypotheses ?? []);
      if (p) setPlans(p.plans ?? []);
      if (g) setGraph(g);
      if (k) setKnowledge(k.entries ?? []);
      setQecJobs((jobs ?? []).filter((j) => QEC_JOB_TYPES.has(j.job_type)));
    });
    return () => { active = false; };
  }, [sessionId]);

  if (!sessionId) {
    return <EmptyState title="No session">Select a session to manage hypotheses, plans, and lab knowledge.</EmptyState>;
  }

  const handleGenerate = async () => {
    setBusy('generate');
    setError(null);
    setNotice(null);
    const res = await generateHypotheses(sessionId, {
      goal: goal.trim() || undefined,
      count: 6,
      use_llm: useLLM,
    });
    if (!res.ok) setError(res.error);
    else {
      setHypotheses(res.data.hypotheses ?? []);
      setNotice(`Generated ${res.data.hypotheses?.length ?? 0} hypothesis candidate(s).`);
    }
    setBusy(null);
  };

  const handleTournament = async () => {
    setBusy('tournament');
    setError(null);
    setNotice(null);
    const res = await runHypothesisTournament(sessionId);
    if (!res.ok) setError(res.error);
    else {
      if (Array.isArray(res.data.hypotheses) && res.data.hypotheses.length > 0) {
        setHypotheses(res.data.hypotheses);
      } else {
        await loadAll();
      }
      setNotice('Elo tournament completed.');
    }
    setBusy(null);
  };

  const handleHypStatus = async (id: string, status: string) => {
    setBusy(`hyp-${id}`);
    setError(null);
    setNotice(null);
    const res = await setHypothesisStatus(sessionId, id, status);
    if (!res.ok) setError(res.error);
    else {
      setNotice(`Hypothesis marked ${status}.`);
      await loadAll();
    }
    setBusy(null);
  };

  const handleCollapse = async (h: HypothesisRecord) => {
    const completedPlan = plans.find((p) => p.hypothesis_id === h.id && p.status === 'completed');
    setBusy(`collapse-${h.id}`);
    setError(null);
    setNotice(null);
    const res = await collapseHypothesis(sessionId, h.id, completedPlan ? { plan_id: completedPlan.id } : {});
    if (!res.ok) setError(res.error);
    else {
      setNotice('Hypothesis collapsed with evidence.');
      await loadAll();
    }
    setBusy(null);
  };

  const handleManualHypothesis = async () => {
    if (!manualStmt.trim() || !manualFalsifier.trim()) {
      setError('Both statement and falsifier are required to register a manual hypothesis.');
      return;
    }
    setBusy('manual-hyp');
    setError(null);
    setNotice(null);
    const res = await generateHypotheses(sessionId, {
      statement: manualStmt.trim(),
      falsifier: manualFalsifier.trim(),
      rationale: manualRationale.trim() || undefined,
      experiment_kind: manualKind,
    });
    if (!res.ok) setError(res.error);
    else {
      setManualStmt('');
      setManualFalsifier('');
      setManualRationale('');
      setNotice('Registered manual falsifiable hypothesis.');
      await loadAll();
    }
    setBusy(null);
  };

  const handleCreateKnowledge = async () => {
    if (!sessionId) return;
    if (!knowledgeStatement.trim()) {
      setError('Knowledge statement is required.');
      return;
    }
    setBusy('knowledge-create');
    setError(null);
    const res = await createLabKnowledge(sessionId, {
      kind: knowledgeKind,
      title: knowledgeTitle.trim() || knowledgeStatement.trim().slice(0, 80),
      statement: knowledgeStatement.trim(),
    });
    if (!res.ok) setError(res.error);
    else {
      setKnowledgeTitle('');
      setKnowledgeStatement('');
      setNotice(`Recorded lab knowledge ${res.entry.id}.`);
      await loadAll();
    }
    setBusy(null);
  };

  const handleRetractKnowledge = async (id: string) => {
    if (!sessionId) return;
    setBusy(`knowledge-retract-${id}`);
    setError(null);
    const res = await retractLabKnowledge(sessionId, id);
    if (!res.ok) setError(res.error);
    else {
      setNotice(`Retracted lab knowledge ${id}.`);
      await loadAll();
    }
    setBusy(null);
  };

  const handleCreatePlan = async (acknowledgePriorNegative = false) => {
    const tol = Number(planTolerance);
    const bud = Number(planBudget);
    if (!Number.isFinite(tol) || tol < 0) {
      setError('Tolerance must be >= 0.');
      return;
    }
    if (!Number.isFinite(bud) || bud < 0) {
      setError('Budget must be >= 0.');
      return;
    }
    let specExtra: Record<string, unknown> = {};
    if (planSpecExtra.trim()) {
      try {
        const parsed = JSON.parse(planSpecExtra);
        if (parsed === null || Array.isArray(parsed) || typeof parsed !== 'object') {
          setError('Spec overrides must be a JSON object.');
          return;
        }
        specExtra = parsed as Record<string, unknown>;
      } catch {
        setError('Spec overrides are not valid JSON.');
        return;
      }
    }
    setBusy('create-plan');
    setError(null);
    setNotice(null);
    const res = await createPlan(sessionId, {
      hypothesis_id: planHypId || undefined,
      statement: planStatement.trim() || undefined,
      method: planMethod,
      observable: planObservable.trim() || 'energy',
      acceptance_metric: planMetric.trim() || 'fci_exact_energy',
      tolerance: tol,
      stop_rule: planStopRule.trim() || 'stop after 1 measured run',
      budget_usd: bud,
      ...(acknowledgePriorNegative ? { acknowledge_prior_negative: true } : {}),
      ...(planHypId
        ? (() => {
            const patch: Record<string, unknown> = {
              ...(['vqe', 'vqe_repeats', 'pes', 'excited_state'].includes(planMethod)
                ? {
                    ...(planMolecule.trim() ? { molecule: planMolecule.trim() } : {}),
                    ...(Number(planBond) > 0 ? { bond_distance: Number(planBond) } : {}),
                    ...(Number(planShots) > 0 ? { shots: Math.round(Number(planShots)) } : {}),
                  }
                : {}),
              ...specExtra,
            };
            return Object.keys(patch).length > 0 ? { spec_patch: patch } : {};
          })()
        : {
        spec: {
          ...defaultPlanSpecForMethod(planMethod),
          ...(['vqe', 'vqe_repeats', 'pes', 'excited_state'].includes(planMethod)
            ? {
                ...(planMolecule.trim() ? { molecule: planMolecule.trim() } : {}),
                ...(Number(planBond) > 0 ? { bond_distance: Number(planBond) } : {}),
                ...(Number(planShots) > 0 ? { shots: Math.round(Number(planShots)) } : {}),
              }
            : {}),
          ...specExtra,
        },
      }),
    });
    if (!res.ok) {
      if (/prior_negative|prior negative/i.test(res.error)) {
        setPriorNegativeGate(res.error);
      }
      setError(res.error);
    } else {
      setPriorNegativeGate(null);
      setNotice(`Pre-registered plan ${res.data.plan?.id ?? ''} created.`);
      setPlanStatement('');
      await loadAll();
    }
    setBusy(null);
  };

  const handlePlanStatus = async (id: string, status: 'approved' | 'rejected') => {
    setBusy(`plan-${id}`);
    setError(null);
    setNotice(null);
    const res = await setPlanStatus(sessionId, id, status);
    if (!res.ok) setError(res.error);
    else {
      setNotice(`Plan ${status}.`);
      await loadAll();
    }
    setBusy(null);
  };

  const handleDraftManuscriptFromPlan = async (plan: ExperimentPlanRecord) => {
    setBusy(`draft-plan-${plan.id}`);
    setError(null);
    setNotice(null);
    const requestId = typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function'
      ? crypto.randomUUID()
      : `plan-ms-${Date.now()}`;
    const res = await createManuscript(sessionId, {
      request_id: requestId,
      title: plan.statement,
      document_type: 'academic_preprint',
      review_track: 'empirical_simulation',
      evidence_refs: [`plan:${plan.id}`],
    });
    if (!res.ok) {
      setError(res.error || 'Manuscript draft from plan refused');
    } else {
      setNotice(`Created manuscript draft ${res.data.manuscript.id} with completed plan ${plan.id} evidence. Open Publication to verify and review it.`);
    }
    setBusy(null);
  };

  const handleExecutePlan = async (id: string) => {
    setBusy(`exec-${id}`);
    setError(null);
    setNotice(null);
    const res = await executePlan(sessionId, id);
    if (!res.ok) setError(res.error);
    else {
      const payload = res.data as { status?: string; plan?: { status?: string } };
      const finalStatus = payload.plan?.status ?? payload.status ?? 'completed';
      setNotice(`Plan execution finished (${finalStatus}).`);
      await loadAll();
    }
    setBusy(null);
  };

  const shortlisted = hypotheses.filter((h) => h.status === 'shortlisted' || h.status === 'collapsed');

  return (
    <section className="rounded-card border border-border bg-surface p-4 space-y-4" aria-label="Research pipeline">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h3 className="text-title font-semibold text-text">Research Pipeline</h3>
          <p className="text-label text-muted">
            Hypotheses, Elo ranking, pre-registered plans, research graph, and cumulative lab knowledge.
          </p>
        </div>
        <div className="flex flex-wrap gap-1.5">
          {(['hypotheses', 'plans', 'graph', 'knowledge', 'qec'] as const).map((key) => (
            <Button
              key={key}
              size="compact"
              variant={tab === key ? 'primary' : 'ghost'}
              onClick={() => setTab(key)}
            >
              {key === 'hypotheses'
                ? `Hypotheses (${hypotheses.length})`
                : key === 'plans'
                  ? `Plans (${plans.length})`
                  : key === 'graph'
                    ? 'Research Graph'
                    : key === 'knowledge'
                      ? `Lab Knowledge (${knowledge.length})`
                      : `QEC Claims (${qecJobs.length})`}
            </Button>
          ))}
          <Button size="compact" variant="ghost" onClick={() => void loadAll()}>
            Refresh
          </Button>
        </div>
      </div>

      {error && (
        <p role="alert" className="text-label text-danger-ink border border-danger-edge bg-danger-wash rounded-control px-3 py-2">
          {error}
        </p>
      )}
      {notice && <p role="status" className="text-label text-muted">{notice}</p>}

      {tab === 'hypotheses' && (
        <div className="space-y-3">
          <div className="flex flex-wrap items-end gap-2">
            <Field
              label="Research goal (optional)"
              value={goal}
              onChange={(e) => setGoal(e.target.value)}
              placeholder="e.g. close H2 STO-3G VQE discrepancy below 1.6 mHa"
              className="flex-1 min-w-48"
            />
            <Select
              label="Proposer"
              value={useLLM ? 'llm' : 'diagnostic'}
              onChange={(e) => setUseLLM(e.target.value === 'llm')}
              options={[
                { value: 'diagnostic', label: 'Diagnostic floor' },
                { value: 'llm', label: 'Diagnostic + LLM' },
              ]}
            />
            <Button size="compact" variant="primary" pending={busy === 'generate'} onClick={() => void handleGenerate()}>
              Generate hypotheses
            </Button>
            <Button
              size="compact"
              variant="secondary"
              pending={busy === 'tournament'}
              disabled={hypotheses.length < 2}
              onClick={() => void handleTournament()}
            >
              Run Elo tournament
            </Button>
          </div>

          <div className="rounded-row border border-border bg-card p-3 space-y-2">
            <div className="text-label font-semibold text-text">Author manual falsifiable hypothesis</div>
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
              <Field
                label="Hypothesis statement"
                value={manualStmt}
                onChange={(e) => setManualStmt(e.target.value)}
                placeholder="e.g. Givens 1-CZ ansatz lowers H2 STO-3G error below 1.6 mHa"
              />
              <Field
                label="Falsifier (required)"
                value={manualFalsifier}
                onChange={(e) => setManualFalsifier(e.target.value)}
                placeholder="e.g. Measured |Δ| > 1.6 mHa at 8192 shots"
              />
              <Field
                label="Rationale (optional)"
                value={manualRationale}
                onChange={(e) => setManualRationale(e.target.value)}
                placeholder="Mechanistic justification"
              />
              <Select
                label="Target experiment kind"
                value={manualKind}
                onChange={(e) => setManualKind(e.target.value)}
                options={[
                  { value: 'vqe', label: 'vqe' },
                  { value: 'pes', label: 'pes' },
                  { value: 'qaoa', label: 'qaoa' },
                  { value: 'spin_chain', label: 'spin_chain' },
                  { value: 'qec_memory_sim', label: 'qec_memory_sim' },
                  { value: 'qec_code_eval', label: 'qec_code_eval' },
                ]}
              />
            </div>
            <Button
              size="compact"
              variant="secondary"
              pending={busy === 'manual-hyp'}
              disabled={!manualStmt.trim() || !manualFalsifier.trim()}
              onClick={() => void handleManualHypothesis()}
            >
              Add manual hypothesis
            </Button>
          </div>

          {hypotheses.length === 0 ? (
            <EmptyState title="No hypotheses yet">Generate falsifiable probes from the measured campaign state.</EmptyState>
          ) : (
            <ul className="space-y-2">
              {hypotheses.map((h) => (
                <li key={h.id} className="rounded-row border border-border bg-card p-3 space-y-1.5 text-label">
                  <div className="flex flex-wrap items-start justify-between gap-2">
                    <div className="font-medium text-text">{h.statement}</div>
                    <div className="flex items-center gap-1.5 shrink-0">
                      <Badge tone={h.status === 'collapsed' ? 'success' : h.status === 'shortlisted' ? 'info' : 'neutral'}>
                        {h.status}
                      </Badge>
                      <Badge tone="neutral">score {Number(h.score ?? 0).toFixed(2)}</Badge>
                      {h.source && <Badge tone="neutral">{h.source}</Badge>}
                      {(h.novelty_status || typeof h.novelty_distance === 'number') && (
                        <Badge tone="neutral">
                          lexical novelty{h.novelty_status ? `: ${h.novelty_status}` : ''}{typeof h.novelty_distance === 'number' ? ` (${h.novelty_distance.toFixed(2)})` : ''}
                        </Badge>
                      )}
                    </div>
                  </div>
                  {h.falsifier && <p className="text-caption text-muted">Falsifier: {h.falsifier}</p>}
                  {plans.filter((p) => p.hypothesis_id === h.id).length > 0 && (
                    <div data-testid="hypothesis-plan-link" className="flex flex-wrap gap-1.5 text-caption font-code text-label-secondary">
                      {plans.filter((p) => p.hypothesis_id === h.id).map((p) => (
                        <span key={p.id} className="rounded-chip border border-border bg-surface px-2 py-0.5">
                          plan {p.id} · {p.status}
                          {p.job_id ? ` · job ${p.job_id.slice(0, 12)}` : ''}
                          {p.result ? ' · result recorded' : ''}
                        </span>
                      ))}
                    </div>
                  )}
                  <div className="flex flex-wrap items-center gap-1.5">
                    {h.status !== 'shortlisted' && h.status !== 'collapsed' && (
                      <Button size="compact" variant="secondary" pending={busy === `hyp-${h.id}`} onClick={() => void handleHypStatus(h.id, 'shortlisted')}>
                        Shortlist
                      </Button>
                    )}
                    {h.status !== 'rejected' && h.status !== 'collapsed' && (
                      <Button size="compact" variant="ghost" pending={busy === `hyp-${h.id}`} onClick={() => void handleHypStatus(h.id, 'rejected')}>
                        Reject
                      </Button>
                    )}
                    {h.status === 'shortlisted' && (
                      <Button size="compact" variant="primary" pending={busy === `collapse-${h.id}`} onClick={() => void handleCollapse(h)}>
                        Collapse with evidence
                      </Button>
                    )}
                  </div>
                </li>
              ))}
            </ul>
          )}
        </div>
      )}

      {tab === 'plans' && (
        <div className="space-y-3">
          <div className="rounded-row border border-border bg-card p-3 space-y-2">
            <div className="text-label font-semibold text-text">Pre-register experiment plan</div>
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
              <Select
                label="Linked shortlisted hypothesis (optional)"
                value={planHypId}
                onChange={(e) => setPlanHypId(e.target.value)}
                options={[
                  { value: '', label: 'Standalone plan (explicit spec)' },
                  ...shortlisted.map((h) => ({ value: h.id, label: `${h.id}: ${h.statement.slice(0, 60)}` })),
                ]}
              />
              <Select
                label="Method"
                value={planMethod}
                onChange={(e) => setPlanMethod(e.target.value)}
                options={[
                  { value: 'vqe', label: 'vqe' },
                  { value: 'vqe_repeats', label: 'vqe_repeats' },
                  { value: 'pes', label: 'pes' },
                  { value: 'excited_state', label: 'excited_state' },
                  { value: 'spin_chain', label: 'spin_chain' },
                  { value: 'qaoa', label: 'qaoa' },
                  { value: 'qec_memory_sim', label: 'qec_memory_sim' },
                  { value: 'qec_code_eval', label: 'qec_code_eval' },
                  { value: 'qec_distance', label: 'qec_distance' },
                  { value: 'qec_campaign_a', label: 'qec_campaign_a' },
                  { value: 'qec_campaign_b', label: 'qec_campaign_b' },
                  { value: 'qec_magic_state_search', label: 'qec_magic_state_search' },
                ]}
              />
              <Field label="Statement" value={planStatement} onChange={(e) => setPlanStatement(e.target.value)} placeholder="Protocol statement" />
              <Field label="Observable" value={planObservable} onChange={(e) => setPlanObservable(e.target.value)} />
              <Field label="Acceptance metric" value={planMetric} onChange={(e) => setPlanMetric(e.target.value)} />
              <Field label="Tolerance" type="number" step="any" value={planTolerance} onChange={(e) => setPlanTolerance(e.target.value)} />
              <Field label="Stop rule" value={planStopRule} onChange={(e) => setPlanStopRule(e.target.value)} />
              <Field label="Budget (USD)" type="number" step="any" value={planBudget} onChange={(e) => setPlanBudget(e.target.value)} />
              {['vqe', 'vqe_repeats', 'pes', 'excited_state'].includes(planMethod) && (
                <>
                  <Field label="Spec molecule" value={planMolecule} onChange={(e) => setPlanMolecule(e.target.value)} placeholder="H2 / LiH / H2O (optional)" />
                  <Field label="Spec bond distance (Å)" type="number" step="any" value={planBond} onChange={(e) => setPlanBond(e.target.value)} placeholder="0.7414 (optional)" />
                  <Field label="Spec shots" type="number" step="1" value={planShots} onChange={(e) => setPlanShots(e.target.value)} placeholder="4096 (optional)" />
                </>
              )}
            </div>
            <TextArea
              label="Spec overrides (JSON, optional)"
              rows={3}
              value={planSpecExtra}
              onChange={(e) => setPlanSpecExtra(e.target.value)}
              placeholder='{"code_family":"surface_d5","distance":5,"decoder":"bplsd"}'
            />
            <div className="flex flex-wrap items-center gap-2">
              <Button size="compact" variant="primary" pending={busy === 'create-plan'} onClick={() => void handleCreatePlan(false)}>
                Register plan
              </Button>
              {priorNegativeGate && (
                <Button size="compact" variant="secondary" pending={busy === 'create-plan'} onClick={() => void handleCreatePlan(true)}>
                  Acknowledge prior negative &amp; register anyway
                </Button>
              )}
            </div>
          </div>

          {plans.length === 0 ? (
            <EmptyState title="No plans registered">Register a pre-registered experiment protocol above.</EmptyState>
          ) : (
            <ul className="space-y-2">
              {plans.map((p) => (
                <li key={p.id} className="rounded-row border border-border bg-card p-3 space-y-1.5 text-label">
                  <div className="flex flex-wrap items-start justify-between gap-2">
                    <div>
                      <div className="font-medium text-text">{p.statement}</div>
                      <div className="text-caption font-code text-muted">
                        {p.id} · {p.method} · {p.observable} vs {p.acceptance_metric} (±{p.tolerance}) · ${p.budget_usd}
                      </div>
                    </div>
                    <div className="flex items-center gap-1.5">
                      <Badge tone={p.status === 'completed' ? 'success' : p.status === 'approved' ? 'info' : 'warning'}>
                        {p.status}
                      </Badge>
                      {p.risk && <Badge tone="neutral">{p.risk}</Badge>}
                    </div>
                  </div>
                  <div className="flex flex-wrap gap-1.5">
                    {p.status === 'proposed' && (
                      <>
                        <Button size="compact" variant="secondary" pending={busy === `plan-${p.id}`} onClick={() => void handlePlanStatus(p.id, 'approved')}>
                          Approve
                        </Button>
                        <Button size="compact" variant="ghost" pending={busy === `plan-${p.id}`} onClick={() => void handlePlanStatus(p.id, 'rejected')}>
                          Reject
                        </Button>
                      </>
                    )}
                    {(p.status === 'approved' || p.status === 'proposed') && (
                      <Button size="compact" variant="primary" pending={busy === `exec-${p.id}`} onClick={() => void handleExecutePlan(p.id)}>
                        Execute plan
                      </Button>
                    )}
                    {p.status === 'completed' && p.job_id && (
                      <Button
                        size="compact"
                        variant="secondary"
                        pending={busy === `draft-plan-${p.id}`}
                        onClick={() => void handleDraftManuscriptFromPlan(p)}
                      >
                        Draft manuscript from plan
                      </Button>
                    )}
                  </div>
                </li>
              ))}
            </ul>
          )}
        </div>
      )}

      {tab === 'graph' && (
        <div className="space-y-2">
          {!graph ? (
            <EmptyState title="Research graph unavailable">No research graph projection loaded for this session.</EmptyState>
          ) : (() => {
            const allNodes = (Array.isArray(graph.nodes) ? graph.nodes : []) as Array<{ id?: string; kind?: string; label?: string; status?: string; [k: string]: unknown }>;
            const allEdges = (Array.isArray(graph.edges) ? graph.edges : []) as Array<{ from?: string; to?: string; source?: string; target?: string; kind?: string; relation?: string }>;
            const kinds = Array.from(new Set(allNodes.map((n) => String(n.kind ?? 'node'))));
            const visibleNodes = graphKindFilter === 'all' ? allNodes : allNodes.filter((n) => String(n.kind ?? 'node') === graphKindFilter);
            const selectedNode = visibleNodes.find((n) => n.id === selectedGraphNodeId) ?? allNodes.find((n) => n.id === selectedGraphNodeId) ?? null;
            const connectedEdges = selectedNode
              ? allEdges.filter((e) => (e.from ?? e.source) === selectedNode.id || (e.to ?? e.target) === selectedNode.id)
              : [];
            return (
              <div className="space-y-2.5">
                <div className="flex flex-wrap items-center justify-between gap-2 text-caption font-code text-muted">
                  <span>Nodes: {allNodes.length} · Edges: {allEdges.length}</span>
                  <div className="flex flex-wrap gap-1">
                    <Button size="compact" variant={graphKindFilter === 'all' ? 'primary' : 'ghost'} onClick={() => setGraphKindFilter('all')}>
                      All ({allNodes.length})
                    </Button>
                    {kinds.map((k) => (
                      <Button key={k} size="compact" variant={graphKindFilter === k ? 'primary' : 'ghost'} onClick={() => setGraphKindFilter(k)}>
                        {k}
                      </Button>
                    ))}
                  </div>
                </div>
                {visibleNodes.length > 0 && (() => {
                  // F-13: every node/edge renders (no 36 cap) using the shared
                  // proof-DAG layout worker, with the synchronous ELK fallback.
                  const layout = workerLayout?.key === layoutKey ? workerLayout.layout : pipelineLayout;
                  if (!layout) return null;
                  const pos = new Map(Object.entries(layout.pos));
                  const width = Math.max(360, layout.width);
                  const height = Math.max(160, layout.height);
                  return (
                    <div className="space-y-1.5">
                      <div className="flex items-center gap-1">
                        <Button size="compact" variant="ghost" onClick={() => setGraphZoom((z) => Math.max(0.5, z - 0.25))}>−</Button>
                        <span className="text-caption font-code text-muted">{Math.round(graphZoom * 100)}%</span>
                        <Button size="compact" variant="ghost" onClick={() => setGraphZoom((z) => Math.min(2, z + 0.25))}>+</Button>
                      </div>
                      <div className="max-h-96 overflow-auto rounded-row border border-border bg-surface p-1" data-testid="research-graph-canvas">
                        <svg viewBox={`0 0 ${width} ${height}`} style={{ width: width * graphZoom, height: height * graphZoom }} role="img" aria-label="Research graph">
                          {allEdges.map((e, i) => {
                            const from = pos.get(String(e.from ?? e.source));
                            const to = pos.get(String(e.to ?? e.target));
                            if (!from || !to) return null;
                            return <line key={`e-${i}`} x1={from.x} y1={from.y} x2={to.x} y2={to.y} stroke="currentColor" strokeOpacity="0.35" strokeWidth="1.2" data-edge={e.relation ?? e.kind ?? 'links'} />;
                          })}
                          {visibleNodes.map((n, idx) => {
                            const nid = String(n.id ?? idx);
                            const p = pos.get(nid);
                            if (!p) return null;
                            const isSel = selectedGraphNodeId === nid;
                            return (
                              <g key={nid} onClick={() => setSelectedGraphNodeId(isSel ? null : nid)} className="cursor-pointer" data-node={nid}>
                                <rect x={p.x - 70} y={p.y - 18} width={140} height={36} rx={6} className={isSel ? 'fill-info-wash' : 'fill-card'} stroke="currentColor" strokeOpacity={isSel ? 0.9 : 0.4} />
                                <text x={p.x} y={p.y - 2} textAnchor="middle" className="fill-current text-caption font-mono">{String(n.kind ?? 'node').slice(0, 20)}</text>
                                <text x={p.x} y={p.y + 11} textAnchor="middle" className="fill-current text-caption font-mono">{String(n.label || n.id || '').slice(0, 24)}</text>
                              </g>
                            );
                          })}
                        </svg>
                      </div>
                    </div>
                  );
                })()}
                {selectedNode && (
                  <div className="rounded-row border border-info-edge bg-card p-3 space-y-1.5 text-caption">
                    <div className="flex items-center justify-between gap-2">
                      <span className="font-code font-semibold text-text">
                        {selectedNode.kind} · {selectedNode.id}
                      </span>
                      {selectedNode.status && <Badge tone="info">{selectedNode.status}</Badge>}
                    </div>
                    {selectedNode.label && <p className="text-text">{selectedNode.label}</p>}
                    {connectedEdges.length > 0 ? (
                      <ul className="space-y-0.5 font-code text-muted">
                        {connectedEdges.map((e, i) => (
                          <li key={i}>
                            {e.from ?? e.source} —[{e.relation ?? e.kind ?? 'links'}]→ {e.to ?? e.target}
                          </li>
                        ))}
                      </ul>
                    ) : (
                      <p className="text-muted">No recorded edges attached to this node yet.</p>
                    )}
                  </div>
                )}
                <details className="rounded-row border border-border bg-field p-2">
                  <summary className="cursor-pointer text-caption font-code text-muted">Raw research graph JSON</summary>
                  <pre className="mt-2 max-h-60 overflow-auto font-code text-caption text-label-secondary">
                    {JSON.stringify(graph, null, 2)}
                  </pre>
                </details>
              </div>
            );
          })()}
        </div>
      )}

      {tab === 'knowledge' && (
        <div className="space-y-3">
          <div className="flex gap-2 items-end">
            <Field
              label="Filter lab knowledge"
              value={knowledgeQuery}
              onChange={(e) => setKnowledgeQuery(e.target.value)}
              placeholder="Search negative results, claims, reports…"
              className="flex-1"
            />
            <Button size="compact" onClick={() => void loadAll()}>Search</Button>
          </div>
          <div className="rounded-row border border-border bg-card p-3 space-y-2">
            <div className="text-label font-semibold text-text">Create lab knowledge</div>
            <div className="grid grid-cols-1 sm:grid-cols-3 gap-2">
              <Select
                label="Kind"
                value={knowledgeKind}
                onChange={(e) => setKnowledgeKind(e.target.value)}
                options={[
                  { value: 'negative_result', label: 'negative_result' },
                  { value: 'claim', label: 'claim' },
                  { value: 'hypothesis', label: 'hypothesis' },
                  { value: 'report', label: 'report' },
                ]}
              />
              <Field label="Title" value={knowledgeTitle} onChange={(e) => setKnowledgeTitle(e.target.value)} />
              <Field label="Statement" value={knowledgeStatement} onChange={(e) => setKnowledgeStatement(e.target.value)} />
            </div>
            <Button size="compact" variant="primary" pending={busy === 'knowledge-create'} onClick={() => void handleCreateKnowledge()}>
              Record knowledge
            </Button>
          </div>
          {knowledge.length === 0 ? (
            <EmptyState title="No lab knowledge entries">Rejected plans, collapsed hypotheses, and signed manuscripts publish here automatically; curators can also record and retract entries above.</EmptyState>
          ) : (
            <ul className="space-y-2">
              {knowledge.map((entry) => (
                <li key={entry.id} className="rounded-row border border-border bg-card p-3 space-y-1 text-label">
                  <div className="flex items-center justify-between gap-2">
                    <span className="font-medium text-text">{entry.title || entry.id}</span>
                    <div className="flex items-center gap-1.5">
                      <Badge tone={entry.kind === 'negative_result' ? 'warning' : 'success'}>{entry.kind}</Badge>
                      <Button size="compact" variant="ghost" pending={busy === `knowledge-retract-${entry.id}`} onClick={() => void handleRetractKnowledge(entry.id)}>
                        Retract
                      </Button>
                    </div>
                  </div>
                  <p className="text-caption text-muted">{entry.statement}</p>
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
      {tab === 'qec' && (
        <QecDiscoveryStudio
          sessionId={sessionId}
          jobs={qecJobs}
          onRefresh={loadAll}
        />
      )}
    </section>
  );
}
