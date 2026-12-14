'use client';

import { useCallback, useEffect, useRef, useState } from 'react';
import { Badge } from '@/components/ui/Badge';
import { Button } from '@/components/ui/Button';
import { Field, Select, TextArea } from '@/components/ui/Forms';
import { DiscoveryObservatory } from '@/components/data/DiscoveryObservatory';
import { fetchAutonomyPolicy, fetchCapabilities, updateAutonomyPolicy } from '@/domain/oversight';
import { verifyMissionReportLocally } from '@/lib/mandates';
import {
  cloneMission,
  fetchMissionReport,
  fetchMissions,
  missionAction,
  missionEventsUrl,
  saveMission,
  type Mission,
  type MissionReportBundle,
} from '@/lib/missions';

function missionTone(status: string): 'success' | 'warning' | 'danger' | 'info' | 'neutral' {
  const s = status.toLowerCase();
  if (s === 'completed' || s === 'succeeded') return 'success';
  if (s === 'paused' || s === 'waiting_approval' || s === 'blocked') return 'warning';
  if (s === 'failed' || s === 'aborted') return 'danger';
  if (s === 'running') return 'info';
  return 'neutral';
}

export function MissionControlPanel({ sessionId }: { sessionId: string }) {
  const [missions, setMissions] = useState<Mission[]>([]);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [busy, setBusy] = useState(false);
  const [expandedId, setExpandedId] = useState<string | null>(null);
  const [newObjective, setNewObjective] = useState('');
  const [newDomain, setNewDomain] = useState<'qec' | 'experiment' | 'paper' | 'math' | 'advantage' | 'ml'>('qec');
  const [newNovelty, setNewNovelty] = useState<'reproduction' | 'incremental_optimization' | 'frontier_hypothesis' | 'formal_proof'>('reproduction');
  const [stepDrafts, setStepDrafts] = useState<Record<string, Record<string, string>>>({});
  const [report, setReport] = useState<{ missionId: string; bundle: MissionReportBundle } | null>(null);
  const [reportBusy, setReportBusy] = useState(false);
  const [runSteps, setRunSteps] = useState('3');
  const [runBudget, setRunBudget] = useState('');
  const [reportError, setReportError] = useState('');
  const [pinnedSignerPubkey, setPinnedSignerPubkey] = useState<string>('');
  const [executeMode, setExecuteMode] = useState<'suggest' | 'approve' | 'act' | 'notify'>('approve');
  const [autonomyBusy, setAutonomyBusy] = useState(false);
  const [approvalNeededMissionId, setApprovalNeededMissionId] = useState<string | null>(null);
  const [inspectedRunId, setInspectedRunId] = useState<string | null>(null);
  const viewedAtRef = useRef<number>(0);
  const missionsRef = useRef<Mission[]>([]);
  const visibleMissions = sessionId ? missions : [];
  const expandedStatus = visibleMissions.find((m) => m.mission_id === expandedId)?.status;
  const objectiveTooLong = newObjective.trim().length > 500;
  const objectiveWarning = (() => {
    const text = newObjective.trim();
    if (!text) return '';
    let depth = 0;
    for (const ch of text) {
      if (ch === '(') depth += 1;
      else if (ch === ')') {
        depth -= 1;
        if (depth < 0) return 'Warning: unbalanced parentheses (closing ) without an opening (). The raw objective is kept for audit.';
      }
    }
    return depth !== 0 ? 'Warning: unbalanced parentheses (an opening ( is never closed). The raw objective is kept for audit.' : '';
  })();

  useEffect(() => {
    if (!sessionId) return;
    let active = true;
    fetchAutonomyPolicy(sessionId)
      .then((res) => {
        const mode = res?.policy?.stages?.execute;
        if (active && (mode === 'suggest' || mode === 'approve' || mode === 'act' || mode === 'notify')) {
          setExecuteMode(mode);
        }
      })
      .catch(() => {});
    return () => {
      active = false;
    };
  }, [sessionId]);

  const handleSetExecuteMode = useCallback(async (nextMode: 'suggest' | 'approve' | 'act' | 'notify') => {
    if (!sessionId) return;
    setAutonomyBusy(true);
    setError('');
    setNotice('');
    const res = await updateAutonomyPolicy(sessionId, {
      stages: { execute: nextMode },
      agentic_enabled: true,
    });
    if (!res.ok) {
      setError(res.error);
    } else {
      setExecuteMode(nextMode);
      setNotice(`Session execute autonomy updated to "${nextMode}".`);
    }
    setAutonomyBusy(false);
  }, [sessionId]);

  const load = useCallback(async () => {
    if (!sessionId) return;
    try {
      const body = await fetchMissions(sessionId);
      setMissions(body);
      setError('');
    } catch (e) {
      setError(e instanceof Error ? e.message : 'mission read failed');
    }
  }, [sessionId]);

  useEffect(() => {
    if (!sessionId) return;
    viewedAtRef.current = Date.now();
    const timer = setTimeout(() => { void load(); }, 0);
    return () => clearTimeout(timer);
  }, [load, sessionId]);

  useEffect(() => {
    let active = true;
    void fetchCapabilities().then((caps) => {
      if (active && caps?.signer_pubkey_hex) {
        setPinnedSignerPubkey(caps.signer_pubkey_hex);
      }
    }).catch(() => {});
    return () => { active = false; };
  }, []);

  useEffect(() => {
    missionsRef.current = missions;
  }, [missions]);

  // P1.5: tail the mission's ledger events while it is active. The endpoint
  // streams a backlog and then new rows; Last-Event-ID/reconnect is handled by
  // EventSource, and a short debounce coalesces bursts into one list refresh.
  useEffect(() => {
    if (!sessionId || !expandedId) return;
    if (!expandedStatus || !['running', 'paused', 'waiting_approval', 'blocked'].includes(expandedStatus)) return;
    let source: EventSource | null = null;
    let timer: ReturnType<typeof setTimeout> | null = null;
    try {
      source = new EventSource(missionEventsUrl(sessionId, expandedId), { withCredentials: true });
    } catch {
      return;
    }
    const scheduleRefresh = () => {
      if (timer) return;
      timer = setTimeout(() => {
        timer = null;
        void load();
      }, 400);
    };
    // P1.2: kubonad emits named SSE events (`event: mission_step_recorded`, etc.);
    // EventSource.onmessage only catches unnamed `message` events, so bind all
    // lifecycle event names explicitly in addition to onmessage.
    const namedEvents = [
      'mission_saved',
      'mission_started',
      'mission_paused',
      'mission_resumed',
      'mission_aborted',
      'mission_approved',
      'mission_checkpoint_saved',
      'mission_step_recorded',
      'mission_cloned',
      'mission_waiting_approval',
      'mission_completed',
      'mission_failed',
    ];
    source.onmessage = scheduleRefresh;
    for (const evName of namedEvents) {
      source.addEventListener(evName, scheduleRefresh);
    }
    return () => {
      for (const evName of namedEvents) {
        source?.removeEventListener(evName, scheduleRefresh);
      }
      source?.close();
      if (timer) clearTimeout(timer);
    };
  }, [expandedId, expandedStatus, load, sessionId]);

  const handleCreateMission = async () => {
    if (!sessionId || !newObjective.trim()) return;
    setBusy(true);
    setError('');
    setNotice('');
    const missionId = `mis_${Date.now().toString(36)}`;
    const res = await saveMission(sessionId, {
      mission_id: missionId,
      session_id: sessionId,
      objective: newObjective.trim(),
      domain: newDomain,
      novelty_class: newNovelty,
      status: 'draft',
      budget_committed_usd: 0,
      measured_spend_usd: null,
      spend_basis: 'unstarted',
      steps: [],
    });
    if (!res.ok) {
      setError(res.error);
    } else {
      setNewObjective('');
      setNotice(`Saved mission draft ${res.mission_id} (${newDomain} · ${newNovelty}).`);
      await load();
    }
    setBusy(false);
  };

  const handleClone = async (m: Mission) => {
    if (!sessionId) return;
    setBusy(true);
    setError('');
    setNotice('');
    const checkpoints = [...(m.checkpoints ?? [])].sort((a, b) => b.step_index - a.step_index);
    const res = await cloneMission(
      sessionId,
      m.mission_id,
      checkpoints[0] ? { fromCheckpoint: checkpoints[0].checkpoint_id } : undefined,
    );
    if (!res.ok) {
      setError(res.error);
    } else {
      setNotice(
        `Cloned ${m.mission_id} → ${res.mission_id} (draft${checkpoints[0] ? `, resumes after ${checkpoints[0].checkpoint_id}` : ''}).`,
      );
      setExpandedId(res.mission_id);
      await load();
    }
    setBusy(false);
  };

  const openReport = async (m: Mission) => {
    if (!sessionId) return;
    setReportBusy(true);
    setReportError('');
    const res = await fetchMissionReport(sessionId, m.mission_id);
    if (!res.ok) setReportError(res.error);
    else setReport({ missionId: m.mission_id, bundle: res.data });
    setReportBusy(false);
  };

  const downloadReport = (bundle: MissionReportBundle) => {
    const blob = new Blob([JSON.stringify(bundle, null, 2)], { type: 'application/json' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = `${bundle.mission_id}-report.json`;
    document.body.appendChild(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(url), 10_000);
  };

  const draftFor = (m: Mission): Record<string, string> => {
    if (stepDrafts[m.mission_id]) return stepDrafts[m.mission_id];
    const spec = (m as unknown as { spec?: Record<string, unknown> }).spec;
    if (m.domain === 'qec') {
      return {
        kind: String(spec?.kind ?? 'qec_memory_sim'),
        family: String(spec?.family ?? 'rotated_surface'),
        distance: String(spec?.distance ?? '3'),
        rounds: String(spec?.rounds ?? '2'),
        shots: String(spec?.shots ?? '500'),
        physical_error_rate: String(spec?.physical_error_rate ?? '0.003'),
      };
    }
    if (m.domain === 'experiment') {
      return {
        kind: String(spec?.kind ?? 'vqe'),
        molecule: String(spec?.molecule ?? 'H2'),
        bond_distance: String(spec?.bond_distance ?? '0.735'),
        shots: String(spec?.shots ?? '2048'),
        layers: String(spec?.layers ?? '2'),
        max_iterations: String(spec?.max_iterations ?? '40'),
        n_sites: String(spec?.n_sites ?? '4'),
      };
    }
    if (m.domain === 'math') {
      return {
        statement: String(spec?.statement ?? ''),
        goal: String(spec?.goal ?? ''),
        theorem_name: String(spec?.theorem_name ?? ''),
        lean_source: String(spec?.lean_source ?? ''),
      };
    }
    if (m.domain === 'advantage') {
      return {
        hardware_job_id: String(spec?.hardware_job_id ?? ''),
        classical_job_id: String(spec?.classical_job_id ?? ''),
      };
    }
    if (m.domain === 'ml') {
      return {
        ml_domain: String(spec?.domain ?? ''),
        train_samples: spec?.train_samples ? JSON.stringify(spec.train_samples, null, 2) : '',
        eval_samples: spec?.eval_samples ? JSON.stringify(spec.eval_samples, null, 2) : '',
      };
    }
    if (m.domain === 'paper') {
      return { stage: String(spec?.stage ?? 'triage'), manuscript_id: String(spec?.manuscript_id ?? '') };
    }
    return { payloadJson: spec ? JSON.stringify(spec, null, 2) : '{}' };
  };

  const setDraftField = (m: Mission, key: string, value: string) => {
    setStepDrafts((prev) => ({
      ...prev,
      [m.mission_id]: { ...draftFor(m), ...(prev[m.mission_id] ?? {}), [key]: value },
    }));
  };

  const stepPayload = (m: Mission): Record<string, unknown> => {
    const draft = draftFor(m);
    if (m.domain === 'experiment') {
      const kind = draft.kind || 'vqe';
      if (kind === 'qaoa') {
        return {
          kind: 'qaoa',
          layers: Number(draft.layers || 2),
          shots: Number(draft.shots || 2048),
          max_iterations: Number(draft.max_iterations || 40),
        };
      }
      if (kind === 'spin_chain') {
        return {
          kind: 'spin_chain',
          model: 'tfim',
          n_sites: Number(draft.n_sites || 4),
          layers: Number(draft.layers || 2),
          shots: Number(draft.shots || 2048),
        };
      }
      if (kind === 'pes') {
        return {
          kind: 'pes',
          molecule: draft.molecule || 'H2',
          r_min: 0.5,
          r_max: 2.0,
          steps: 5,
          shots: Number(draft.shots || 2048),
          layers: Number(draft.layers || 2),
        };
      }
      return {
        kind: 'vqe',
        molecule: draft.molecule || 'H2',
        bond_distance: Number(draft.bond_distance),
        shots: Number(draft.shots),
        layers: Number(draft.layers),
        max_iterations: Number(draft.max_iterations),
      };
    }
    if (m.domain === 'qec') {
      const fam = draft.family || 'rotated_surface';
      const out: Record<string, unknown> = {
        kind: draft.kind || 'qec_memory_sim',
        family: fam === 'bb_72' ? 'bb' : fam,
        distance: Number(draft.distance),
        rounds: Number(draft.rounds),
        shots: Number(draft.shots),
        physical_error_rate: Number(draft.physical_error_rate),
      };
      if (fam === 'bb_72') {
        out.ell = 6;
        out.m = 6;
        out.a_terms = [[3, 0], [0, 1], [0, 2]];
        out.b_terms = [[0, 3], [1, 0], [2, 0]];
        out.code_name = 'bravyi2024_bb_72_12_6';
        out.decoder = 'bplsd';
      } else if (fam === 'weight5_bb') {
        out.code_name = 'weight5_bb';
        out.decoder = 'bplsd';
      }
      return out;
    }
    if (m.domain === 'math') {
      const out: Record<string, unknown> = { statement: draft.statement || 'Prove the mission objective' };
      if (draft.goal) out.goal = draft.goal;
      if (draft.theorem_name) out.theorem_name = draft.theorem_name;
      if (draft.lean_source) out.lean_source = draft.lean_source;
      return out;
    }
    if (m.domain === 'advantage') {
      return { hardware_job_id: draft.hardware_job_id, classical_job_id: draft.classical_job_id };
    }
    if (m.domain === 'ml') {
      const parse = (raw: string, field: string) => {
        if (!raw.trim()) return undefined;
        const val = JSON.parse(raw) as unknown;
        if (!Array.isArray(val)) throw new Error(`${field} must be a JSON array`);
        return val;
      };
      const out: Record<string, unknown> = {};
      if (draft.ml_domain) out.domain = draft.ml_domain;
      const train = parse(draft.train_samples ?? '', 'train_samples');
      const evalS = parse(draft.eval_samples ?? '', 'eval_samples');
      if (train) out.train_samples = train;
      if (evalS) out.eval_samples = evalS;
      return out;
    }
    if (m.domain === 'paper') {
      const out: Record<string, unknown> = { stage: draft.stage || 'triage' };
      if (draft.manuscript_id) out.manuscript_id = draft.manuscript_id;
      return out;
    }
    const parsed = JSON.parse(draft.payloadJson || '{}') as unknown;
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
      throw new Error('Step payload must be a JSON object');
    }
    return parsed as Record<string, unknown>;
  };

  const handleStep = async (m: Mission) => {
    let payload: Record<string, unknown>;
    try {
      payload = stepPayload(m);
    } catch (e) {
      setError(e instanceof Error ? e.message : 'invalid step payload');
      return;
    }
    await handleServerAction(m, 'step', { action: m.domain, payload });
  };

  const handleBoundedRun = async (m: Mission, maxSteps = Number(runSteps) || 3) => {
    let payload: Record<string, unknown>;
    try {
      payload = stepPayload(m);
    } catch (e) {
      setError(e instanceof Error ? e.message : 'invalid step payload');
      return;
    }
    if (runBudget.trim()) payload.budget_usd = Number(runBudget);
    await handleServerAction(m, 'run', { action: m.domain, payload, max_steps: maxSteps });
  };

  const handleServerAction = useCallback(async (
    m: Mission,
    action: 'start' | 'pause' | 'resume' | 'stop' | 'complete' | 'run' | 'approve' | 'step' | 'checkpoint' | 'clone' | 'retry',
    body?: Record<string, unknown>,
  ) => {
    if (!sessionId) return;
    setBusy(true);
    setError('');
    setNotice('');
    const elapsedMs = viewedAtRef.current > 0 ? Math.max(0, Date.now() - viewedAtRef.current) : 6000;
    const payload = action === 'approve'
      ? {
          ...body,
          human_minutes: Math.max(0.1, Number((elapsedMs / 60000).toFixed(2))),
        }
      : body;
    const res = await missionAction(sessionId, m.mission_id, action, payload);
    if (!res.ok) {
      setError(res.error);
      if (action === 'step' && /autonomy|approve|explicit approval/i.test(res.error)) {
        setApprovalNeededMissionId(m.mission_id);
      }
    } else {
      viewedAtRef.current = Date.now();
      if (action === 'approve' || action === 'step') {
        setApprovalNeededMissionId(null);
      }
      setNotice(`Mission ${m.mission_id}: ${action} applied.`);
      await load();
    }
    setBusy(false);
  }, [load, sessionId]);

  return (
    <section aria-labelledby="mission-control-title" className="space-y-4 pb-24">
      <header className="flex flex-wrap items-start justify-between gap-2">
        <div>
          <h2 id="mission-control-title" className="text-title font-semibold text-text">Mission Control</h2>
          <p className="text-body text-muted">
            Server-owned autonomous research missions with SQLite lease control, ESTRA workspace checkpoints,
            Fold/Unfold step cards, Blame-Before-Repair routing, measured oversight time, and Ed25519-signed reports.
          </p>
        </div>
        {sessionId && (
          <div className="flex flex-wrap items-center gap-2">
            <Select
              label="Execute autonomy"
              value={executeMode}
              disabled={autonomyBusy}
              onChange={(e) => void handleSetExecuteMode(e.target.value as 'suggest' | 'approve' | 'act' | 'notify')}
              options={[
                { value: 'approve', label: 'approve (explicit)' },
                { value: 'act', label: 'act (local $0 auto)' },
                { value: 'notify', label: 'notify' },
                { value: 'suggest', label: 'suggest (manual)' },
              ]}
            />
            <Button size="compact" variant="secondary" onClick={() => void load()} disabled={busy}>
              Refresh
            </Button>
          </div>
        )}
      </header>

      {error && (
        <div role="alert" className="rounded-row border border-danger-edge bg-danger-wash p-3 space-y-2 text-body text-danger-ink">
          <p>Mission state unavailable: {error}</p>
          {sessionId && /autonomy|approve|explicit approval/i.test(error) && (
            <div className="flex flex-wrap items-center gap-2">
              {(() => {
                const targetM = visibleMissions.find(
                  (m) => m.mission_id === approvalNeededMissionId || (m.status === 'running' && (m.oversight?.approvals_granted ?? 0) === 0),
                );
                if (!targetM) return null;
                return (
                  <Button
                    size="compact"
                    variant="primary"
                    pending={busy}
                    onClick={() => void handleServerAction(targetM, 'approve')}
                  >
                    Approve mission {targetM.mission_id} for execution
                  </Button>
                );
              })()}
              <span className="text-caption text-muted">
                Grants explicit lab-session approval under session autonomy (no operator bearer required).
              </span>
            </div>
          )}
        </div>
      )}
      {notice && <p role="status" className="text-caption font-code text-info-ink">{notice}</p>}

      {sessionId && (
        <div className="rounded-row border border-border bg-card p-3 space-y-2">
          <div className="text-label font-semibold text-text">Register Autonomous Mission</div>
          <div className="grid grid-cols-1 sm:grid-cols-5 gap-2 items-end">
            <div className="sm:col-span-2">
              <Field
                label="Objective"
                placeholder="e.g. Benchmark Weight-5 BB [[18,4,3]] under SI1000 p=0.003"
                value={newObjective}
                maxLength={500}
                error={objectiveTooLong ? 'Objectives are capped at 500 characters.' : undefined}
                onChange={(e) => setNewObjective(e.target.value)}
              />
              {objectiveWarning && (
                <p role="status" className="text-caption text-warning-ink">{objectiveWarning}</p>
              )}
            </div>
            <Select
              label="Domain"
              value={newDomain}
              onChange={(e) => setNewDomain(e.target.value as typeof newDomain)}
              options={[
                { value: 'qec', label: 'qec' },
                { value: 'experiment', label: 'experiment' },
                { value: 'paper', label: 'paper' },
                { value: 'math', label: 'math' },
                { value: 'advantage', label: 'advantage' },
                { value: 'ml', label: 'ml' },
              ]}
            />
            <Select
              label="Novelty class"
              value={newNovelty}
              onChange={(e) => setNewNovelty(e.target.value as typeof newNovelty)}
              options={[
                { value: 'reproduction', label: 'reproduction' },
                { value: 'incremental_optimization', label: 'incremental_optimization' },
                { value: 'frontier_hypothesis', label: 'frontier_hypothesis' },
                { value: 'formal_proof', label: 'formal_proof' },
              ]}
            />
            <Button
              size="compact"
              variant="primary"
              pending={busy}
              disabled={!newObjective.trim() || objectiveTooLong}
              onClick={() => void handleCreateMission()}
            >
              Save Mission Draft
            </Button>
          </div>
        </div>
      )}

      <div className="space-y-2" data-testid="mission-list">
        {!sessionId && (
          <p className="text-body text-muted">Select a campaign to view its missions.</p>
        )}
        {visibleMissions.map((m) => {
          const isOpen = expandedId === m.mission_id;
          const steps = Array.isArray(m.steps) ? m.steps : [];
          const checkpoints = Array.isArray(m.checkpoints) ? m.checkpoints : [];
          const draft = draftFor(m);
          return (
            <article key={m.mission_id} className="rounded-row border border-border bg-surface p-3 space-y-2">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex flex-wrap items-center gap-1.5">
                  <span className="font-mono text-label text-text">{m.mission_id}</span>
                  <Badge tone="neutral">{m.domain}</Badge>
                  {m.novelty_class && <Badge tone="neutral">{m.novelty_class}</Badge>}
                  <Badge tone={missionTone(m.status)}>{m.status}</Badge>
                  {m.risk_level && m.risk_level !== 'low' && <Badge tone="warning">risk: {m.risk_level}</Badge>}
                  {(() => {
                    const sigCheck = verifyMissionReportLocally(
                      m.report as Record<string, unknown> | undefined,
                      pinnedSignerPubkey || undefined,
                    );
                    if (sigCheck.status === 'verified') {
                      return (
                        <span title={`Ed25519 signer ${sigCheck.pubkeyHex.slice(0, 12)}… · SHA-256 ${sigCheck.sha256.slice(0, 12)}…`}>
                          <Badge tone={sigCheck.keyPinned ? 'success' : 'info'}>
                            {sigCheck.keyPinned
                              ? `Ed25519 verified · ${sigCheck.sha256.slice(0, 10)}`
                              : `Signed (browser-checked · ${sigCheck.pubkeyHex.slice(0, 8)})`}
                          </Badge>
                        </span>
                      );
                    }
                    if (sigCheck.status === 'invalid') {
                      return (
                        <span title={sigCheck.reason}>
                          <Badge tone="danger">signature invalid</Badge>
                        </span>
                      );
                    }
                    if (m.report?.verification_status === 'unverified_empty') {
                      return <Badge tone="warning">unverified (0 measured steps)</Badge>;
                    }
                    return <Badge tone="neutral">unsigned report</Badge>;
                  })()}
                  {(() => {
                    const basis = m.report?.evidence_basis ?? m.evidence_basis;
                    if (!basis || basis === 'none') return null;
                    const tone = basis === 'ledger_jobs' ? 'success' : basis === 'mixed' ? 'warning' : 'neutral';
                    const label = basis === 'ledger_jobs'
                      ? 'evidence: ledger jobs'
                      : basis === 'in_process'
                        ? 'evidence: in-process'
                        : 'evidence: mixed';
                    return <Badge tone={tone}>{label}</Badge>;
                  })()}
                </div>
                <div className="flex flex-wrap items-center gap-1.5">
                  {m.status === 'draft' && (
                    <Button size="compact" variant="primary" disabled={busy} onClick={() => void handleServerAction(m, 'start')}>
                      Start
                    </Button>
                  )}
                  {(m.status === 'paused' || m.status === 'blocked') && (
                    <Button
                      size="compact"
                      variant="primary"
                      disabled={busy}
                      onClick={() => void handleServerAction(m, 'resume', checkpoints[0] ? { checkpoint_id: checkpoints[0].checkpoint_id } : undefined)}
                    >
                      Resume
                    </Button>
                  )}
                  {(m.status === 'waiting_approval' || (m.status === 'running' && (m.oversight?.approvals_granted ?? 0) === 0)) && (
                    <Button size="compact" variant="primary" disabled={busy} onClick={() => void handleServerAction(m, 'approve')}>
                      Approve
                    </Button>
                  )}
                  {m.status === 'running' && (
                    <>
                      <Button size="compact" variant="secondary" disabled={busy} onClick={() => void handleStep(m)}>
                        Run Step
                      </Button>
                      <Button size="compact" variant="secondary" disabled={busy} onClick={() => void handleBoundedRun(m)}>
                        Run {Number(draft.max_steps) > 0 ? Number(draft.max_steps) : 3} Steps
                      </Button>
                      <Button size="compact" variant="ghost" disabled={busy} onClick={() => void handleServerAction(m, 'checkpoint', { branch_label: `cp-${steps.length + 1}` })}>
                        Checkpoint
                      </Button>
                      <Button size="compact" variant="ghost" disabled={busy} onClick={() => void handleServerAction(m, 'pause')}>
                        Pause
                      </Button>
                    </>
                  )}
                  {['running', 'paused', 'blocked'].includes(m.status) && steps.some((st) => st.status === 'completed') && (
                    <Button size="compact" variant="primary" disabled={busy} onClick={() => void handleServerAction(m, 'complete')}>
                      Complete
                    </Button>
                  )}
                  {m.status !== 'aborted' && m.status !== 'completed' && (
                    <Button size="compact" variant="ghost" disabled={busy} onClick={() => void handleServerAction(m, 'stop')}>
                      Stop
                    </Button>
                  )}
                  {['aborted', 'failed', 'completed'].includes(m.status) && (
                    <Button size="compact" variant="secondary" disabled={busy} onClick={() => void handleClone(m)}>
                      {m.status === 'completed' ? 'Clone mission' : 'Retry as new mission'}
                    </Button>
                  )}
                  <Button size="compact" variant="ghost" pending={reportBusy} onClick={() => void openReport(m)}>
                    Report
                  </Button>
                  <Button
                    size="compact"
                    variant="secondary"
                    aria-expanded={isOpen}
                    onClick={() => setExpandedId(isOpen ? null : m.mission_id)}
                  >
                    {isOpen ? 'Hide timeline' : `Timeline (${steps.length})`}
                  </Button>
                </div>
              </div>

              <p className="text-body text-text">{m.objective}</p>

              <div className="flex flex-wrap gap-3 text-caption font-code text-muted">
                <span>steps {steps.length}</span>
                <span>checkpoints {checkpoints.length}</span>
                <span title={typeof m.measured_spend_usd === 'number' ? 'Settled spend recorded by the ledger' : 'No settled spend has been recorded for this mission yet'}>
                  measured spend {typeof m.measured_spend_usd === 'number' ? `$${m.measured_spend_usd.toFixed(2)}` : 'not measured'}
                </span>
                <span title={typeof m.budget_committed_usd === 'number' ? 'Spend ceiling committed by the mission plan' : 'No plan has committed a ceiling yet'}>
                  committed {typeof m.budget_committed_usd === 'number' ? `$${m.budget_committed_usd.toFixed(2)}` : 'not committed'}
                </span>
                {m.spend_basis && <span>basis {m.spend_basis}</span>}
                {m.oversight && (
                  <span title="Approvals are counted from the ledger; human minutes are estimated from console time until a measured source exists">
                    approvals {m.oversight.approvals_granted ?? 0}/{m.oversight.approvals_required ?? 0}
                    {typeof m.oversight.human_minutes === 'number' ? ` · ${m.oversight.human_minutes.toFixed(2)} min (estimated)` : ''}
                  </span>
                )}
              </div>

              {m.blocker && <p className="text-caption text-danger">{m.blocker}</p>}

              {isOpen && (
                <div className="rounded-control border border-border bg-page p-2.5 space-y-2 text-caption">
                  <DiscoveryObservatory
                    missionId={m.mission_id}
                    domain={m.domain}
                    completedSteps={steps.filter((st) => st.status === 'completed').length}
                    completedStepKinds={steps.filter((st) => st.status === 'completed').map((st) => st.kind ?? '').filter((kind) => kind.trim() !== '')}
                    measuredSpendUsd={Number(m.measured_spend_usd ?? m.spent_usd ?? 0)}
                    evidenceBasis={m.report?.evidence_basis ?? m.evidence_basis}
                    evidenceRunIds={steps
                      .map((st) => st.job_id)
                      .filter((jid): jid is string => typeof jid === 'string' && jid.trim().length > 0)}
                    onInspectRun={(rid) => setInspectedRunId((prev) => (prev === rid ? null : rid))}
                  />
                  {inspectedRunId && steps.some((st) => st.job_id === inspectedRunId) && (() => {
                    const st = steps.find((item) => item.job_id === inspectedRunId);
                    if (!st) return null;
                    return (
                      <div className="rounded-control border border-info-edge bg-surface p-2 space-y-1">
                        <div className="flex items-center justify-between gap-2">
                          <span className="font-mono text-caption font-semibold text-text">
                            Ledger run {inspectedRunId} · {st.status}
                          </span>
                          <Button size="compact" variant="ghost" onClick={() => setInspectedRunId(null)}>
                            Close
                          </Button>
                        </div>
                        {st.summary && <p className="text-caption text-muted">{st.summary}</p>}
                        {st.evidence && (
                          <pre className="max-h-40 overflow-auto rounded border border-border bg-page p-1.5 font-mono text-caption text-text whitespace-pre-wrap">
                            {JSON.stringify(st.evidence, null, 2)}
                          </pre>
                        )}
                      </div>
                    );
                  })()}
                  {m.status === 'running' && (
                    <div className="rounded-control border border-border bg-surface p-2 space-y-1.5">
                      <div className="font-semibold text-text">Next step inputs ({m.domain})</div>
                      {m.domain === 'experiment' && (
                        <div className="grid grid-cols-2 sm:grid-cols-4 gap-2 items-end">
                          <Select
                            label="Experiment kind"
                            value={draft.kind ?? 'vqe'}
                            onChange={(e) => setDraftField(m, 'kind', e.target.value)}
                            options={[
                              { value: 'vqe', label: 'VQE Ground State' },
                              { value: 'pes', label: 'PES Bond Scan' },
                              { value: 'qaoa', label: 'QAOA MaxCut' },
                              { value: 'spin_chain', label: 'Spin Chain (TFIM)' },
                            ]}
                          />
                          {(draft.kind ?? 'vqe') !== 'qaoa' && (draft.kind ?? 'vqe') !== 'spin_chain' && (
                            <Select
                              label="Molecule"
                              value={draft.molecule ?? 'H2'}
                              onChange={(e) => setDraftField(m, 'molecule', e.target.value)}
                              options={[
                                { value: 'H2', label: 'H2' },
                                { value: 'LiH', label: 'LiH' },
                                { value: 'BeH2', label: 'BeH2' },
                                { value: 'H2O', label: 'H2O' },
                              ]}
                            />
                          )}
                          {(draft.kind ?? 'vqe') === 'vqe' && (
                            <Field label="Bond (Å)" type="number" step="0.001" value={draft.bond_distance ?? ''} onChange={(e) => setDraftField(m, 'bond_distance', e.target.value)} />
                          )}
                          {(draft.kind ?? 'vqe') === 'spin_chain' && (
                            <Field label="Sites (N)" type="number" min={2} max={10} value={draft.n_sites ?? '4'} onChange={(e) => setDraftField(m, 'n_sites', e.target.value)} />
                          )}
                          <Field label="Shots" type="number" min={128} max={8192} value={draft.shots ?? ''} onChange={(e) => setDraftField(m, 'shots', e.target.value)} />
                          <Field label="Layers" type="number" min={1} max={4} value={draft.layers ?? ''} onChange={(e) => setDraftField(m, 'layers', e.target.value)} />
                          <Field label="Max iterations" type="number" min={1} max={120} value={draft.max_iterations ?? ''} onChange={(e) => setDraftField(m, 'max_iterations', e.target.value)} />
                          <p className="text-caption text-muted sm:col-span-3">Runs as a real local-simulator job; the step records its job_id and $0.00 settlement.</p>
                        </div>
                      )}
                      {m.domain === 'qec' && (
                        <div className="grid grid-cols-2 sm:grid-cols-3 gap-2 items-end">
                          <Select
                            label="QEC operation"
                            value={draft.kind ?? 'qec_memory_sim'}
                            onChange={(e) => setDraftField(m, 'kind', e.target.value)}
                            options={[
                              { value: 'qec_memory_sim', label: 'Memory Sim (Stim)' },
                              { value: 'qec_code_eval', label: 'Code Distance Proof' },
                            ]}
                          />
                          <Select
                            label="Code family"
                            value={draft.family ?? 'rotated_surface'}
                            onChange={(e) => setDraftField(m, 'family', e.target.value)}
                            options={[
                              { value: 'rotated_surface', label: 'Rotated Surface' },
                              { value: 'bb_72', label: 'Bravyi BB [[72,12,6]]' },
                              { value: 'weight5_bb', label: 'Weight-5 BB [[18,4,3]]' },
                              { value: 'color_666', label: 'Color 6.6.6 / Steane' },
                            ]}
                          />
                          <Field label="Distance" type="number" min={3} max={15} step={2} value={draft.distance ?? ''} onChange={(e) => setDraftField(m, 'distance', e.target.value)} />
                          <Field label="Rounds" type="number" min={1} max={10} value={draft.rounds ?? ''} onChange={(e) => setDraftField(m, 'rounds', e.target.value)} />
                          <Field label="Shots" type="number" min={128} max={4096} value={draft.shots ?? ''} onChange={(e) => setDraftField(m, 'shots', e.target.value)} />
                          <Field label="Physical error" type="number" step="0.001" value={draft.physical_error_rate ?? ''} onChange={(e) => setDraftField(m, 'physical_error_rate', e.target.value)} />
                          <p className="text-caption text-muted sm:col-span-3">Runs as a real local QEC job on the ledger (Stim / HiGHS MILP, $0.00).</p>
                        </div>
                      )}
                      {m.domain === 'math' && (
                        <div className="space-y-2">
                          <TextArea label="Statement / goal" rows={2} value={draft.statement ?? ''} onChange={(e) => setDraftField(m, 'statement', e.target.value)} />
                          <div className="grid grid-cols-2 gap-2">
                            <Field label="Theorem name" value={draft.theorem_name ?? ''} onChange={(e) => setDraftField(m, 'theorem_name', e.target.value)} />
                            <Field label="Goal (optional)" value={draft.goal ?? ''} onChange={(e) => setDraftField(m, 'goal', e.target.value)} />
                          </div>
                          <TextArea label="Lean source (optional)" rows={3} value={draft.lean_source ?? ''} onChange={(e) => setDraftField(m, 'lean_source', e.target.value)} />
                        </div>
                      )}
                      {m.domain === 'advantage' && (
                        <div className="grid grid-cols-2 gap-2">
                          <Field label="Hardware job id" value={draft.hardware_job_id ?? ''} onChange={(e) => setDraftField(m, 'hardware_job_id', e.target.value)} />
                          <Field label="Classical job id" value={draft.classical_job_id ?? ''} onChange={(e) => setDraftField(m, 'classical_job_id', e.target.value)} />
                        </div>
                      )}
                      {m.domain === 'ml' && (
                        <div className="space-y-2">
                          <Field label="ML domain" value={draft.ml_domain ?? ''} onChange={(e) => setDraftField(m, 'ml_domain', e.target.value)} />
                          <TextArea label="Training samples (JSON array)" rows={3} value={draft.train_samples ?? ''} onChange={(e) => setDraftField(m, 'train_samples', e.target.value)} />
                          <TextArea label="Eval samples (JSON array)" rows={2} value={draft.eval_samples ?? ''} onChange={(e) => setDraftField(m, 'eval_samples', e.target.value)} />
                        </div>
                      )}
                      {m.domain === 'paper' && (() => {
                        const stages = ['triage','literature','hypothesize','preregister','execute','verify','compose','review','revise','signoff','deposit'];
                        const completedCount = steps.filter((st) => st.status === 'completed').length;
                        const inferredStage = stages[Math.min(completedCount, stages.length - 1)] ?? 'triage';
                        const activeStage = draft.stage && draft.stage !== 'triage' ? draft.stage : inferredStage;
                        return (
                          <div className="grid grid-cols-2 gap-2">
                            <Select
                              label="Publication stage"
                              value={activeStage}
                              onChange={(e) => setDraftField(m, 'stage', e.target.value)}
                              options={stages.map((v) => ({ value: v, label: v }))}
                            />
                            <Field label="Manuscript id (optional)" value={draft.manuscript_id ?? ''} onChange={(e) => setDraftField(m, 'manuscript_id', e.target.value)} />
                          </div>
                        );
                      })()}
                      {!['experiment', 'qec', 'math', 'advantage', 'ml', 'paper'].includes(m.domain) && (
                        <TextArea
                          label="Payload (JSON)"
                          rows={3}
                          value={draft.payloadJson ?? '{}'}
                          onChange={(e) => setDraftField(m, 'payloadJson', e.target.value)}
                          hint="Domain adapter input; the step is labelled evidence:in-process for math/advantage/ml."
                        />
                      )}
                    </div>
                  )}
                  <div className="font-semibold text-text">Step Timeline, Folded Cards &amp; Blame-Before-Repair</div>
                  {steps.length === 0 ? (
                    <p className="text-muted">No steps executed yet for this mission.</p>
                  ) : (
                    <ol className="space-y-1.5">
                      {steps.map((step, idx) => {
                        const ev = (step.evidence ?? {}) as Record<string, unknown>;
                        const seedVal = ev.seed != null ? String(ev.seed) : null;
                        const expKey = typeof ev.experiment_key === 'string' && ev.experiment_key ? ev.experiment_key : null;
                        const adaptNote = typeof ev.adaptation_note === 'string' && ev.adaptation_note ? ev.adaptation_note : null;
                        const mlStage = typeof ev.stage === 'string' && ev.stage ? ev.stage : null;
                        const brier = typeof ev.brier_score === 'number' ? ev.brier_score : null;
                        const ece = typeof ev.ece === 'number' ? ev.ece : null;
                        const sampleCount = typeof ev.sample_count === 'number' ? ev.sample_count : (typeof ev.n_samples === 'number' ? ev.n_samples : null);
                        return (
                          <li key={step.step_id ?? idx} className="space-y-1 border-b border-border pb-1.5 last:border-0">
                            <div className="flex flex-wrap items-center justify-between gap-2">
                              <span className="font-code text-text">
                                #{step.index ?? idx + 1} · {mlStage ? `${step.kind || 'step'} (${mlStage})` : (step.kind || 'step')} {step.summary ? `— ${step.summary}` : ''}
                              </span>
                              <div className="flex flex-wrap items-center gap-1">
                                {seedVal && <Badge tone="neutral">seed {seedVal}</Badge>}
                                {expKey && <Badge tone="neutral">key {expKey.slice(0, 10)}</Badge>}
                                {sampleCount != null && <Badge tone="info">n={sampleCount}</Badge>}
                                {brier != null && <Badge tone="info">Brier {Math.round(brier * 10000) / 10000}</Badge>}
                                {ece != null && <Badge tone="info">ECE {Math.round(ece * 10000) / 10000}</Badge>}
                                {step.job_id && <Badge tone="info">job {step.job_id.slice(0, 14)}</Badge>}
                                {step.blame?.layer && (
                                  <Badge tone={step.blame.layer === 'execution_fault' ? 'warning' : 'danger'}>
                                    blame: {step.blame.layer} → {step.blame.action}
                                  </Badge>
                                )}
                                <Badge tone={missionTone(step.status || 'neutral')}>{step.status || 'recorded'}</Badge>
                              </div>
                            </div>
                            {adaptNote && <div className="text-info-ink font-code text-caption">Adaptation: {adaptNote}</div>}
                            {step.reason && <div className="text-warning-ink font-code">{step.reason}</div>}
                          </li>
                        );
                      })}
                    </ol>
                  )}
                  {checkpoints.length > 0 && (
                    <div className="pt-1 border-t border-border space-y-1">
                      <div className="font-semibold text-text">ESTRA Checkpoints ({checkpoints.length})</div>
                      <div className="flex flex-wrap gap-1.5 font-code text-muted">
                        {checkpoints.slice(0, 6).map((cp) => {
                          const isTerminal = m.status === 'completed' || m.status === 'failed' || m.status === 'aborted';
                          return (
                            <span key={cp.checkpoint_id} className="inline-flex items-center gap-1.5 px-2 py-0.5 rounded-chip border border-border bg-surface">
                              <span>{cp.branch_label}@{cp.step_index} ({cp.checkpoint_id.slice(0, 14)})</span>
                              {(m.status === 'failed' || m.status === 'aborted') && (
                                <Button
                                  size="compact"
                                  variant="secondary"
                                  disabled={busy}
                                  onClick={() => void handleServerAction(m, 'retry', { from_checkpoint: cp.checkpoint_id })}
                                  className="px-1.5 py-0.5 text-caption bg-info-wash text-info-ink border-info-edge hover:opacity-90"
                                >
                                  Retry from cp
                                </Button>
                              )}
                              <Button
                                size="compact"
                                variant="secondary"
                                disabled={busy || !isTerminal}
                                title={isTerminal ? `Fork a fresh mission branch from ${cp.checkpoint_id}` : `Active mission (${m.status}): complete or abort before forking from a checkpoint`}
                                onClick={() => void handleServerAction(m, 'clone', { from_checkpoint: cp.checkpoint_id })}
                                className="px-1.5 py-0.5 text-caption"
                              >
                                Fork from cp
                              </Button>
                              {(m.status === 'paused' || m.status === 'blocked') && (
                                <Button
                                  size="compact"
                                  variant="secondary"
                                  disabled={busy}
                                  onClick={() => void handleServerAction(m, 'resume', { checkpoint_id: cp.checkpoint_id })}
                                  className="px-1.5 py-0.5 text-caption bg-success-wash text-success-ink border-success-edge hover:opacity-90"
                                >
                                  Resume
                                </Button>
                              )}
                            </span>
                          );
                        })}
                      </div>
                    </div>
                  )}
                  {m.report?.report_sha256 && (
                    <div className="font-code text-muted break-all">
                      report_sha256: {m.report.report_sha256}
                      {m.report.success ? ` · outcome: ${m.report.success}` : ''}
                    </div>
                  )}
                </div>
              )}
            </article>
          );
        })}
        {sessionId && !error && visibleMissions.length === 0 && (
          <p className="text-body text-muted">No missions for this campaign.</p>
        )}
      </div>

      <div className="flex flex-wrap items-end gap-2 rounded-card border border-border bg-surface p-2">
        <Field label="Run up to (steps)" type="number" min={1} max={20} value={runSteps} onChange={(e) => setRunSteps(e.target.value)} className="w-32" />
        <Field label="Step budget USD (optional)" type="number" min={0} step="0.01" value={runBudget} onChange={(e) => setRunBudget(e.target.value)} className="w-40" />
        <p className="text-caption text-muted">Bounded run executes steps until the mission is blocked, fails, or the step budget is spent. The server enforces the committed ceiling.</p>
      </div>
      {reportError && <p role="alert" className="text-body text-danger">Report unavailable: {reportError}</p>}
      {report && (
        <section aria-label="Mission report" className="rounded-card border border-border bg-card p-3 space-y-2">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap items-center gap-1.5">
              <h2 className="text-subtitle font-semibold text-text">Mission report · {report.missionId}</h2>
              {typeof report.bundle.report?.evidence_basis === 'string' && (
                <Badge tone={report.bundle.report.evidence_basis === 'ledger_jobs' ? 'success' : report.bundle.report.evidence_basis === 'mixed' ? 'warning' : 'neutral'}>
                  evidence: {String(report.bundle.report.evidence_basis).replaceAll('_', ' ')}
                </Badge>
              )}
              {report.bundle.report?.signed === true ? (
                <Badge tone="success">Ed25519 signed</Badge>
              ) : (
                <Badge tone="warning">unsigned / unverified</Badge>
              )}
              {typeof report.bundle.report?.verification_status === 'string' && (
                <Badge tone="neutral">{String(report.bundle.report.verification_status)}</Badge>
              )}
            </div>
            <div className="flex flex-wrap gap-1.5">
              <Button size="compact" variant="secondary" onClick={() => downloadReport(report.bundle)}>
                Download report.json
              </Button>
              <Button size="compact" variant="ghost" onClick={() => setReport(null)}>
                Close
              </Button>
            </div>
          </div>
          <pre className="max-h-[420px] overflow-auto rounded-control border border-border bg-page p-2 text-caption font-code text-text whitespace-pre-wrap">
            {JSON.stringify(report.bundle.report, null, 2)}
          </pre>
        </section>
      )}
    </section>
  );
}
