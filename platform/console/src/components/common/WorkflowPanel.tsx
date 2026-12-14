'use client';

import React, { useEffect, useState } from 'react';
import { API_BASE, apiFetch, approveWorkflow, authHeaders, fetchCapabilities, planWorkflow, runWorkflow } from '@/lib/api';
import type { WorkflowDefinition } from '@/types';
import ConfirmDialog from '@/components/common/ConfirmDialog';
import { useWriteSettlement } from '@/domain/use-write-settlement';
import { writeSettlementLabel } from '@/domain/write-settlement';
import { publishWorkflowPlan } from '@/domain/workflow-plan-store';
import { Button } from '@/components/ui/Button';
import { Field, Select, TextArea } from '@/components/ui/Forms';

const SAMPLE = `{
  "name": "provider-audit",
  "budget_ceiling_usd": 0,
  "steps": [
    { "id": "s1", "tool": "execution/list_provider_registry", "args": {} }
  ]
}`;

const TOOL_PRESETS = [
  'execution/list_provider_registry',
  'science/get_classical_anchor',
  'science/run_vqe_simulation',
  'qec/evaluate_code',
  'literature/search',
];

export function WorkflowPanel({ sessionId }: { sessionId: string }) {
  const [raw, setRaw] = useState(SAMPLE);
  const [plan, setPlan] = useState<Record<string, unknown> | null>(null);
  const [result, setResult] = useState<Record<string, unknown> | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState<'plan' | 'run' | 'approve' | null>(null);
  const [approvalToken, setApprovalToken] = useState('');
  const [confirm, setConfirm] = useState<WorkflowDefinition | null>(null);
  const [stepId, setStepId] = useState('s2');
  const [stepTool, setStepTool] = useState(TOOL_PRESETS[0]);
  const [availableTools, setAvailableTools] = useState<string[]>(TOOL_PRESETS);
  const [stepArgs, setStepArgs] = useState('{}');
  const [history, setHistory] = useState<Array<{ id: string; workflowId: string; status: string; timestamp: string }>>([]);
  const runWrite = useWriteSettlement();

  useEffect(() => {
    let live = true;
    void fetchCapabilities().then((caps) => {
      if (!live || !caps) return;
      const capObj = caps as unknown as { workflow_tools?: unknown; tools?: unknown; mcp_tools?: unknown };
      const rawTools = capObj.workflow_tools ?? capObj.tools ?? capObj.mcp_tools;
      const discovered: string[] = [];
      if (Array.isArray(rawTools)) {
        for (const t of rawTools) {
          if (typeof t === 'string' && t.trim()) discovered.push(t.trim());
          else if (t && typeof t === 'object' && 'name' in t && typeof (t as { name?: unknown }).name === 'string') {
            const name = (t as { name: string }).name.trim();
            if (name) discovered.push(name);
          }
        }
      }
      if (discovered.length > 0) {
        // When namespaced workflow/MCP tools ("science/...") are advertised alongside
        // flat Copilot-only tools ("get_anchor"), show only namespaced tools that
        // /api/workflows/plan actually accepts.
        const namespaced = discovered.filter((t) => t.includes('/'));
        const chosen = namespaced.length > 0 ? namespaced : discovered;
        setAvailableTools(Array.from(new Set([...TOOL_PRESETS, ...chosen])));
      }
    }).catch(() => {});
    return () => { live = false; };
  }, []);

  useEffect(() => {
    let live = true;
    if (!sessionId) {
      queueMicrotask(() => { if (live) setHistory([]); });
      return () => { live = false; };
    }
    void apiFetch(`${API_BASE}/api/events?session_id=${encodeURIComponent(sessionId)}&limit=100`, {
      cache: 'no-store',
      headers: authHeaders(),
    })
      .then((res) => (res.ok ? res.json() : null))
      .then((data: { events?: Array<{ id?: number; event_type?: string; timestamp?: string; payload?: Record<string, unknown> | string }> } | null) => {
        if (!live || !data || !Array.isArray(data.events)) return;
        const rows: Array<{ id: string; workflowId: string; status: string; timestamp: string }> = [];
        for (const ev of data.events) {
          if (!ev.event_type || !ev.event_type.includes('workflow')) continue;
          let payload: Record<string, unknown> = {};
          if (ev.payload && typeof ev.payload === 'object') payload = ev.payload;
          else if (typeof ev.payload === 'string') {
            try { payload = JSON.parse(ev.payload) as Record<string, unknown>; } catch { /* ignore */ }
          }
          rows.push({
            id: String(ev.id ?? rows.length),
            workflowId: String(payload.workflow_id ?? payload.name ?? ev.event_type),
            status: ev.event_type,
            timestamp: ev.timestamp ? new Date(ev.timestamp).toLocaleTimeString() : 'recorded',
          });
        }
        setHistory(rows.slice(0, 8));
      })
      .catch(() => {});
    return () => { live = false; };
  }, [sessionId, result]);

  const appendVisualStep = () => {
    const wf = parse();
    if (!wf) return;
    let parsedArgs: Record<string, unknown> = {};
    try {
      const candidate = JSON.parse(stepArgs || '{}') as unknown;
      if (candidate && typeof candidate === 'object' && !Array.isArray(candidate)) {
        parsedArgs = candidate as Record<string, unknown>;
      } else {
        setError('Step args must be a JSON object.');
        return;
      }
    } catch {
      setError('Step args must be valid JSON.');
      return;
    }
    const nextId = stepId.trim() || `s${wf.steps.length + 1}`;
    const updated: WorkflowDefinition = {
      ...wf,
      steps: [...wf.steps, { id: nextId, tool: stepTool, args: parsedArgs }],
    };
    setRaw(JSON.stringify(updated, null, 2));
    setStepId(`s${updated.steps.length + 1}`);
    setStepArgs('{}');
    setError(null);
  };

  const mutateSteps = (mutator: (steps: WorkflowDefinition['steps']) => WorkflowDefinition['steps'] | null) => {
    setError(null);
    let wf: WorkflowDefinition;
    try {
      wf = JSON.parse(raw) as WorkflowDefinition;
    } catch {
      setError('workflow must be valid JSON before editing steps.');
      return;
    }
    if (!wf || !Array.isArray(wf.steps)) {
      setError('workflow must have a steps[] array.');
      return;
    }
    const next = mutator(wf.steps);
    if (!next) return;
    setRaw(JSON.stringify({ ...wf, steps: next }, null, 2));
  };

  const moveStep = (index: number, delta: number) => {
    mutateSteps((steps) => {
      const target = index + delta;
      if (target < 0 || target >= steps.length) return null;
      const copy = [...steps];
      [copy[index], copy[target]] = [copy[target], copy[index]];
      return copy;
    });
  };

  const updateStep = (index: number, patch: Partial<WorkflowDefinition['steps'][number]>) => {
    mutateSteps((steps) => steps.map((step, i) => (i === index ? { ...step, ...patch } : step)));
  };

  const deleteStep = (index: number) => {
    mutateSteps((steps) => steps.filter((_, i) => i !== index));
  };

  const parse = (): WorkflowDefinition | null => {
    setError(null);
    try {
      const parsed = JSON.parse(raw) as WorkflowDefinition;
      if (!parsed || typeof parsed !== 'object' || !Array.isArray(parsed.steps)) {
        setError('workflow must be an object with a steps[] array.');
        return null;
      }
      return parsed;
    } catch {
      setError('workflow must be valid JSON.');
      return null;
    }
  };

  const onPlan = async () => {
    const workflow = parse();
    if (!workflow) return;
    setBusy('plan');
    setPlan(null);
    setResult(null);
    try {
      const out = await planWorkflow({ session_id: sessionId || undefined, workflow });
      setPlan(out as unknown as Record<string, unknown>);
      if (!out.ok) {
        // A refused plan never reaches the canvas.
        setError(out.error || 'workflow plan refused without a reason');
        return;
      }
      // C8: publish the dry-run draft so the watchable plan is on the canvas.
      publishWorkflowPlan({
        workflowId: out.workflow_id,
        sessionId,
        name: workflow.name,
        steps: Array.isArray(out.steps) && out.steps.length > 0 ? out.steps : workflow.steps,
        unresolved: Array.isArray(out.unresolved_references) ? out.unresolved_references : [],
      });
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(null);
    }
  };

  const onApprove = async () => {
    if (!sessionId) return;
    const workflow = parse();
    if (!workflow) return;
    setBusy('approve');
    setError(null);
    try {
      const out = await approveWorkflow({ session_id: sessionId, workflow, ttl_seconds: 3600 });
      setApprovalToken(out.approval_token);
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(null);
    }
  };

  const onRun = async () => {
    if (!confirm) return;
    setBusy('run');
    setResult(null);
    const requestId = runWrite.begin('run workflow');
    try {
      const out = await runWorkflow({ session_id: sessionId, workflow: confirm, ...(approvalToken.trim() ? { approval_token: approvalToken.trim() } : {}) });
      runWrite.applied(requestId, 'workflow completed');
      setResult(out as unknown as Record<string, unknown>);
      setConfirm(null);
    } catch (err) {
      const message = err instanceof Error ? err.message : String(err);
      runWrite[message.includes('refused (HTTP') ? 'refused' : 'unknown'](requestId, message);
      setError(message);
    } finally {
      setBusy(null);
    }
  };

  return (
    <div className="w-full rounded-card border border-border-strong bg-surface p-4 space-y-2" aria-label="Workflow planner">
      <div>
        <span className="text-label font-semibold text-text">Workflow planner / runner</span>
        <p className="text-[12px] text-muted">Plan validates against the tool registry. Running executes tools and reserves the declared budget — confirm with the workflow name.</p>
      </div>
      <details className="rounded-row border border-border bg-card px-2.5 py-1.5 text-[12px]">
        <summary className="cursor-pointer font-medium text-text">Visual step builder (appends to JSON)</summary>
        <div className="mt-2 grid grid-cols-1 sm:grid-cols-[88px_minmax(0,2fr)_minmax(0,1fr)_auto] gap-1.5 items-center">
          <Field
            label="Step ID"
            hideLabel
            value={stepId}
            onChange={(e) => setStepId(e.target.value)}
            placeholder="s2"
            className="min-w-0 w-full"
          />
          <Select
            label="Step tool"
            hideLabel
            value={stepTool}
            onChange={(e) => setStepTool(e.target.value)}
            options={availableTools.map((t) => ({ value: t, label: t }))}
            className="min-w-0 w-full"
          />
          <Field
            label="Step args JSON"
            hideLabel
            value={stepArgs}
            onChange={(e) => setStepArgs(e.target.value)}
            placeholder='{"molecule":"H2"}'
            className="min-w-0 w-full"
          />
          <Button
            size="compact"
            onClick={appendVisualStep}
            className="min-w-0 w-full whitespace-nowrap"
          >
            + Add step
          </Button>
        </div>
      </details>
      <TextArea label="Workflow JSON" hideLabel value={raw} onChange={(e) => setRaw(e.target.value)} rows={6} spellCheck={false} />
      {/* F-31: editable, reorderable step cards. Every action rewrites the
          same JSON the planner consumes, so there is one source of truth. */}
      <details className="rounded-row border border-border bg-card px-2.5 py-1.5 text-[12px]" open>
        <summary className="cursor-pointer font-medium text-text">Steps ({((): number => { try { const wf = JSON.parse(raw) as WorkflowDefinition; return Array.isArray(wf.steps) ? wf.steps.length : 0; } catch { return 0; } })()})</summary>
        <div className="mt-2 space-y-1.5">
          {((): WorkflowDefinition['steps'] => {
            try {
              const wf = JSON.parse(raw) as WorkflowDefinition;
              return Array.isArray(wf.steps) ? wf.steps : [];
            } catch {
              return [];
            }
          })().map((step, index, steps) => (
            <div key={`${step.id}-${index}`} className="rounded-row border border-border bg-surface p-2 space-y-1" data-testid={`workflow-step-${index}`}>
              <div className="grid grid-cols-[minmax(0,1fr)_minmax(0,2fr)_auto] gap-1.5 items-center">
                <Field
                  label={`Step ${index + 1} id`}
                  hideLabel
                  value={step.id}
                  onChange={(e) => updateStep(index, { id: e.target.value })}
                  className="min-w-0 w-full"
                />
                <Select
                  label={`Step ${index + 1} tool`}
                  hideLabel
                  value={step.tool}
                  onChange={(e) => updateStep(index, { tool: e.target.value })}
                  options={availableTools.map((t) => ({ value: t, label: t }))}
                  className="min-w-0 w-full"
                />
                <div className="flex items-center gap-1">
                  <Button size="compact" variant="ghost" aria-label={`Move step ${index + 1} up`} onClick={() => moveStep(index, -1)} disabled={index === 0}>↑</Button>
                  <Button size="compact" variant="ghost" aria-label={`Move step ${index + 1} down`} onClick={() => moveStep(index, 1)} disabled={index === steps.length - 1}>↓</Button>
                  <Button size="compact" variant="ghost" aria-label={`Delete step ${index + 1}`} onClick={() => deleteStep(index)}>✕</Button>
                </div>
              </div>
              <TextArea
                label={`Step ${index + 1} args`}
                hideLabel
                value={JSON.stringify(step.args ?? {}, null, 2)}
                onChange={(e) => {
                  try {
                    const parsed = JSON.parse(e.target.value || '{}') as unknown;
                    if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
                      updateStep(index, { args: parsed as Record<string, unknown> });
                    }
                  } catch {
                    // Keep typing; invalid JSON simply is not written back.
                  }
                }}
                rows={2}
                spellCheck={false}
              />
            </div>
          ))}
          {(() => { try { const wf = JSON.parse(raw) as WorkflowDefinition; return !Array.isArray(wf.steps) || wf.steps.length === 0; } catch { return true; } })() && (
            <p className="text-muted">No steps yet. Add one above.</p>
          )}
        </div>
      </details>
      <Field
        label="Workflow approval token"
        hint="Agent-created / approval-required workflows"
        type="password"
        value={approvalToken}
        onChange={(e) => setApprovalToken(e.target.value)}
      />
      <div className="flex flex-wrap gap-1.5">
        <Button size="compact" variant="primary" onClick={() => void onPlan()} disabled={busy !== null}>
          {busy === 'plan' ? 'Planning…' : 'Plan (dry run)'}
        </Button>
        <Button size="compact" variant="secondary" onClick={() => void onApprove()} disabled={busy !== null || !sessionId}>
          {busy === 'approve' ? 'Approving…' : 'Approve current workflow'}
        </Button>
        <Button size="compact" variant="secondary" onClick={() => { const wf = parse(); if (wf) setConfirm(wf); }} disabled={busy !== null || !sessionId}>
          Run workflow…
        </Button>
      </div>
      {error && <p role="alert" className="text-[12px] text-danger-ink">{error}</p>}
      {writeSettlementLabel(runWrite.write) && (
        <p role="status" className="text-[12px] font-mono text-muted">{writeSettlementLabel(runWrite.write)}</p>
      )}
      {plan && (
        <div className="rounded-row bg-card border border-border p-2 text-[12px] font-code text-text space-y-0.5">
          <div>plan {String(plan.workflow_id ?? '—')} · dry_run {String(plan.dry_run)} · steps {Array.isArray(plan.steps) ? plan.steps.length : 0}</div>
          {Array.isArray(plan.unresolved_references) && plan.unresolved_references.length > 0 && (
            <div className="text-warning-ink">unresolved: {plan.unresolved_references.join(', ')}</div>
          )}
          <div className="text-muted">Run remains disabled until you use the confirmation dialog.</div>
        </div>
      )}
      {result && (
        <div className="rounded-row bg-success-wash border border-success-edge p-2 text-[12px] font-code text-success-ink space-y-0.5">
          <div>workflow {String(result.workflow_id ?? '—')} · completed {String(result.steps_completed ?? '—')} · spent ${String(result.spent_usd ?? '—')}</div>
          <details>
            <summary className="cursor-pointer text-success-ink">Full result</summary>
            <pre className="mt-1 max-h-64 overflow-auto whitespace-pre-wrap break-all text-caption text-text">{JSON.stringify(result, null, 2)}</pre>
          </details>
        </div>
      )}
      {history.length > 0 && (
        <details className="rounded-row border border-border bg-card px-2.5 py-1.5 text-caption font-code text-muted">
          <summary className="cursor-pointer text-text">Persisted workflow ledger runs ({history.length})</summary>
          <ul className="mt-1 space-y-0.5">
            {history.map((h) => (
              <li key={h.id}>{h.timestamp} · {h.workflowId} · {h.status}</li>
            ))}
          </ul>
        </details>
      )}
      {confirm && (
        <ConfirmDialog
          open
          title={`Run workflow “${confirm.name}”?`}
          body={<span>This executes the listed tools and may reserve up to <strong>${Number(confirm.budget_ceiling_usd ?? 0).toFixed(2)}</strong>. Type the workflow name to confirm.</span>}
          requireText={confirm.name}
          confirmLabel="Run workflow"
          busy={busy === 'run'}
          error={error}
          onConfirm={() => void onRun()}
          onCancel={() => { if (busy !== 'run') setConfirm(null); }}
        />
      )}
    </div>
  );
}
