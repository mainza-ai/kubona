'use client';

import React, { useEffect, useMemo, useRef, useState } from 'react';
import { GitBranch } from 'lucide-react';
import { CampaignState } from '@/types';
import { fetchQirCompile, type QirCompileReceipt } from '@/lib/api';
import { asRecord } from '@/lib/guards';
import { ProvenanceBadge } from '@/components/common/ProvenanceBadge';
import { Button } from '@/components/ui/Button';
import { probeBloodVisualCapability } from '@/lib/blood-capability';
import {
  buildFallbackDagLayout,
  DAG_NODE_H,
  DAG_NODE_W,
  type DagLayoutResult,
} from './proof-dag-layout';
import type { ProofDagWorkerRequest, ProofDagWorkerResponse } from './proof-dag.worker';

export { asRecord };

interface ProofDagViewProps {
  campaign?: CampaignState | null;
}

// Caps rendered IR at 300 lines with the cut labeled — the receipt stays
// complete server-side; only the display is bounded.
function receiptLineCapped(llvmIr?: string): string {
  if (!llvmIr) return 'no IR returned';
  const lines = llvmIr.split('\n');
  if (lines.length <= 300) return llvmIr;
  return `${lines.slice(0, 300).join('\n')}\n…[display truncated: ${lines.length} lines total]`;
}

/**
 * Layered proof DAG: nodes laid out by longest-path layer over the REAL
 * edge set (sources left, sinks right), edges drawn as connectors.
 * Clicking a node shows its record + the campaign provenance receipt —
 * every element traces to something, per the provenance rule.
 */
export function ProofDagView({ campaign }: ProofDagViewProps) {
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [compileOpen, setCompileOpen] = useState(false);
  const [receipt, setReceipt] = useState<QirCompileReceipt | null | undefined>(undefined);
  const [compileError, setCompileError] = useState<string | null>(null);
  const [compiling, setCompiling] = useState(false);
  const [bloodDagMeta, setBloodDagMeta] = useState<{ acyclic: boolean; sccCount: number; shortestPath: string[] } | null>(null);
  const hasSettledExperiments = (campaign?.experiments?.length ?? 0) > 0;
  const [dagViewMode, setDagViewMode] = useState<'auto' | 'provenance' | 'circuit'>('auto');
  const activeDagMode = dagViewMode === 'auto' ? (hasSettledExperiments ? 'provenance' : 'circuit') : dagViewMode;

  const campaignKey = `${campaign?.session_id ?? ''}::${campaign?.quantum_factors?.qasm ?? ''}`;
  const [prevCampaignKey, setPrevCampaignKey] = useState(campaignKey);
  if (prevCampaignKey !== campaignKey) {
    setPrevCampaignKey(campaignKey);
    setSelectedId(null);
    setReceipt(undefined);
    setCompileError(null);
  }

  const wireCuts = useMemo(() => {
    const raw = (campaign?.quantum_factors?.wire_cuts ?? []) as unknown[];
    return raw.map((w) => asRecord(w));
  }, [campaign?.quantum_factors?.wire_cuts]);

  // Campaign signals: stuck / rescoped / contested states rendered as
  // chips from resident data (trajectory watchdogs, branch statuses,
  // epistemic verdict). Per-node mapping would invent correspondence
  // between optimizer steps and circuit gates, so signals stay at the
  // campaign level with honest labels.
  const signals = useMemo(() => {
    const out: Array<{ tone: 'red' | 'amber' | 'rose'; text: string; title: string }> = [];
    for (const t of campaign?.trajectory ?? []) {
      const w = String(t.watchdog || '');
      const up = w.toUpperCase();
      if (up.includes('TRIP') || up.includes('STUCK') || up.includes('BARREN')) {
        out.push({ tone: 'red', text: `stuck: step ${t.step} (${w})`, title: 'Watchdog trip recorded in trajectory' });
      } else if (up.includes('RESCOP') || up.includes('ROLLBACK')) {
        out.push({ tone: 'amber', text: `rescoped: step ${t.step} (${w})`, title: 'Optimizer rescoped after this step' });
      }
    }
    for (const b of campaign?.branches ?? []) {
      const r = asRecord(b);
      const status = String(r.status || '');
      if (/rescop|stuck|failed/i.test(status)) {
        out.push({ tone: 'amber', text: `branch ${String(r.id || r.name || '?')}: ${status}`, title: 'Branch did not converge cleanly' });
      }
    }
    const ep = String(campaign?.epistemics?.status || '');
    if (/CONTESTED|FAILED/i.test(ep)) {
      out.push({ tone: 'rose', text: `epistemics: ${ep}`, title: 'Claim verdict is contested, not verified' });
    }
    return out;
  }, [campaign?.trajectory, campaign?.branches, campaign?.epistemics?.status]);

  const runCompile = async () => {
    const qasm = campaign?.quantum_factors?.qasm;
    if (!qasm || compiling) return;
    setCompiling(true);
    setCompileError(null);
    try {
      // Null = backend refusal (HTTP !ok). Throw = transport failure —
      // rendered distinctly so a down bridge never reads as "refused".
      setReceipt(await fetchQirCompile(qasm));
    } catch (e) {
      setReceipt(undefined);
      setCompileError(e instanceof Error ? e.message : String(e));
    } finally {
      setCompiling(false);
    }
  };

  const fallbackGraph = useMemo(() => {
    const rawNodes = (campaign?.quantum_factors?.dag_nodes ?? []) as unknown[];
    const rawEdges = (campaign?.quantum_factors?.dag_edges ?? []) as unknown[];
    const exps = campaign?.experiments ?? [];
    if (activeDagMode === 'circuit' && rawNodes.length > 0) {
      return buildFallbackDagLayout(rawNodes, rawEdges, wireCuts);
    }
    if (exps.length === 0) {
      if (rawNodes.length > 0) {
        return buildFallbackDagLayout(rawNodes, rawEdges, wireCuts);
      }
      return buildFallbackDagLayout([], [], wireCuts);
    }
    const domainOf = (kind: string): string => {
      const k = kind.toLowerCase();
      if (k.startsWith('qec_')) return 'QEC';
      if (k.includes('qaoa')) return 'Optimization';
      if (k.includes('conjecture')) return 'Conjectures';
      if (k.includes('thermodynamic') || k.includes('lattice') || k.includes('spin')) return 'Many-Body';
      return 'Chemistry';
    };
    const grouped = new Map<string, typeof exps>();
    for (const exp of exps.slice(0, 24)) {
      const d = domainOf(exp.kind || '');
      const list = grouped.get(d) ?? [];
      list.push(exp);
      grouped.set(d, list);
    }
    const provNodes: unknown[] = [
      {
        id: 'campaign-root',
        position: { x: 40, y: 120 },
        data: {
          type: 'Campaign Scope',
          label: `${campaign?.quantum_factors?.target_molecule || campaign?.target_system || 'Campaign'} (${exps.length} settled)`,
        },
      },
    ];
    const provEdges: unknown[] = [];
    let domIdx = 0;
    for (const [dom, list] of grouped.entries()) {
      const hubId = `domain-${dom.toLowerCase()}`;
      provNodes.push({
        id: hubId,
        position: { x: 260, y: 40 + domIdx * 110 },
        data: {
          type: 'Domain Hub',
          label: `${dom} (${list.length})`,
        },
      });
      provEdges.push({ id: `e-root-${hubId}`, source: 'campaign-root', target: hubId });
      list.slice(0, 6).forEach((exp, idx) => {
        const expId = `exp-${exp.job_id}`;
        provNodes.push({
          id: expId,
          position: { x: 500 + (idx % 2) * 210, y: 40 + (domIdx * 2 + Math.floor(idx / 2)) * 84 },
          data: {
            type: exp.backend || exp.kind,
            label: `${exp.kind} · ${exp.model || exp.molecule || exp.job_id.slice(0, 8)}`,
          },
        });
        provEdges.push({ id: `e-${hubId}-${expId}`, source: hubId, target: expId });
      });
      domIdx += 1;
    }
    return buildFallbackDagLayout(provNodes, provEdges, wireCuts);
  }, [activeDagMode, campaign?.quantum_factors?.dag_nodes, campaign?.quantum_factors?.dag_edges, campaign?.experiments, campaign?.quantum_factors?.target_molecule, campaign?.target_system, wireCuts]);

  const layoutKey = useMemo(
    () => `${fallbackGraph.nodes.map((n) => n.id).join(',')}|${fallbackGraph.edges.map((e) => `${e.source}->${e.target}`).join(',')}|${wireCuts.length}`,
    [fallbackGraph.nodes, fallbackGraph.edges, wireCuts.length],
  );
  const [workerGraph, setWorkerGraph] = useState<{ key: string; layout: DagLayoutResult } | null>(null);
  const layoutSeqRef = useRef(0);

  useEffect(() => {
    if (typeof Worker === 'undefined' || fallbackGraph.nodes.length === 0) {
      return;
    }
    const seq = (layoutSeqRef.current += 1);
    const activeKey = layoutKey;
    let worker: Worker | null = null;
    try {
      worker = new Worker(new URL('./proof-dag.worker.ts', import.meta.url), { type: 'module' });
      worker.onmessage = (event: MessageEvent<ProofDagWorkerResponse>) => {
        if (event.data.seq !== seq) return;
        if ('layout' in event.data) {
          setWorkerGraph({ key: activeKey, layout: event.data.layout });
        }
      };
      worker.onerror = () => {
        // Sync fallback remains active seamlessly on worker load/CSP issues.
      };
      const payload: ProofDagWorkerRequest = {
        seq,
        nodes: fallbackGraph.nodes,
        edges: fallbackGraph.edges,
        wireCuts,
        hasCycle: fallbackGraph.hasCycle,
      };
      worker.postMessage(payload);
    } catch {
      // Fallback already rendered synchronously on frame 1.
    }
    return () => {
      worker?.terminate();
    };
  }, [fallbackGraph, wireCuts, layoutKey]);

  const graph = workerGraph?.key === layoutKey ? workerGraph.layout : fallbackGraph;
  const selected = graph.nodes.find((n) => n.id === selectedId) ?? null;

  // Verify DAG topology & shortest provenance path via Blood `pkg/graph` (capability-gated)
  useEffect(() => {
    if (graph.nodes.length === 0) return;
    let active = true;
    const nodeIds = graph.nodes.map((n) => n.id);
    const idToIdx = new Map(nodeIds.map((id, i) => [id, i]));
    const edges = graph.edges
      .map((e) => ({ from: idToIdx.get(e.source) ?? -1, to: idToIdx.get(e.target) ?? -1 }))
      .filter((e) => e.from >= 0 && e.to >= 0);
    void probeBloodVisualCapability().then(async (supported) => {
      if (!active || !supported) return;
      try {
        const { computeBloodDagLayout } = await import('@/lib/blood-visual');
        const res = await computeBloodDagLayout(nodeIds, edges);
        if (active && res.ok) {
          setBloodDagMeta({
            acyclic: res.is_acyclic,
            sccCount: res.scc_count,
            shortestPath: res.shortest_path,
          });
        }
      } catch {
        // fallback layout remains authoritative
      }
    });
    return () => {
      active = false;
    };
  }, [graph.nodes, graph.edges]);
  const provenance = campaign?.notebook?.provenance_hash;
  // The campaign currently stores the synthesized proposal DAG, not an
  // executed circuit graph. Keep the measured result in the Measurement /
  // Claim cards; never relabel a proposal as measured just because a notebook
  // exists.
  const isProvenanceDag = activeDagMode === 'provenance' && hasSettledExperiments;
  const proposedOnly = !isProvenanceDag && (campaign?.notebook == null || campaign?.quantum_factors?.synthesized === true);
  const dagLabel = isProvenanceDag
    ? 'Campaign provenance DAG'
    : proposedOnly
      ? 'Proposed circuit DAG'
      : 'Executed circuit DAG';

  if (graph.nodes.length === 0) {
    return (
      <div className="absolute inset-0 flex items-center justify-center">
        <div className="flex flex-col items-center gap-3 text-center px-6">
          <GitBranch className="w-8 h-8 text-faint" />
          <p className="text-label text-muted font-code">No circuit DAG is recorded for this campaign.</p>
          <p className="text-[12px] text-faint">Propose a circuit to populate it; no DAG is synthesized from a template.</p>
        </div>
      </div>
    );
  }

  return (
    <div data-testid="proof-dag" data-layout-engine={graph.engine} className="absolute inset-0 flex flex-col">
      <div className="pt-20 pb-1 flex flex-wrap items-center justify-center gap-2 font-code text-[12px] text-muted shrink-0">
        <ProvenanceBadge kind={proposedOnly ? 'proposed' : 'measured'} detail={isProvenanceDag ? 'Multi-domain settled campaign provenance graph.' : proposedOnly ? 'Synthesized proposal; the execution result is in Measurement/Claim.' : 'Executed circuit evidence.'} />
        <span>{dagLabel} · {graph.nodes.length} nodes · {graph.edges.length} edges · {campaign?.target_system || 'untargeted'}</span>
        {bloodDagMeta && (
          <span
            className="rounded-capsule border border-info-edge bg-info-wash px-2 py-0.5 text-caption text-info-ink"
            data-testid="blood-pkg-graph-badge"
          >
            Blood pkg/graph: {bloodDagMeta.acyclic ? 'DAG verified' : 'cycle'} · {bloodDagMeta.sccCount} SCC
            {bloodDagMeta.shortestPath.length > 0 ? ` · path(${bloodDagMeta.shortestPath.length})` : ''}
          </span>
        )}
        {hasSettledExperiments && (campaign?.quantum_factors?.dag_nodes?.length ?? 0) > 0 && (
          <Button
            size="compact"
            variant="secondary"
            onClick={() => setDagViewMode((m) => (m === 'circuit' ? 'provenance' : 'circuit'))}
          >
            {isProvenanceDag ? 'View circuit proposal' : 'View campaign provenance'}
          </Button>
        )}
      </div>
      {/* Wire-cut ledger: proposed cuts vs measured cut jobs. Proposed cuts
          are labeled, never presented as executed. */}
      {wireCuts.length > 0 && (
        <div className="px-6 pb-1 flex flex-wrap justify-center gap-1.5 shrink-0">
          {wireCuts.map((w, i) => {
            const measured = w.measured === true;
            const frags = Array.isArray(w.fragments) ? w.fragments.length : 0;
            const cuts = typeof w.total_cuts === 'number' && Number.isFinite(w.total_cuts) ? w.total_cuts : null;
            if (measured) {
              return (
                <span
                  key={i}
                  title={`Cut job ${String(w.job_id ?? '?')}`}
                  className="px-2 py-0.5 rounded-capsule font-code text-[12px] border bg-success-wash border-success-edge text-success-ink"
                >
                  {`measured: ${cuts ?? '?'} cuts · ${frags} fragments · job ${String(w.job_id ?? '?').slice(0, 8)}`}
                </span>
              );
            }
            const known: string[] = [];
            if (w.cut_type != null) known.push(`type ${String(w.cut_type).slice(0, 24)}`);
            if (cuts != null) known.push(`${cuts} cuts`);
            if (typeof w.overhead === 'string' && w.overhead) known.push(`overhead ${w.overhead.slice(0, 32)}`);
            if (frags > 0) known.push(`${frags} fragments`);
            return (
              <span
                key={i}
                title="Proposed cut — not executed"
                className="px-2 py-0.5 rounded-capsule font-code text-[12px] border bg-warning-wash border-warning-edge text-warning-ink"
              >
                {known.length > 0 ? `planned: ${known.join(' · ')} (not executed)` : 'planned cut (not executed)'}
              </span>
            );
          })}
        </div>
      )}
      {graph.hasCycle && (
        <div className="px-6 pb-1 flex justify-center shrink-0">
          <span
            title="The edge set contains a cycle — layering is a fallback, not a proof order"
            className="px-2 py-0.5 rounded-capsule font-code text-[12px] border bg-danger-wash border-danger-edge text-danger-ink"
          >
            cycle detected — layout is fallback, not proof order
          </span>
        </div>
      )}
      {/* Campaign signals: stuck / rescoped / contested states. */}
      {signals.length > 0 && (
        <div className="px-6 pb-1 flex flex-wrap justify-center gap-1.5 shrink-0">
          {signals.map((s, i) => (
            <span
              key={i}
              title={s.title}
              className={`px-2 py-0.5 rounded-capsule font-code text-[12px] border ${
                s.tone === 'amber'
                  ? 'bg-warning-wash border-warning-edge text-warning-ink'
                  : 'bg-danger-wash border-danger-edge text-danger-ink'
              }`}
            >
              {s.text}
            </span>
          ))}
        </div>
      )}
      <div className="flex-1 overflow-auto px-6 pb-4">
        <svg
          width={graph.width}
          height={graph.height}
          className="mx-auto max-w-none"
          role="img"
          aria-label={`Circuit DAG: ${graph.nodes.length} nodes, ${graph.edges.length} edges`}
        >
          <defs>
            <linearGradient id="dagEdge" x1="0%" y1="0%" x2="100%" y2="0%">
              <stop offset="0%" stopColor="var(--color-info)" stopOpacity="0.65" />
              <stop offset="100%" stopColor="var(--color-info)" stopOpacity="0.18" />
            </linearGradient>
          </defs>
          {graph.clusters.map((cluster) => (
            <g key={cluster.id} className="k-dag-cluster" data-testid="dag-cluster">
              <rect
                x={cluster.x}
                y={cluster.y}
                width={cluster.width}
                height={cluster.height}
                rx={12}
                fill="none"
                stroke="var(--color-border-strong)"
                strokeWidth={1.25}
                strokeDasharray="5 4"
              />
              <text x={cluster.x + 12} y={cluster.y + 15} className="fill-muted" fontSize="10" fontFamily="monospace">
                {cluster.label}
              </text>
            </g>
          ))}
          {graph.edges.map((e) => {
            const pathD = graph.edgePaths[e.id];
            if (pathD) {
              return (
                <g key={e.id}>
                  <path
                    d={pathD}
                    fill="none"
                    stroke="url(#dagEdge)"
                    strokeWidth="1.5"
                  />
                  <path
                    d={pathD}
                    fill="none"
                    stroke="var(--color-accent)"
                    strokeWidth="2"
                    strokeDasharray="6 18"
                    className="chromo-dag-pulse"
                    opacity="0.72"
                  />
                </g>
              );
            }
            const a = graph.pos[e.source];
            const b = graph.pos[e.target];
            if (!a || !b) return null;
            const x1 = a.x + DAG_NODE_W;
            const y1 = a.y + DAG_NODE_H / 2;
            const x2 = b.x;
            const y2 = b.y + DAG_NODE_H / 2;
            const mx = (x1 + x2) / 2;
            return (
              <path
                key={e.id}
                d={`M ${x1} ${y1} L ${mx} ${y1} L ${mx} ${y2} L ${x2} ${y2}`}
                fill="none"
                stroke="url(#dagEdge)"
                strokeWidth="1.5"
              />
            );
          })}
          {graph.nodes.map((n) => {
            const p = graph.pos[n.id];
            if (!p) return null;
            const isSel = selectedId === n.id;
            return (
              <g
                key={n.id}
                transform={`translate(${p.x}, ${p.y})`}
                onClick={() => setSelectedId(isSel ? null : n.id)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter' || e.key === ' ') {
                    e.preventDefault();
                    setSelectedId(isSel ? null : n.id);
                  }
                }}
                role="button"
                tabIndex={0}
                aria-pressed={isSel}
                aria-label={`Select circuit node ${n.id}`}
                className="cursor-pointer"
              >
                <rect
                  width={DAG_NODE_W}
                  height={DAG_NODE_H}
                  rx="10"
                  className={isSel ? 'fill-accent-soft stroke-accent-edge' : 'fill-surface stroke-border-strong'}
                  strokeWidth="1"
                />
                <text x="12" y="15" className="fill-text" fontSize="10" fontFamily="monospace">
                  {n.label.length > 26 ? `${n.label.slice(0, 25)}…` : n.label}
                </text>
                <text x="12" y="28" className="fill-muted" fontSize="9" fontFamily="monospace">
                  {n.kind}
                  {typeof n.angle === 'number' && Number.isFinite(n.angle) ? ` · θ=${n.angle.toFixed(3)}` : ''}
                </text>
              </g>
            );
          })}
        </svg>
      </div>
      <div className="shrink-0 px-6 pb-6">
        {selected ? (
          <div className="max-w-2xl mx-auto p-3.5 rounded-card bg-surface-elev border border-info-edge space-y-1.5 shadow-[var(--shadow-card)]">
            <div className="text-label font-code text-info-ink">{selected.label}</div>
            <div className="text-[12px] font-code text-muted">
              id {selected.id} · {selected.kind}
              {typeof selected.angle === 'number' && Number.isFinite(selected.angle) ? ` · θ=${selected.angle}` : ''}
            </div>
            <div className="text-[12px] font-code text-faint">
              {provenance ? `ledger receipt ${provenance}` : 'no provenance receipt on this campaign'}
            </div>
          </div>
        ) : (
          <p className="text-center text-[12px] font-code text-faint">
            Select a node to trace its record.
          </p>
        )}
        {/* Compile receipt: original QASM vs backend-transpiled QIR. */}
        <div className="max-w-2xl mx-auto mt-2 rounded-card bg-surface-elev border border-border shadow-[var(--shadow-card)]">
          <button
            onClick={() => setCompileOpen((v) => !v)}
            aria-expanded={compileOpen}
            className="w-full flex items-center justify-between px-3.5 py-2 text-[12px] font-code text-label-secondary hover:text-text transition-colors"
          >
            <span>Compile receipt (QASM → QIR via backend)</span>
            <span>{compileOpen ? '−' : '+'}</span>
          </button>
          {compileOpen && (
            <div className="px-3.5 pb-3.5 space-y-2">
              <div className="grid grid-cols-2 gap-2">
                <div>
                  <div className="text-[12px] font-code text-faint mb-1">ORIGINAL QASM (campaign)</div>
                  <pre className="max-h-40 overflow-auto text-[12px] font-code text-label-secondary bg-surface border border-border rounded-control-compact p-2 whitespace-pre-wrap">
                    {campaign?.quantum_factors?.qasm || 'no circuit in this campaign'}
                  </pre>
                </div>
                <div>
                  <div className="text-[12px] font-code text-faint mb-1">TRANSPILED QIR (backend)</div>
                  {!receipt && !compileError && (
                    <button
                      onClick={() => void runCompile()}
                      disabled={compiling || !campaign?.quantum_factors?.qasm}
                      className="px-2.5 py-1.5 rounded-control-compact bg-info-wash hover:bg-fill-hover border border-info-edge text-info-ink text-[12px] transition-[color,background-color,border-color,box-shadow,opacity,transform,filter] disabled:opacity-40"
                    >
                      {compiling ? 'Compiling…' : 'Compile via backend'}
                    </button>
                  )}
                  {receipt === null && !compileError && (
                    <p className="text-[12px] font-code text-danger-ink">Compile refused — nothing transpiled.</p>
                  )}
                  {compileError && (
                    <p className="text-[12px] font-code text-warning-ink">
                      Compile transport failed — bridge unreachable, not a refusal ({compileError.slice(0, 160)}). Nothing transpiled.
                    </p>
                  )}
                  {receipt && (
                    <div className="space-y-1.5">
                      <div className="text-[12px] font-code text-muted">
                        {receipt.compiler_used || 'unanalyzed'}
                        {receipt.fallback_estimate ? ' · ESTIMATE (not compiler-verified)' : ' · compiler-verified'}
                        {' · '}qubits {receipt.num_qubits}{receipt.fallback_estimate ? ' (EST)' : ''} · depth {receipt.depth}{receipt.fallback_estimate ? ' (EST)' : ''} · gates {receipt.gate_count}{receipt.fallback_estimate ? ' (EST)' : ''} · T {receipt.t_count}{receipt.fallback_estimate ? ' (EST)' : ''}
                      </div>
                      <pre className="max-h-40 overflow-auto text-[12px] font-code text-label-secondary bg-surface border border-border rounded-control-compact p-2 whitespace-pre-wrap">
                        {receiptLineCapped(receipt.llvm_ir)}
                      </pre>
                    </div>
                  )}
                </div>
              </div>
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
