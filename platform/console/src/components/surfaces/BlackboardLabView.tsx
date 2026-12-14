'use client';

import React, { useCallback, useEffect, useState } from 'react';
import { Badge } from '@/components/ui/Badge';
import { Button } from '@/components/ui/Button';
import { EmptyState } from '@/components/ui/EmptyState';
import { Checkbox, Field, Select, TextArea } from '@/components/ui/Forms';
import { authWhoami, fetchAccess, hasOperatorBearer } from '@/domain/auth-state';
import {
  enqueueLabTask,
  fetchJobs,
  fetchLabBoard,
  fetchLabTasks,
  fetchLabWorkerHealth,
  fetchQecRuns,
  leaseLabTask,
  postLabBoardMessage,
  runLabCycle,
  type BlackboardEnvelopeRecord,
  type Job,
  type LabTaskRecord,
  type LabWorkerHealthRecord,
} from '@/domain/research';

const ENVELOPE_TYPES = [
  'all',
  'proposal',
  'review',
  'objection',
  'verdict',
  'digest',
  'escalation',
  'halt',
] as const;

function envelopeTone(t: string): 'success' | 'warning' | 'danger' | 'info' | 'neutral' {
  if (t === 'verdict' || t === 'digest') return 'success';
  if (t === 'objection' || t === 'halt') return 'danger';
  if (t === 'escalation' || t === 'review') return 'warning';
  if (t === 'proposal') return 'info';
  return 'neutral';
}

export function BlackboardLabView({ sessionId }: { sessionId: string | null }) {
  const [messages, setMessages] = useState<BlackboardEnvelopeRecord[]>([]);
  const [tasks, setTasks] = useState<LabTaskRecord[]>([]);
  const [settledRefs, setSettledRefs] = useState<Array<{ id: string; label: string }>>([]);
  const [workerHealth, setWorkerHealth] = useState<LabWorkerHealthRecord | null>(null);
  const [typeFilter, setTypeFilter] = useState<string>('all');
  const [loading, setLoading] = useState(false);
  const [busy, setBusy] = useState(false);
  const [statusMsg, setStatusMsg] = useState<string | null>(null);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);
  const [cycleReport, setCycleReport] = useState<Record<string, unknown> | null>(null);
  const [authBlocked, setAuthBlocked] = useState(false);
  const [needsSession, setNeedsSession] = useState(false);

  // Post envelope composer
  const [envDomain, setEnvDomain] = useState<'qec' | 'chemistry' | 'optimization' | 'math' | 'general'>('general');
  const [envType, setEnvType] = useState<'proposal' | 'review' | 'objection' | 'verdict' | 'digest' | 'escalation' | 'halt'>('proposal');
  const [envAuthor, setEnvAuthor] = useState('proposer-a');
  const [envRole, setEnvRole] = useState('proposer');
  const [envTargetId, setEnvTargetId] = useState('');
  const [envReason, setEnvReason] = useState('');
  const [envArtifacts, setEnvArtifacts] = useState('');
  const [envBlinded, setEnvBlinded] = useState(true);
  const [envBodyJson, setEnvBodyJson] = useState('{"hypothesis":"Compare baseline protocol against candidate under matched resources","domain":"general"}');

  // Enqueue task form (executor-backed types + editable payload template)
  const TASK_PAYLOAD_TEMPLATES: Record<string, string> = {
    qec_schedule_rank: JSON.stringify({ source: 'console', zero_qpu: true }, null, 2),
    review_followup: JSON.stringify({
      critique: {
        action_kind: 'revise_claim',
        instruction: 'Verify reported Wilson CI against settled M1 qec_runs evidence',
        target_section: 'results',
      },
      source: 'console',
      zero_qpu: true,
    }, null, 2),
  };
  const [taskType, setTaskType] = useState<'qec_schedule_rank' | 'review_followup'>('qec_schedule_rank');
  const [taskPayloadJson, setTaskPayloadJson] = useState(TASK_PAYLOAD_TEMPLATES.qec_schedule_rank);
  const [cycleDomain, setCycleDomain] = useState<'qec' | 'chemistry'>('qec');
  const [taskPriority, setTaskPriority] = useState('10');

  const campaignId = sessionId || '';

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const access = await fetchAccess().catch(() => null);
      if (access?.mode === 'multi_lab' && !hasOperatorBearer()) {
        const me = await authWhoami().catch(() => null);
        if (!me?.authenticated) {
          setAuthBlocked(true);
          setMessages([]);
          setTasks([]);
          return;
        }
      }
      setAuthBlocked(false);
      if (!sessionId && !hasOperatorBearer()) {
        setNeedsSession(true);
        setMessages([]);
        setTasks([]);
        return;
      }
      setNeedsSession(false);
      const [m, t, qRuns, sessJobs] = await Promise.all([
        fetchLabBoard({
          session_id: sessionId || undefined,
          type: typeFilter === 'all' ? undefined : typeFilter,
          limit: 100,
        }),
        fetchLabTasks({
          session_id: sessionId || undefined,
          campaign_id: campaignId || undefined,
          limit: 50,
        }),
        sessionId ? fetchQecRuns({ session_id: sessionId, limit: 20 }).catch(() => []) : Promise.resolve([]),
        sessionId ? fetchJobs(sessionId).catch(() => [] as Job[]) : Promise.resolve([] as Job[]),
      ]);
      setMessages(m);
      setTasks(t);
      setSettledRefs([
        ...qRuns.map((r) => ({ id: r.run_id, label: `QEC ${r.code_family || 'css'} [[${r.n},${r.k},${r.d_proved || '?'}]] · ${r.run_id.slice(0, 12)}` })),
        ...sessJobs.filter((j) => j.status === 'completed').map((j) => ({ id: j.id, label: `${j.job_type} · ${j.id.slice(0, 12)}` })),
      ]);
      if (hasOperatorBearer()) {
        void fetchLabWorkerHealth().then((wh) => { if (wh) setWorkerHealth(wh); });
      }
    } finally {
      setLoading(false);
    }
  }, [campaignId, sessionId, typeFilter]);

  useEffect(() => {
    const timer = setTimeout(() => { void load(); }, 0);
    return () => clearTimeout(timer);
  }, [load]);

  const handlePostEnvelope = async () => {
    setBusy(true);
    setErrorMsg(null);
    try {
      let bodyObj: Record<string, unknown> = {};
      if (envBodyJson.trim()) {
        try {
          const parsed = JSON.parse(envBodyJson);
          if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
            bodyObj = parsed as Record<string, unknown>;
          } else {
            throw new Error('Envelope body must be a JSON object.');
          }
        } catch (err) {
          setErrorMsg(err instanceof Error ? err.message : 'Invalid JSON body.');
          return;
        }
      }
      const artifactIds = envArtifacts.split(/[,\s]+/).map((s) => s.trim()).filter(Boolean);
      const bodyWithDomain = { domain: envDomain, ...bodyObj };
      const res = await postLabBoardMessage({
        session_id: sessionId || undefined,
        campaign_id: campaignId,
        type: envType,
        author: envAuthor.trim() || 'proposer-a',
        author_role: envRole.trim() || 'proposer',
        target_id: envTargetId.trim() || undefined,
        reason: envReason.trim() || undefined,
        evidence_artifact_ids: artifactIds,
        blinded_first_pass: envType === 'review' ? envBlinded : undefined,
        body: bodyWithDomain,
      });
      if (!res.ok) {
        setErrorMsg(res.error);
      } else {
        setStatusMsg(`Posted ${res.message.type} envelope ${res.message.message_id.slice(0, 12)} (trace ${res.message.trace_id?.slice(0, 10) ?? 'auto'}).`);
        setEnvReason('');
        await load();
      }
    } finally {
      setBusy(false);
    }
  };

  const handleRunCycle = async () => {
    if (!sessionId) {
      setErrorMsg('Select a campaign session first to run a blinded coordinator cycle.');
      return;
    }
    setBusy(true);
    setErrorMsg(null);
    try {
      if (cycleDomain === 'chemistry') {
        const ts = Date.now().toString(36);
        const res = await runLabCycle({
          session_id: sessionId,
          campaign_id: campaignId,
          max_runs: 1,
          proposals: [{
            proposal_id: `prop-chem-${ts}`,
            proposer: 'proposer-schedule',
            domain: 'chemistry',
            spec: { molecule: 'H2', bond_distance: 0.735, shots: 512, layers: 1 },
          }],
        });
        if (!res.ok) setErrorMsg(res.error);
        else {
          setCycleReport(res.report);
          setStatusMsg('Chemistry proposal ran through the same blinded coordinator cycle.');
          await load();
        }
        return;
      }
      const settled = await fetchQecRuns({ session_id: sessionId, limit: 6 });
      const ts = Date.now().toString(36);
      const fromRuns = settled
        .filter((r) => Boolean(r.code_canonical_hash) && r.n > 0 && r.k > 0 && r.scientific_outcome !== 'degenerate_k0')
        .slice(0, 2)
        .map((r, i) => ({
          proposal_id: `prop-${ts}-${i + 1}`,
          proposer: i === 0 ? 'proposer-schedule' : 'proposer-algebraic',
          code_canonical_hash: r.code_canonical_hash,
          code_family: r.code_family || 'css',
          schedule_id: i === 0 ? `interleaved_depth8_${ts}` : `serial_verify_${ts}`,
          noise_model: r.noise_model || 'si1000',
          decoder: r.decoder && r.decoder !== 'exact_milp' ? r.decoder : 'bplsd',
          p_physical: r.p_physical > 0 ? r.p_physical : 0.003,
          rounds: r.rounds > 0 ? r.rounds : 2,
          basis: r.basis || 'z',
          n: r.n,
          k: r.k,
          d_proved: r.d_proved ?? 0,
        }));
      if (fromRuns.length < 2) {
        setErrorMsg(
          `Need at least 2 recorded QEC runs with canonical hashes in this campaign (found ${fromRuns.length}). Run QEC Discovery Studio first — synthetic fallback proposals are disabled.`,
        );
        return;
      }
      const res = await runLabCycle({
        session_id: sessionId,
        campaign_id: campaignId,
        max_runs: 2,
        proposals: fromRuns,
      });
      if (!res.ok) {
        setErrorMsg(res.error);
      } else {
        setCycleReport(res.report);
        setStatusMsg('Blinded 2-proposer + 1-reviewer + 1-scribe coordinator cycle completed.');
        await load();
      }
    } finally {
      setBusy(false);
    }
  };

  const handleEnqueueTask = async () => {
    setBusy(true);
    setErrorMsg(null);
    try {
      let payloadObj: Record<string, unknown> = { source: 'console', zero_qpu: true };
      if (taskPayloadJson.trim()) {
        try {
          const parsed = JSON.parse(taskPayloadJson);
          if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
            setErrorMsg('Task payload must be a JSON object.');
            return;
          }
          payloadObj = parsed as Record<string, unknown>;
        } catch (err) {
          setErrorMsg(`Invalid task payload JSON: ${err instanceof Error ? err.message : String(err)}`);
          return;
        }
      }
      const res = await enqueueLabTask({
        campaign_id: campaignId,
        session_id: sessionId || undefined,
        task_type: taskType,
        priority: Number(taskPriority) || 10,
        payload: payloadObj,
      });
      if (!res.ok) {
        setErrorMsg(res.error);
      } else {
        setStatusMsg(`Enqueued leased task ${res.task.task_id.slice(0, 12)} (${taskType}).`);
        await load();
      }
    } finally {
      setBusy(false);
    }
  };

  const [approvingMsgId, setApprovingMsgId] = useState<string | null>(null);
  const [approvalEvidenceInput, setApprovalEvidenceInput] = useState('');

  const handleApproveProposal = async (msg: BlackboardEnvelopeRecord, explicitEvidence?: string) => {
    const fromMsg = Array.isArray(msg.evidence_artifact_ids)
      ? msg.evidence_artifact_ids.map((s) => s.trim()).filter(Boolean)
      : [];
    const fromComposer = envArtifacts.split(/[,\s]+/).map((s) => s.trim()).filter(Boolean);
    const fromExplicit = (explicitEvidence ?? '').split(/[,\s]+/).map((s) => s.trim()).filter(Boolean);
    const mergedEvidence = Array.from(new Set([...fromExplicit, ...fromMsg, ...fromComposer]));
    if (mergedEvidence.length === 0) {
      // Server enforces grounded verdicts (non-empty evidence_artifact_ids):
      // open an inline evidence input pre-filled with the latest settled QEC run if available.
      setApprovingMsgId(msg.message_id);
      setErrorMsg(null);
      if (sessionId) {
        const runs = await fetchQecRuns({ session_id: sessionId, limit: 1 }).catch(() => []);
        if (runs[0]?.run_id) {
          setApprovalEvidenceInput(runs[0].run_id);
          return;
        }
      }
      setApprovalEvidenceInput('');
      return;
    }
    setBusy(true);
    setErrorMsg(null);
    try {
      const res = await postLabBoardMessage({
        session_id: sessionId || undefined,
        campaign_id: campaignId,
        type: 'verdict',
        author: envAuthor.trim() || 'lab-reviewer',
        author_role: 'reviewer',
        target_id: msg.message_id,
        reason: `Approved proposal ${msg.message_id.slice(0, 10)} grounded by ${mergedEvidence.join(', ')}.`,
        evidence_artifact_ids: mergedEvidence,
        body: { decision: 'approved', target_message_id: msg.message_id },
      });
      if (!res.ok) setErrorMsg(res.error);
      else {
        setApprovingMsgId(null);
        setApprovalEvidenceInput('');
        setStatusMsg(`Recorded grounded approval verdict for proposal ${msg.message_id.slice(0, 10)}.`);
        await load();
      }
    } finally {
      setBusy(false);
    }
  };

  const handleTaskAction = async (
    action: 'lease' | 'heartbeat' | 'complete',
    task?: LabTaskRecord,
  ) => {
    setBusy(true);
    setErrorMsg(null);
    try {
      const res = await leaseLabTask({
        session_id: sessionId || undefined,
        action,
        owner: task?.lease_owner || 'console-operator',
        task_id: task?.task_id,
        ...(action === 'lease' && task?.task_type ? { task_types: [task.task_type] } : {}),
        ...(action === 'complete' ? { status: 'completed', result: { completed_via: 'console' } } : {}),
      });
      if (!res.ok) {
        setErrorMsg(res.error || `task ${action} failed`);
      } else {
        setStatusMsg(`Task ${action} succeeded${res.task ? ` (${res.task.task_id.slice(0, 12)})` : ''}.`);
        await load();
      }
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="space-y-4" data-testid="blackboard-lab-view">
      {/* Header & Blinded Cycle Action */}
      <div className="rounded-row border border-border bg-card p-3 flex flex-wrap items-center justify-between gap-2">
        <div>
          <div className="text-label font-semibold text-text">Typed Lab Blackboard &amp; Blinded Coordinator (M4)</div>
          <p className="text-caption text-muted">
            Schema-validated envelopes (`proposal`, blinded `review`, grounded `objection`, `verdict`, `digest`, `escalation`, `halt`), W3C trace IDs, and leased task queue.
          </p>
        </div>
        <div className="flex flex-wrap gap-1.5">
          <Select
            label="Cycle proposal domain"
            hideLabel
            value={cycleDomain}
            onChange={(e) => setCycleDomain(e.target.value as 'qec' | 'chemistry')}
            options={[{ value: 'qec', label: 'QEC proposals' }, { value: 'chemistry', label: 'Chemistry (VQE) proposal' }]}
          />
          <Button size="compact" variant="primary" pending={busy} disabled={!sessionId} onClick={() => void handleRunCycle()}>
            Run Blinded Coordinator Cycle
          </Button>
          <Button size="compact" variant="ghost" onClick={() => void load()} disabled={loading}>
            {loading ? 'Loading…' : 'Refresh'}
          </Button>
        </div>
      </div>

      {needsSession && (
        <div role="status" className="rounded-row border border-warning-edge bg-warning-wash px-3 py-2 text-caption text-warning-ink">
          Select or create a campaign to read the lab blackboard and task queue. Unscoped reads are refused in multi-lab mode.
        </div>
      )}
      {authBlocked && (
        <div role="status" data-testid="board-auth-notice" className="rounded-row border border-warning-edge bg-warning-wash px-3 py-2 text-caption text-warning-ink">
          Sign in to a Lab (Operations → Laboratories) to inspect the blackboard and task queue in this multi-lab deployment.
        </div>
      )}
      {statusMsg && <p role="status" className="text-caption font-code text-info-ink">{statusMsg}</p>}
      {errorMsg && <p role="alert" className="text-caption font-code text-danger-ink">{errorMsg}</p>}

      {/* Scribe Digest & Background Worker Health (K-07) */}
      <div className="grid grid-cols-1 md:grid-cols-2 gap-3">
        <div className="rounded-row border border-border bg-card p-3 space-y-1.5" data-testid="lab-scribe-digest">
          <div className="flex items-center justify-between gap-2">
            <span className="text-label font-semibold text-text">Scribe Digest</span>
            <Badge tone={messages.some((m) => m.type === 'digest') ? 'info' : 'neutral'}>
              {messages.filter((m) => m.type === 'digest').length} digest(s)
            </Badge>
          </div>
          {(() => {
            const latestDigest = messages.find((m) => m.type === 'digest');
            if (!latestDigest) {
              return (
                <p className="text-caption text-muted">
                  No scribe digest posted yet. Run a blinded coordinator cycle or post a `digest` envelope to synthesize campaign state.
                </p>
              );
            }
            return (
              <div className="text-caption space-y-1">
                <div className="font-code text-muted">{latestDigest.author} · {latestDigest.message_id.slice(0, 12)}</div>
                {latestDigest.reason && <div className="text-text">{latestDigest.reason}</div>}
                {latestDigest.body && Object.keys(latestDigest.body).length > 0 && (
                  <pre className="max-h-24 overflow-auto rounded-chip bg-field border border-border p-1.5 font-code text-muted">
                    {JSON.stringify(latestDigest.body, null, 2)}
                  </pre>
                )}
              </div>
            );
          })()}
        </div>

        <div className="rounded-row border border-border bg-card p-3 space-y-1.5" data-testid="lab-worker-health">
          <div className="flex items-center justify-between gap-2">
            <span className="text-label font-semibold text-text">Background Worker Health</span>
            {(() => {
              const supported = new Set(workerHealth?.registered_types ?? ['review_followup', 'qec_schedule_rank']);
              const unsupported = workerHealth?.unsupported_queued ?? tasks.filter((t) => t.status === 'queued' && !supported.has(t.task_type)).length;
              return (
                <Badge tone={unsupported > 0 ? 'danger' : 'success'}>
                  {unsupported > 0 ? `${unsupported} unsupported queued` : 'executors healthy'}
                </Badge>
              );
            })()}
          </div>
          <div className="text-caption font-code text-muted space-y-0.5">
            <div>executors: {(workerHealth?.registered_types ?? ['review_followup', 'qec_schedule_rank']).join(', ')}</div>
            <div>
              queue: {tasks.filter((t) => t.status === 'queued').length} queued · {tasks.filter((t) => t.status === 'leased').length} leased · {tasks.filter((t) => t.status === 'completed').length} completed · {tasks.filter((t) => t.status === 'failed').length} failed
            </div>
            {workerHealth && typeof workerHealth.oldest_queued_age_s === 'number' && workerHealth.oldest_queued_age_s > 0 && (
              <div>oldest queued age: {Math.round(workerHealth.oldest_queued_age_s)}s</div>
            )}
          </div>
        </div>
      </div>

      {cycleReport && (
        <div className="rounded-row border border-info-edge bg-info-wash p-3 space-y-1 text-caption font-code" data-testid="lab-cycle-report">
          <div className="font-semibold text-info-ink">Latest Coordinator Cycle Digest</div>
          <pre className="text-caption text-text overflow-x-auto">{JSON.stringify(cycleReport, null, 2)}</pre>
        </div>
      )}

      {/* Post Typed Envelope Form */}
      <div className="rounded-row border border-border bg-card p-3 space-y-2.5">
        <div className="text-label font-semibold text-text">Post Typed Blackboard Envelope</div>
        <div className="grid grid-cols-1 md:grid-cols-3 gap-2 text-caption">
          <Select
            label="Research Domain"
            value={envDomain}
            onChange={(e) => setEnvDomain(e.target.value as typeof envDomain)}
            options={[
              { value: 'general', label: 'general (domain-agnostic)' },
              { value: 'qec', label: 'qec (fault tolerance)' },
              { value: 'chemistry', label: 'chemistry (VQE / electronic structure)' },
              { value: 'optimization', label: 'optimization (QAOA / Ising)' },
              { value: 'math', label: 'math (Lean 4 formal proofs)' },
            ]}
          />
          <Select
            label="Envelope Type"
            value={envType}
            onChange={(e) => setEnvType(e.target.value as typeof envType)}
            options={[
              { value: 'proposal', label: 'proposal' },
              { value: 'review', label: 'review (blinded first-pass)' },
              { value: 'objection', label: 'objection (requires evidence_artifact_ids)' },
              { value: 'verdict', label: 'verdict' },
              { value: 'digest', label: 'digest' },
              { value: 'escalation', label: 'escalation' },
              { value: 'halt', label: 'halt' },
            ]}
          />
          <div className="grid grid-cols-2 gap-1.5">
            <Field label="Author" value={envAuthor} onChange={(e) => setEnvAuthor(e.target.value)} />
            <Field label="Role" value={envRole} onChange={(e) => setEnvRole(e.target.value)} />
          </div>
          <div className="space-y-1">
            <Field
              label={envType === 'objection' ? 'Target Message ID (required)' : 'Target Message ID (optional)'}
              placeholder="bb_…"
              value={envTargetId}
              onChange={(e) => setEnvTargetId(e.target.value)}
            />
            {messages.length > 0 && (
              <Select
                label="Pick target message"
                hideLabel
                value={envTargetId}
                onChange={(e) => setEnvTargetId(e.target.value)}
                options={[
                  { value: '', label: `Pick existing message (${messages.length})…` },
                  ...messages.slice(0, 20).map((m) => ({
                    value: m.message_id,
                    label: `${m.type} · ${m.message_id.slice(0, 14)} · ${m.author}`,
                  })),
                ]}
              />
            )}
          </div>
          <Field label="Reason / Grounding Note" placeholder="Required for objection / escalation / halt" value={envReason} onChange={(e) => setEnvReason(e.target.value)} />
          <Field label="Evidence Artifact IDs" placeholder="Required for objection (comma-separated)" value={envArtifacts} onChange={(e) => setEnvArtifacts(e.target.value)} />
          {envType === 'review' && (
            <div className="pt-4">
              <Checkbox label="Blinded first-pass review (author stripped)" checked={envBlinded} onChange={(e) => setEnvBlinded(e.target.checked)} />
            </div>
          )}
          <TextArea label="Body (JSON)" className="md:col-span-3" rows={2} value={envBodyJson} onChange={(e) => setEnvBodyJson(e.target.value)} />
        </div>
        <Button size="compact" variant="primary" pending={busy} onClick={() => void handlePostEnvelope()}>
          Post Envelope
        </Button>
      </div>

      {/* Type Filter Tabs + Envelope Stream */}
      <div className="rounded-row border border-border bg-card p-3 space-y-2.5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="text-label font-semibold text-text">Blackboard Stream ({messages.length})</div>
          <div role="tablist" aria-label="Filter blackboard by envelope type" className="flex flex-wrap gap-1">
            {ENVELOPE_TYPES.map((t) => (
              <Button
                key={t}
                role="tab"
                aria-selected={typeFilter === t}
                size="compact"
                variant={typeFilter === t ? 'primary' : 'ghost'}
                onClick={() => setTypeFilter(t)}
              >
                {t}
              </Button>
            ))}
          </div>
        </div>

        {messages.length === 0 ? (
          <EmptyState title="No blackboard envelopes yet">
            Run a blinded coordinator cycle or post a typed envelope above to populate the shared laboratory stream.
          </EmptyState>
        ) : (
          <div className="space-y-2 max-h-96 overflow-y-auto">
            {messages.map((m) => (
              <div key={m.message_id} className="rounded-row border border-border bg-surface p-3 space-y-1.5">
                <div className="flex flex-wrap items-center justify-between gap-2 text-caption">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <Badge tone={envelopeTone(m.type)}>{m.type.toUpperCase()}</Badge>
                    <span className="font-semibold text-text">{m.author}</span>
                    {m.author_role && <span className="text-muted">({m.author_role})</span>}
                    {m.blinded_first_pass && <Badge tone="info">BLINDED PASS</Badge>}
                  </div>
                  <div className="flex items-center gap-2 font-code text-muted">
                    {m.type === 'proposal' && (
                      <Button size="compact" variant="secondary" disabled={busy} onClick={() => void handleApproveProposal(m)}>
                        Approve proposal
                      </Button>
                    )}
                    {m.trace_id && <span title={`W3C trace_id: ${m.trace_id}`}>trace {m.trace_id.slice(0, 10)}</span>}
                    <span>{m.message_id.slice(0, 10)}</span>
                  </div>
                </div>
                {m.reason && <div className="text-caption text-text">Reason: {m.reason}</div>}
                {Array.isArray(m.evidence_artifact_ids) && m.evidence_artifact_ids.length > 0 && (
                  <div className="text-caption font-code text-muted">
                    grounded artifacts: {m.evidence_artifact_ids.join(', ')}
                  </div>
                )}
                {m.body && Object.keys(m.body).length > 0 && (
                  <pre className="rounded-chip bg-field border border-border p-2 text-caption font-code text-muted overflow-x-auto">
                    {JSON.stringify(m.body, null, 2)}
                  </pre>
                )}
                {approvingMsgId === m.message_id && (
                  <div className="flex flex-wrap items-center gap-1.5 pt-2 border-t border-border text-caption">
                    {settledRefs.length > 0 && (
                      <Select
                        label="Pick settled run"
                        hideLabel
                        value=""
                        onChange={(e) => { if (e.target.value) setApprovalEvidenceInput(e.target.value); }}
                        options={[
                          { value: '', label: `Pick settled run (${settledRefs.length})…` },
                          ...settledRefs.map((r) => ({ value: r.id, label: r.label })),
                        ]}
                        className="w-52"
                      />
                    )}
                    <Field
                      label="Grounding evidence artifact / run ID"
                      hideLabel
                      placeholder="Enter grounding run_id or artifact_id (required for verdict)"
                      value={approvalEvidenceInput}
                      onChange={(e) => setApprovalEvidenceInput(e.target.value)}
                      className="flex-1 min-w-[220px]"
                    />
                    <Button
                      size="compact"
                      variant="primary"
                      disabled={busy || !approvalEvidenceInput.trim()}
                      onClick={() => void handleApproveProposal(m, approvalEvidenceInput)}
                    >
                      Confirm Verdict
                    </Button>
                    <Button size="compact" variant="ghost" onClick={() => setApprovingMsgId(null)}>
                      Cancel
                    </Button>
                  </div>
                )}
              </div>
            ))}
          </div>
        )}
      </div>

      {/* Leased Task Queue & Worker Health */}
      <div className="rounded-row border border-border bg-card p-3 space-y-2.5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <div className="flex flex-wrap items-center gap-2">
              <span className="text-label font-semibold text-text">Leased Lab Task Queue ({tasks.length})</span>
              <Badge tone={tasks.some((t) => t.status === 'failed') ? 'warning' : 'success'}>
                {tasks.filter((t) => t.status === 'queued').length} queued · {tasks.filter((t) => t.status === 'completed').length} done · {tasks.filter((t) => t.status === 'failed').length} failed
              </Badge>
            </div>
            <p className="text-caption text-muted">SQLite transactional worker leases with registered executors (qec_schedule_rank, review_followup), heartbeat expiry, and automatic retry.</p>
          </div>
          <div className="flex flex-wrap items-end gap-1.5 text-caption">
            <Select
              label="Task type"
              hideLabel
              value={taskType}
              onChange={(e) => {
                const next = e.target.value as 'qec_schedule_rank' | 'review_followup';
                setTaskType(next);
                setTaskPayloadJson(TASK_PAYLOAD_TEMPLATES[next] ?? '{"source":"console","zero_qpu":true}');
              }}
              options={[
                { value: 'qec_schedule_rank', label: 'qec_schedule_rank' },
                { value: 'review_followup', label: 'review_followup' },
              ]}
              className="w-44"
            />
            <Field label="Task priority" hideLabel value={taskPriority} onChange={(e) => setTaskPriority(e.target.value)} className="w-16" />
            <Button size="compact" variant="secondary" pending={busy} onClick={() => void handleEnqueueTask()}>
              Enqueue Task
            </Button>
          </div>
        </div>
        <TextArea
          label="Task Payload (JSON)"
          rows={3}
          value={taskPayloadJson}
          onChange={(e) => setTaskPayloadJson(e.target.value)}
        />

        {tasks.length === 0 ? (
          <EmptyState title="No queued lab tasks">
            Enqueue a task above or run a coordinator cycle to inspect leased worker execution.
          </EmptyState>
        ) : (
          <div
            tabIndex={0}
            role="region"
            aria-labelledby="lab-tasks-table-caption"
            className="overflow-auto max-w-full max-h-60 rounded-row border border-border bg-surface"
          >
            <table className="w-full border-separate border-spacing-0 text-left text-caption font-code">
              <caption id="lab-tasks-table-caption" className="sr-only">
                Leased Laboratory Task Queue
              </caption>
              <thead className="sticky top-0 z-10 bg-surface text-muted">
                <tr>
                  <th className="px-3 py-2 border-b border-border font-semibold">Task ID / Type</th>
                  <th className="px-3 py-2 border-b border-border font-semibold">Status</th>
                  <th className="px-3 py-2 border-b border-border font-semibold">Lease Owner</th>
                  <th className="px-3 py-2 border-b border-border font-semibold">Attempts</th>
                  <th className="px-3 py-2 border-b border-border font-semibold">Priority</th>
                  <th className="px-3 py-2 border-b border-border font-semibold">Lease Controls</th>
                </tr>
              </thead>
              <tbody>
                {tasks.map((t) => (
                  <tr key={t.task_id} className="hover:bg-fill-hover text-text">
                    <th scope="row" className="px-3 py-2 border-b border-border font-medium whitespace-nowrap">
                      <div>{t.task_type}</div>
                      <div className="text-muted">{t.task_id.slice(0, 12)}</div>
                      <details className="mt-1">
                        <summary className="cursor-pointer text-caption text-accent-ink">payload / result</summary>
                        <pre className="mt-1 max-h-40 overflow-auto rounded-chip bg-fill p-1 text-caption text-label-secondary">
{JSON.stringify({ payload: t.payload, result: t.result, lease_owner: t.lease_owner, status: t.status }, null, 2)}
                        </pre>
                      </details>
                    </th>
                    <td className="px-3 py-2 border-b border-border whitespace-nowrap">
                      <Badge tone={t.status === 'completed' ? 'success' : t.status === 'leased' ? 'info' : 'neutral'}>
                        {t.status}
                      </Badge>
                    </td>
                    <td className="px-3 py-2 border-b border-border whitespace-nowrap text-muted">
                      {t.lease_owner || 'unassigned'}
                    </td>
                    <td className="px-3 py-2 border-b border-border whitespace-nowrap">
                      {t.attempt_count} / {t.max_attempts}
                    </td>
                    <td className="px-3 py-2 border-b border-border whitespace-nowrap">{t.priority}</td>
                    <td className="px-3 py-2 border-b border-border whitespace-nowrap">
                      <details className="inline-block">
                        <summary className="cursor-pointer text-caption font-mono text-muted hover:text-text">
                          Worker controls
                        </summary>
                        <div className="mt-1 flex items-center gap-1">
                          {t.status === 'queued' && (
                            <Button size="compact" variant="secondary" disabled={busy} onClick={() => void handleTaskAction('lease', t)}>
                              Lease
                            </Button>
                          )}
                          {t.status === 'leased' && (
                            <>
                              <Button size="compact" variant="ghost" disabled={busy} onClick={() => void handleTaskAction('heartbeat', t)}>
                                Heartbeat
                              </Button>
                              <Button size="compact" variant="primary" disabled={busy} onClick={() => void handleTaskAction('complete', t)}>
                                Complete
                              </Button>
                            </>
                          )}
                        </div>
                      </details>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>
    </div>
  );
}
