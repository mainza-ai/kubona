'use client';

import { Button } from '@/components/ui/Button';
import { Select, TextArea } from '@/components/ui/Forms';
import React, { useState, useEffect } from 'react';
import {
  CheckCircle2,
  AlertTriangle,
  Scale,
  FileCheck,
  Play,
  RotateCcw,
  Sparkles,
} from 'lucide-react';
import { AgentPersona, CampaignState, TribunalTurn } from '@/types';
import { streamTribunal, resumeTribunal, appendLedgerEvent, synthesizeCampaign, fetchMessages, fetchHypotheses, type HypothesisRecord } from '@/lib/api';
import { classifyTribunalVerdict } from '@/lib/verdict';
import ConfirmDialog from '@/components/common/ConfirmDialog';
import { MathText } from '@/components/common/MathText';

interface TribunalRoomProps {
  hypothesisId?: string;
  targetSystem?: string;
  sessionId?: string;
  campaign?: CampaignState | null;
  onCommitToLedger?: (receipt: Record<string, unknown>) => void;
  onCampaignSynthesized?: (campaign: CampaignState) => void;
}

interface PersonaState {
  persona: AgentPersona;
  // Live turn content once a real deliberation lands; null = seat empty.
  statement: string | null;
  vote: 'corroborated' | 'contested' | 'falsified' | 'abstain' | 'pending';
  // Substrings of TribunalTurn.role that fill this seat.
  matchKeys: string[];
}

function extractPraMeta(tribunal: unknown): { debateConsensus?: string; debateStopReason?: string; processTraces?: Array<{ step?: string; score?: number; rationale?: string }> } | null {
  if (!tribunal || typeof tribunal !== 'object') return null;
  const t = tribunal as Record<string, unknown>;
  const procEval = (t.process_eval ?? null) as Record<string, unknown> | null;
  const rawTraces = (t.process_traces ?? t.step_traces ?? (Array.isArray(procEval?.steps) ? procEval.steps : undefined)) as
    | Array<{ step?: string; score?: number; rationale?: string }>
    | undefined;
  const stopReason = typeof t.debate_stop_reason === 'string'
    ? t.debate_stop_reason
    : typeof t.stop_reason === 'string'
      ? t.stop_reason
      : typeof (t.tribunal_consensus as Record<string, unknown> | undefined)?.stop_reason === 'string'
        ? String((t.tribunal_consensus as Record<string, unknown>).stop_reason)
        : undefined;
  const debateCons = typeof t.debate_consensus === 'string'
    ? t.debate_consensus
    : typeof (t.tribunal_consensus as Record<string, unknown> | undefined)?.verdict === 'string'
      ? String((t.tribunal_consensus as Record<string, unknown>).verdict)
      : typeof t.consensus_passed === 'boolean'
        ? (t.consensus_passed ? 'CONSENSUS' : 'CONTESTED')
        : undefined;
  if (!rawTraces?.length && !stopReason && !debateCons) return null;
  return { debateConsensus: debateCons, debateStopReason: stopReason, processTraces: rawTraces };
}

function defaultTopic(target: string): string {
  const t = target.toLowerCase();
  if (/qec|surface|code|stabilizer|logical/.test(t)) return `${target} logical-error-rate scaling under matched noise`;
  if (/spin|ising|heisenberg|tfim|chain/.test(t)) return `${target} ground-state energy and finite-size scaling`;
  return `${target} ground state electronic structure`;
}

export function EpistemicTribunalRoom({
  hypothesisId = '',
  targetSystem = '',
  sessionId = '',
  onCommitToLedger,
  onCampaignSynthesized,
}: TribunalRoomProps) {
  const effectiveTarget = targetSystem.trim() || 'Active target';
  const [sessionHypotheses, setSessionHypotheses] = useState<HypothesisRecord[]>([]);
  const [selectedHypId, setSelectedHypId] = useState<string>(hypothesisId.trim());
  const effectiveHypothesisId = selectedHypId.trim() || hypothesisId.trim() || 'hyp-unassigned';
  const [currentPhase, setCurrentPhase] = useState<number>(0); // 0 = not started; 5 = consensus recorded
  const [quorumPercent, setQuorumPercent] = useState<number | null>(null);
  const [committedReceipt, setCommittedReceipt] = useState<string | null>(null);
  const [isSimulating, setIsSimulating] = useState<boolean>(false);
  const [isCommitting, setIsCommitting] = useState<boolean>(false);
  const [commitError, setCommitError] = useState<string | null>(null);
  const [delibError, setDelibError] = useState<string | null>(null);
  const [isSynthesizing, setIsSynthesizing] = useState<boolean>(false);
  const [synthNotice, setSynthNotice] = useState<string | null>(null);
  const [turns, setTurns] = useState<TribunalTurn[] | null>(null);
  const [personaOnly, setPersonaOnly] = useState(true);
  const [roundFilter, setRoundFilter] = useState<'all' | number>('all');
  const [expandedTurns, setExpandedTurns] = useState<Set<number>>(() => new Set());
  const [rebuttal, setRebuttal] = useState('');
  const [praMeta, setPraMeta] = useState<{
    debateConsensus?: string;
    debateStopReason?: string;
    processTraces?: Array<{ step?: string; score?: number; rationale?: string }>;
  } | null>(null);
  // Wave-2 typed gate: the Merkle-ledger commit is single-click no more.
  // The outer button keeps the exact quorum gating below; it only stages
  // this dialog, which requires typing the target/session short-id.
  const [commitOpen, setCommitOpen] = useState(false);
  const [topic, setTopic] = useState(defaultTopic(effectiveTarget));

  // Sync topic when targetSystem changes
  const [prevTarget, setPrevTarget] = useState(effectiveTarget);
  if (prevTarget !== effectiveTarget) {
    setPrevTarget(effectiveTarget);
    setTopic(defaultTopic(effectiveTarget));
  }

  // Auto-load existing deliberation turns & real session hypotheses
  useEffect(() => {
    if (!sessionId) return;
    let live = true;
    fetchHypotheses(sessionId)
      .then((res) => {
        if (!live) return;
        const list = res?.hypotheses ?? [];
        setSessionHypotheses(list);
        if (list.length > 0) {
          // Functional update: reading selectedHypId here would make the
          // effect re-run (and refetch) on every selection change.
          setSelectedHypId((prev) => prev ?? list[0].id);
        }
      })
      .catch(() => {});
    fetchMessages(sessionId)
      .then((msgs) => {
        if (!live || !msgs || msgs.length === 0) return;
        // 1. Check for assistant message with tribunal payload
        const tribunalMsg = [...msgs].reverse().find((m) => m.tribunal?.turns && m.tribunal.turns.length > 0);
        if (tribunalMsg?.tribunal?.turns) {
          setTurns(tribunalMsg.tribunal.turns);
          const corroborated = tribunalMsg.tribunal.turns.filter((t) =>
            classifyTribunalVerdict(t.verdict) === 'corroborated'
          ).length;
          setQuorumPercent((corroborated / tribunalMsg.tribunal.turns.length) * 100);
          setPraMeta(extractPraMeta(tribunalMsg.tribunal));
          setCurrentPhase(5);
          return;
        }
        // 2. Or check for individual specialist persona messages
        const personaRoles = ['ansatz-scout', 'disconfirmation-officer', 'device-auditor', 'epistemic-scribe'];
        const turnsFound: TribunalTurn[] = [];
        for (const m of msgs) {
          if (personaRoles.some((r) => m.role.toLowerCase().includes(r))) {
            turnsFound.push({
              turn_index: turnsFound.length + 1,
              role: m.role,
              name: m.role.replace(/-/g, ' ').replace(/\b\w/g, (c) => c.toUpperCase()),
              content: m.content,
              verdict: m.content.toLowerCase().includes('reject') || m.content.toLowerCase().includes('cannot be claimed') ? 'contested' : 'corroborated',
              timestamp: m.created_at,
            });
          }
        }
        if (turnsFound.length > 0) {
          setTurns(turnsFound);
          const corroborated = turnsFound.filter((t) =>
            classifyTribunalVerdict(t.verdict) === 'corroborated'
          ).length;
          setQuorumPercent((corroborated / turnsFound.length) * 100);
          setCurrentPhase(5);
        }
      })
      .catch(() => {});
  return () => {
      live = false;
    };
  }, [sessionId]);

  // Chamber seats aligned with Kubona's 4 Epistemic Collective Roles.
  // Statements, votes, and quorum come exclusively from live tribunal turns.
  const personas: PersonaState[] = [
    {
      persona: {
        id: 'scout-01',
        name: 'Ansatz Scout',
        role: 'ansatz_scout',
        avatar_emoji: '🌌',
        badge_color: 'border-info-edge text-info-ink bg-info-wash',
        description: 'Proposes active space partitioning and low-depth variational quantum circuits.',
        thinking_horizon_seconds: 180,
      },
      statement: null,
      vote: 'pending',
      matchKeys: ['scout', 'ansatz', 'theorist'],
    },
    {
      persona: {
        id: 'critic-01',
        name: 'Disconfirmation Officer',
        role: 'disconfirmation_officer',
        avatar_emoji: '⚔️',
        badge_color: 'border-danger-edge text-danger-ink bg-danger-wash',
        description: 'Red-teams claims against classical anchors, probes barren plateaus, enforces realism.',
        thinking_horizon_seconds: 240,
      },
      statement: null,
      vote: 'pending',
      matchKeys: ['disconfirmation', 'critic', 'falsif', 'officer'],
    },
    {
      persona: {
        id: 'auditor-01',
        name: 'Device Auditor',
        role: 'device_auditor',
        avatar_emoji: '⚖️',
        badge_color: 'border-warning-edge text-warning-ink bg-warning-wash',
        description: 'Audits hardware noise models, canary probe fidelity, and shot-budget financial caps.',
        thinking_horizon_seconds: 120,
      },
      statement: null,
      vote: 'pending',
      matchKeys: ['device', 'auditor', 'hardware', 'anchor'],
    },
    {
      persona: {
        id: 'scribe-01',
        name: 'Epistemic Scribe',
        role: 'epistemic_scribe',
        avatar_emoji: '📐',
        badge_color: 'border-success-edge text-success-ink bg-success-wash',
        description: 'Synthesizes supermajority consensus, collapses credibility wavefunctions, mints AP2 proposal.',
        thinking_horizon_seconds: 360,
      },
      statement: null,
      vote: 'pending',
      matchKeys: ['scribe', 'prover', 'lean', 'epistemic'],
    },
  ];

  const voteForVerdict = (verdict: string): PersonaState['vote'] => {
    const c = classifyTribunalVerdict(verdict);
    return c === 'abstain' ? 'abstain' : c;
  };

  // Fill seats from live turns only. No turn, no statement — ever.
  const filledSeats: PersonaState[] = personas.map((seat) => {
    const turn = turns?.find((t) =>
      seat.matchKeys.some((k) => `${t.role} ${t.name}`.toLowerCase().includes(k))
    );
    if (!turn) return seat;
    return { ...seat, statement: turn.content, vote: voteForVerdict(turn.verdict) };
  });

  const phases = [
    { num: 1, label: 'Proposal Submission', desc: 'Hypothesis tuple H published' },
    { num: 2, label: 'Adversarial Challenge', desc: 'Barren plateau & counterexample stress' },
    { num: 3, label: 'Formal Verification', desc: 'Lean 4 comparator check (reported per live run)' },
    { num: 4, label: 'Analytical Anchor Audit', desc: 'Session classical anchor bounds verification' },
    { num: 5, label: 'Quorum Voting', desc: 'Supermajority consensus (>= 75%)' },
  ];

  const handleRunDeliberation = async () => {
    if (isSimulating) return;
    if (!sessionId) {
      setDelibError('No active session: open or create a session before convening.');
      return;
    }
    setIsSimulating(true);
    setDelibError(null);
    setCommittedReceipt(null);
    setTurns([]);
    setQuorumPercent(null);
    setCurrentPhase(1);
    try {
      // G-06: stream live per-role turns via SSE so each specialist seat
      // updates progressively as it completes (never a blind 65s hang).
      const liveTurns: TribunalTurn[] = [];
      const res = await streamTribunal(
        sessionId,
        topic.trim() || `${effectiveTarget} ground state`,
        {
          onStart: () => {
            setCurrentPhase(1);
          },
          onTurn: (turn) => {
            liveTurns.push(turn);
            setTurns([...liveTurns]);
            setCurrentPhase(Math.min(4, liveTurns.length + 1));
          },
        },
      );
      if (res == null) {
        if (liveTurns.length === 0) {
          setTurns(null);
          setCurrentPhase(0);
        }
        setDelibError('Tribunal unreachable (transport failure) — nothing deliberated, nothing recorded.');
      } else if (res?.tribunal?.turns?.length) {
        setTurns(res.tribunal.turns);
        setPraMeta(extractPraMeta(res.tribunal));
        const corroborated = res.tribunal.turns.filter((t) =>
          classifyTribunalVerdict(t.verdict) === 'corroborated'
        ).length;
        setQuorumPercent((corroborated / res.tribunal.turns.length) * 100);
        setCurrentPhase(5);
      } else if (liveTurns.length > 0) {
        const corroborated = liveTurns.filter((t) =>
          classifyTribunalVerdict(t.verdict) === 'corroborated'
        ).length;
        setQuorumPercent((corroborated / liveTurns.length) * 100);
        setCurrentPhase(5);
      } else {
        setTurns(null);
        setCurrentPhase(0);
        setDelibError('Tribunal returned no turns — nothing deliberated, nothing recorded.');
      }
    } catch (err) {
      setDelibError(err instanceof Error ? err.message : 'Tribunal call failed.');
    } finally {
      setIsSimulating(false);
    }
  };

  // U2-b: formulate campaign state from the deliberation (same quorum
  // bar as commit — formulation follows consensus, never contest).
  // synthesizeCampaign returns null on refusal and throws only on
  // transport failure — the notice names which happened.
  const handleSynthesizeCampaign = async () => {
    if (!sessionId) {
      setSynthNotice('No active session: open or create a session before synthesizing.');
      return;
    }
    setIsSynthesizing(true);
    setSynthNotice(null);
    try {
      const state = await synthesizeCampaign(sessionId, topic.trim() || `${effectiveTarget} ground state`);
      if (!state) {
        setSynthNotice('Synthesis refused or failed — campaign unchanged, nothing recorded.');
        return;
      }
      setSynthNotice(`Campaign synthesized from deliberation — ledger-sealed server-side.`);
      if (onCampaignSynthesized) onCampaignSynthesized(state);
    } catch (err) {
      setSynthNotice(err instanceof Error ? err.message : 'Synthesis call failed — campaign unchanged.');
    } finally {
      setIsSynthesizing(false);
    }
  };

  // Short typed acknowledgement for the ledger commit: the leading 8 of
  // the bound session id, falling back to the hypothesis id when unbound.
  // 2dp money rule N/A here — no dollar figure is rendered on this gate.
  const commitRequireText = (sessionId || '').trim()
    ? sessionId.trim().slice(0, 8)
    : effectiveHypothesisId;

  const handleCommitLedger = async () => {
    if (!sessionId) {
      setCommitError('No active session: open or create a session before committing.');
      return;
    }
    setIsCommitting(true);
    setCommitError(null);
    try {
      // Authenticated bridge helper (authHeaders inside) — no raw fetch.
      // Surfaces the backend refusal body; throws only on transport.
      const res = await appendLedgerEvent(sessionId, 'tribunal_commit', {
        hypothesis_id: effectiveHypothesisId,
        target_system: effectiveTarget,
        quorum_percent: quorumPercent,
      });
      if (!res.ok) {
        // Stay open: the refusal renders in the dialog error slot.
        setCommitError(res.error || 'ledger refused the commit');
        return;
      }
      setCommittedReceipt(res.record_hash as string);
      setCommitOpen(false);
      setCommitError(null);
      if (onCommitToLedger) {
        onCommitToLedger({
          receipt_hash: res.record_hash,
          event_id: res.event_id,
          hypothesis_id: effectiveHypothesisId,
          target_system: effectiveTarget,
          quorum_percent: quorumPercent,
          timestamp: new Date().toISOString(),
        });
      }
    } catch (err) {
      setCommitError(err instanceof Error ? err.message : String(err));
    } finally {
      setIsCommitting(false);
    }
  };

  const handleResumeDeliberation = async () => {
    if (isSimulating || !sessionId || !turns || turns.length === 0) return;
    setIsSimulating(true);
    setDelibError(null);
    setCurrentPhase(2);
    try {
      const bundle = {
        version: 1,
        obligation_id: `ob-${effectiveHypothesisId}`,
        target: effectiveTarget,
        molecule: effectiveTarget,
        turns,
        synthesis: turns[turns.length - 1]?.content ?? '',
        consensus_passed: (quorumPercent ?? 0) >= 75,
      };
      const basePrompt = topic.trim() || `Continue deliberation on ${effectiveTarget}`;
      const prompt = rebuttal.trim() ? `${basePrompt}\n\nRebuttal / new evidence: ${rebuttal.trim()}` : basePrompt;
      const res = await resumeTribunal(sessionId, prompt, bundle);
      if (!res) {
        setDelibError('Tribunal resume unavailable: check backend connectivity.');
      } else if ('error' in res) {
        setDelibError(res.error);
      } else if (res.tribunal?.turns) {
        setTurns(res.tribunal.turns);
        const corroborated = res.tribunal.turns.filter((t) => classifyTribunalVerdict(t.verdict) === 'corroborated').length;
        setQuorumPercent(res.tribunal.turns.length > 0 ? (corroborated / res.tribunal.turns.length) * 100 : null);
        setCurrentPhase(5);
        if (res.campaign && onCampaignSynthesized) onCampaignSynthesized(res.campaign);
      }
    } catch (err) {
      setDelibError(err instanceof Error ? err.message : String(err));
    } finally {
      setIsSimulating(false);
    }
  };

  const roundOf = (turn: TribunalTurn, index: number) =>
    typeof turn.round === 'number' && turn.round > 0 ? turn.round : Math.floor(index / 4) + 1;
  const rounds = Array.from(new Set((turns ?? []).map((turn, index) => roundOf(turn, index)))).sort((a, b) => a - b);
  const roundTurns = (turns ?? []).filter((turn, index) => roundFilter === 'all' || roundOf(turn, index) === roundFilter);
  const displayTurns = personaOnly ? roundTurns.reduce<TribunalTurn[]>((acc, turn) => {
    const exists = acc.findIndex((t) => t.role === turn.role);
    if (exists >= 0) acc[exists] = turn; else acc.push(turn);
    return acc;
  }, []) : roundTurns;

  const scoutTurn = turns?.find((t) => t.role.toLowerCase().includes('scout'));
  const criticTurn = turns?.find((t) => t.role.toLowerCase().includes('disconfirmation'));
  const scoutModelKey = scoutTurn?.llm?.model ? `${scoutTurn.llm.provider ?? ''}:${scoutTurn.llm.model}` : '';
  const criticModelKey = criticTurn?.llm?.model ? `${criticTurn.llm.provider ?? ''}:${criticTurn.llm.model}` : '';
  const monoModelWarning = Boolean(scoutModelKey && criticModelKey && scoutModelKey === criticModelKey);

  return (
    <div className="space-y-6">
      {/* Header & Chamber Overview */}
      <div className="bg-surface border border-border rounded-row p-5 flex flex-col md:flex-row md:items-center justify-between gap-4">
        <div>
          <div className="flex items-center gap-2 mb-1">
            <span className="p-1.5 rounded-control-compact bg-soft-indigo-wash text-accent-ink border border-soft-indigo-edge">
              <Scale className="w-5 h-5" />
            </span>
            <h2 className="text-title-small font-bold text-text tracking-wide">
              Epistemic Tribunal Room & Swarm Deliberation
            </h2>
            <span className={`text-[12px] font-mono uppercase whitespace-nowrap shrink-0 px-2 py-0.5 rounded-capsule border ${
              isSimulating
                ? 'bg-info-wash border-info-edge text-info-ink animate-pulse'
                : turns
                  ? 'bg-success-wash border-success-edge text-success-ink'
                  : 'bg-tile border-border text-muted'
            }`}>
              {isSimulating ? 'Deliberating…' : turns ? 'Chamber Live' : 'Chamber Idle'}
            </span>
          </div>
          <p className="text-label text-muted">
            Adversarial multi-agent deliberation chamber evaluating candidate discoveries under formal Lean 4 axioms,
            quantum advantage realism, and calibrated supermajority consensus.
          </p>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          {sessionHypotheses.length > 0 && (
            <select
              aria-label="Session hypothesis"
              value={selectedHypId}
              onChange={(e) => {
                const hid = e.target.value;
                setSelectedHypId(hid);
                const found = sessionHypotheses.find((h) => h.id === hid);
                if (found?.statement) setTopic(found.statement);
              }}
              className="rounded-control-compact bg-field border border-border px-2 py-1.5 text-caption text-text max-w-[260px]"
            >
              {sessionHypotheses.map((h) => (
                <option key={h.id} value={h.id} className="bg-surface text-text">
                  {h.id}: {h.statement.slice(0, 48)}
                </option>
              ))}
            </select>
          )}
          <Button
            onClick={handleRunDeliberation}
            disabled={isSimulating}
            className="flex items-center gap-1.5 px-3 py-1.5 rounded-control-compact bg-tile hover:bg-fill-hover text-label text-text border border-border transition"
          >
            {isSimulating ? (
              <>
                <RotateCcw className="w-3.5 h-3.5 animate-spin text-info-ink" />
                <span>Deliberating...</span>
              </>
            ) : (
              <>
                <Play className="w-3.5 h-3.5 text-info-ink" />
                <span>Rerun Tribunal</span>
              </>
            )}
          </Button>

          {turns && turns.length > 0 && (
            <div className="flex w-full flex-col gap-1.5">
              <TextArea
                label="Rebuttal / new evidence (optional)"
                value={rebuttal}
                onChange={(e) => setRebuttal(e.target.value)}
                rows={2}
                placeholder="Answer a specific objection or cite new evidence before resuming…"
              />
              <Button
                type="button"
                onClick={() => void handleResumeDeliberation()}
                disabled={isSimulating || !sessionId}
                className="flex items-center gap-1.5 px-3 py-1.5 rounded-control-compact bg-info-wash hover:opacity-90 text-label text-info-ink border border-info-edge transition disabled:opacity-50 self-start"
              >
                <Sparkles className="w-3.5 h-3.5" />
                <span>Resume Deliberation</span>
              </Button>
            </div>
          )}

          <Button
            onClick={() => {
              if (!sessionId) {
                setCommitError('No active session: open or create a session before committing.');
                return;
              }
              setCommitError(null);
              setCommitOpen(true);
            }}
            disabled={quorumPercent == null || quorumPercent < 75.0 || committedReceipt !== null || isCommitting}
            className={`flex items-center gap-1.5 px-3.5 py-1.5 rounded-control-compact text-label font-semibold border transition ${
              committedReceipt
                ? 'bg-success-wash text-success-ink border-success-edge cursor-default'
                : quorumPercent != null && quorumPercent >= 75.0
                ? 'bg-accent hover:bg-lit text-on-accent border-accent-edge shadow-sm'
                : 'bg-tile text-faint border-border cursor-not-allowed'
            }`}
          >
            <FileCheck className="w-4 h-4" />
            <span>{committedReceipt ? 'Committed to Ledger' : isCommitting ? 'Committing…' : 'Commit Discovery to Merkle Ledger'}</span>
          </Button>

          {/* U2-b: formulate campaign state from the deliberation. Same
              quorum bar as commit — formulation follows consensus. */}
          <Button
            onClick={handleSynthesizeCampaign}
            disabled={quorumPercent == null || quorumPercent < 75.0 || isSynthesizing}
            title={quorumPercent == null || quorumPercent < 75.0 ? 'Needs supermajority consensus (≥ 75%) first' : 'Formulate campaign state from this deliberation'}
            className={`flex items-center gap-1.5 px-3.5 py-1.5 rounded-control-compact text-label font-semibold border transition ${
              quorumPercent != null && quorumPercent >= 75.0
                ? 'bg-accent hover:bg-lit text-on-accent border-accent-edge shadow-sm'
                : 'bg-tile text-faint border-border cursor-not-allowed'
            }`}
          >
            <Sparkles className="w-4 h-4" />
            <span>{isSynthesizing ? 'Synthesizing…' : 'Synthesize Campaign'}</span>
          </Button>
        </div>
      </div>
      {synthNotice && (
        <div className="rounded-row border border-info-edge bg-info-wash px-4 py-2 text-label text-info-ink" role="status">
          {synthNotice}
        </div>
      )}
      {monoModelWarning && (
        <div className="rounded-row border border-warning-edge bg-warning-wash px-4 py-2 text-caption text-warning-ink flex items-center gap-2" role="status">
          <AlertTriangle className="w-4 h-4 shrink-0" />
          <span>
            Mono-model deliberation advisory: Ansatz Scout and Disconfirmation Officer both ran on <code className="font-mono">{scoutModelKey}</code>. Assign distinct models in Sovereign Settings for independent adversarial scrutiny.
          </span>
        </div>
      )}

      {/* 5-Phase Tribunal Protocol Progression */}
      <div className="bg-tile border border-border rounded-row p-4">
        <div className="text-label font-mono text-muted uppercase tracking-wider mb-3">
          Tribunal Phase Progression Protocol (Axis B)
        </div>
        <div className="grid grid-cols-1 md:grid-cols-5 gap-3">
          {phases.map((p) => {
            const isDone = currentPhase > p.num || (currentPhase === p.num && !isSimulating && Array.isArray(turns) && turns.length > 0);
            const isCurrent = currentPhase === p.num && isSimulating;
            return (
              <div
                key={p.num}
                className={`p-3 rounded-control-compact border transition ${
                  isCurrent
                    ? 'bg-soft-indigo-wash border-accent-edge shadow-sm'
                    : isDone
                    ? 'bg-surface border-success-edge'
                    : 'bg-surface border-border opacity-60'
                }`}
              >
                <div className="flex items-center justify-between mb-1">
                  <span className="text-[12px] font-mono text-muted">Phase {p.num}</span>
                  {isDone ? (
                    <CheckCircle2 className="w-3.5 h-3.5 text-success-ink" />
                  ) : isCurrent ? (
                    <Sparkles className="w-3.5 h-3.5 text-accent-ink animate-pulse" />
                  ) : (
                    <span className="w-2 h-2 rounded-capsule bg-faint" />
                  )}
                </div>
                <div className="text-label font-bold text-text mb-0.5">{p.label}</div>
                <div className="text-[12px] text-muted leading-tight">{p.desc}</div>
              </div>
            );
          })}
        </div>
      </div>

      {/* Active Candidate Hypothesis Card */}
      <div className="bg-surface border border-border rounded-row p-4">
        <div className="flex flex-wrap items-center justify-between gap-2 mb-2">
          <div className="flex items-center gap-2">
            <span className="text-label font-mono px-2 py-0.5 rounded-chip bg-info-wash text-info-ink border border-info-edge">
              {effectiveHypothesisId}
            </span>
            <span className="text-label font-semibold text-text">Target: {effectiveTarget}</span>
          </div>
          <div className="flex items-center gap-3 text-label text-muted font-mono">
            <span>{turns ? `${turns.length} live turns` : 'no deliberation yet'}</span>
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-2 mb-2">
          <input
            value={topic}
            onChange={(e) => setTopic(e.target.value)}
            aria-label="Deliberation topic"
            placeholder="Deliberation topic…"
            maxLength={200}
            className="flex-1 min-w-[220px] px-3 py-1.5 rounded-control-compact bg-field border border-border text-label text-text font-mono focus:outline-none focus:border-accent-edge"
          />
        </div>
        {delibError && (
          <div className="p-3 bg-danger-wash border border-danger-edge rounded-row flex items-center gap-2 mb-2">
            <AlertTriangle className="w-4 h-4 text-danger-ink shrink-0" />
            <span className="text-label text-danger-ink"><strong>Deliberation failed:</strong> {delibError} Nothing was recorded.</span>
          </div>
        )}

        {turns ? (
          <div className="bg-tile border border-border rounded-control-compact p-3 font-mono text-label text-label-secondary" data-testid="tribunal-transcript">
            <div className="text-muted mb-1">Deliberation record ({turns.length} turns):</div>
            <div className="mb-2 flex flex-wrap items-center justify-end gap-1.5 text-caption">
              <label className="flex items-center gap-1 text-muted">
                Round
                <Select
                  label="Tribunal round"
                  hideLabel
                  value={roundFilter === 'all' ? 'all' : String(roundFilter)}
                  onChange={(e) => setRoundFilter(e.target.value === 'all' ? 'all' : Number(e.target.value))}
                  options={[
                    { value: 'all', label: `all (${rounds.length})` },
                    ...rounds.map((r) => ({ value: String(r), label: `round ${r}` })),
                  ]}
                />
              </label>
              <Button type="button" aria-pressed={personaOnly} onClick={() => setPersonaOnly(true)} className={`rounded-chip border px-2 py-0.5 ${personaOnly ? 'bg-accent text-on-accent border-accent-edge' : 'border-border text-label-secondary'}`}>Latest per persona</Button>
              <Button type="button" aria-pressed={!personaOnly} onClick={() => setPersonaOnly(false)} className={`rounded-chip border px-2 py-0.5 ${!personaOnly ? 'bg-accent text-on-accent border-accent-edge' : 'border-border text-label-secondary'}`}>Full transcript</Button>
            </div>
            {displayTurns.map((t, i) => {
              const expanded = expandedTurns.has(i);
              const long = t.content.length > 260;
              return (
                <div key={i} className="py-1 border-t border-border first:border-0 space-y-0.5">
                  <span className="text-info-ink">[{t.role}]</span>
                  <MathText
                    text={expanded || !long ? t.content : `${t.content.slice(0, 260)}…`}
                    className="text-label-secondary font-sans"
                  />
                  {long && (
                    <Button
                      type="button"
                      size="compact"
                      variant="ghost"
                      aria-expanded={expanded}
                      onClick={() => setExpandedTurns((prev) => {
                        const next = new Set(prev);
                        if (next.has(i)) next.delete(i); else next.add(i);
                        return next;
                      })}
                    >
                      {expanded ? 'Show less' : 'Show full turn'}
                    </Button>
                  )}
                </div>
              );
            })}
          </div>
        ) : (
          <div className="bg-tile border border-border rounded-control-compact p-3 font-mono text-label text-faint">
            No deliberation record — convene the tribunal to fill this chamber.
          </div>
        )}
      </div>

      {/* Quorum Consensus Gauge */}
      <div className="bg-surface border border-border rounded-row p-4 flex flex-col md:flex-row md:items-center justify-between gap-4">
        <div className="space-y-1">
          <div className="text-label font-mono text-muted uppercase tracking-wider">
            Supermajority Quorum Consensus
          </div>
          <div className="flex items-center gap-3">
            <span className="text-title-large font-bold font-mono text-success-ink">{quorumPercent != null ? `${quorumPercent.toFixed(1)}%` : '—'}</span>
            <span className="text-label text-muted">
              (Supermajority threshold: 75.0% required to commit discovery to Merkle ledger)
            </span>
          </div>
        </div>

        <div
          className="w-full md:w-64 bg-tile rounded-capsule h-3 overflow-hidden border border-border"
          role="progressbar"
          aria-label="Tribunal quorum consensus"
          aria-valuenow={quorumPercent != null ? Math.round(quorumPercent * 10) / 10 : 0}
          aria-valuemin={0}
          aria-valuemax={100}
        >
          <div
            className="bg-success h-full rounded-capsule transition-[color,background-color,border-color,box-shadow,opacity,transform,filter] duration-500"
            style={{ width: `${quorumPercent != null ? Math.min(quorumPercent, 100) : 0}%` }}
          />
        </div>
      </div>

      {commitOpen && (
        <ConfirmDialog
          open
          title="Commit discovery to Merkle ledger?"
          body={
            <span>
              Seal hypothesis <strong className="font-mono text-text">{effectiveHypothesisId}</strong> for target{' '}
              <strong className="text-text">{effectiveTarget}</strong> at quorum{' '}
              {quorumPercent != null ? `${quorumPercent.toFixed(1)}%` : '—'} (session{' '}
              <code className="font-mono">{commitRequireText}</code>). Ledger-sealed and irreversible.
            </span>
          }
          requireText={commitRequireText}
          confirmLabel="Commit to ledger"
          danger
          busy={isCommitting}
          error={commitError}
          onConfirm={() => void handleCommitLedger()}
          onCancel={() => {
            if (isCommitting) return;
            setCommitOpen(false);
            setCommitError(null);
          }}
        />
      )}

      {/* Committed Receipt Notice */}
      {committedReceipt && (
        <div className="p-3.5 bg-success-wash border border-success-edge rounded-row flex items-center justify-between gap-2">
          <div className="flex items-center gap-2 text-label text-success-ink">
            <CheckCircle2 className="w-4 h-4 text-success-ink shrink-0" />
            <span>
              <strong>Discovery Committed to Merkle Ledger:</strong> Receipt SHA256:{' '}
              <code className="font-mono text-text">{committedReceipt}</code>
            </span>
          </div>
          <span className="text-[12px] font-mono uppercase px-2 py-0.5 rounded-chip bg-surface text-success-ink border border-success-edge">
            Quorum-sealed · server receipt
          </span>
        </div>
      )}

      {/* Commit Failure Notice (only when the gate dialog is closed —
          while open, the refusal lives in the dialog error slot) */}
      {commitError && !committedReceipt && !commitOpen && (
        <div className="p-3.5 bg-danger-wash border border-danger-edge rounded-row flex items-center gap-2">
          <AlertTriangle className="w-4 h-4 text-danger-ink shrink-0" />
          <span className="text-label text-danger-ink">
            <strong>Ledger commit failed:</strong> {commitError} Nothing was recorded.
          </span>
        </div>
      )}

      {/* PRA-06 Process Traces & PRA-12 Debate Consensus / Stop Reason */}
      {praMeta && (
        <div
          data-testid="tribunal-pra-traces"
          className="rounded-row border border-border bg-surface p-3.5 space-y-2 text-label"
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="font-semibold text-text">Process Supervision &amp; Debate Consensus (PRA-06 / PRA-12)</span>
            <div className="flex flex-wrap items-center gap-1.5 font-mono text-[12px]">
              {praMeta.debateConsensus && (
                <span className="px-2 py-0.5 rounded-chip border border-info-edge bg-info-wash text-info-ink">
                  consensus: {praMeta.debateConsensus}
                </span>
              )}
              {praMeta.debateStopReason && (
                <span className="px-2 py-0.5 rounded-chip border border-border bg-tile text-muted">
                  stop: {praMeta.debateStopReason}
                </span>
              )}
            </div>
          </div>
          {praMeta.processTraces && praMeta.processTraces.length > 0 && (
            <ul className="space-y-1 text-[12px] font-mono text-label-secondary">
              {praMeta.processTraces.map((tr, idx) => (
                <li key={`trace-${idx}`} className="flex items-start justify-between gap-2 border-t border-border pt-1">
                  <span>{tr.step || `Step ${idx + 1}`}{tr.rationale ? ` — ${tr.rationale}` : ''}</span>
                  {typeof tr.score === 'number' && (
                    <span className="shrink-0 text-info-ink">{tr.score.toFixed(2)}</span>
                  )}
                </li>
              ))}
            </ul>
          )}
        </div>
      )}

      {/* The Deliberation Grid: chamber seats, live turns only */}
      <div className="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-4">
        {filledSeats.map((item) => (
          <div
            key={item.persona.id}
            className="bg-surface border border-border hover:border-border-strong transition rounded-row p-4 flex flex-col justify-between"
          >
            <div>
              {/* Persona Header */}
              <div className="flex items-center justify-between mb-2">
                <div className="flex items-center gap-2">
                  <span className="text-title-small">{item.persona.avatar_emoji}</span>
                  <div>
                    <h3 className="text-label font-bold text-text leading-tight">{item.persona.name}</h3>
                    <span className="text-[12px] font-mono text-faint">{item.persona.role}</span>
                  </div>
                </div>
                <span
                  className={`text-[12px] font-mono uppercase px-2 py-0.5 rounded-chip border ${
                    item.vote === 'corroborated'
                      ? 'border-success-edge text-success-ink bg-success-wash'
                      : item.vote === 'pending'
                        ? 'border-border text-muted bg-tile'
                        : 'border-danger-edge text-danger-ink bg-danger-wash'
                  }`}
                >
                  {item.vote}
                </span>
              </div>

              {/* Seat statement: live turn content, or an honest empty seat */}
              <div className="p-2.5 rounded-control-compact bg-tile border border-border text-label text-label-secondary leading-relaxed my-2 overflow-x-auto">
                {item.statement ? (
                  <MathText text={item.statement} />
                ) : (
                  <span className="text-faint font-mono">— awaiting deliberation</span>
                )}
              </div>
            </div>

            {/* Seat footer */}
            <div className="pt-2 border-t border-border flex items-center justify-between text-[12px] font-mono text-muted">
              <div className="flex items-center gap-1">
                <span>{item.statement ? 'live turn' : 'seat empty'}</span>
              </div>
              <div className="text-faint truncate max-w-[120px]">{item.persona.id}</div>
            </div>
          </div>
        ))}
      </div>
    </div>
  );
}
