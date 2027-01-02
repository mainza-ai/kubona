'use client';

import React, { useEffect, useMemo, useRef, useState } from 'react';
import { Crosshair, Link2 } from 'lucide-react';
import type { Need } from '@/types';
import { isLiveNeed, needSentence, remedyFor } from '@/lib/need';
import { Chart } from '@/components/data/LazyChart';
import { Button } from '@/components/ui/Button';
import { Badge } from '@/components/ui/Badge';
import { Checkbox, Field } from '@/components/ui/Forms';
import { LoopPartsLane } from './LoopPartsLane';
import { RenderBoundary } from './RenderBoundary';
import { ProvenanceBadge } from '@/components/common/ProvenanceBadge';
import {
  AskReceiptBanner,
  ConfirmCard,
  type AskReceipt,
  type ConfirmGateConfig,
} from './ConfirmCard';
import {
  comparisonCsv,
  validateManualOverrideValue,
  type WorkbenchComparisonData,
  type WorkbenchFactSource,
  type WorkbenchObject,
} from './workbench-model';

function formatSourceChipLabel(label: string): string {
  if (label.length <= 32) return label;
  const colonIdx = label.lastIndexOf(':');
  if (colonIdx > 0 && colonIdx < label.length - 8) {
    return `${label.slice(0, colonIdx + 9)}…`;
  }
  return `${label.slice(0, 22)}…${label.slice(-6)}`;
}

export function CardFailureCard({ object, onRetry }: { object: WorkbenchObject; onRetry: () => void }) {
  return (
    <article
      className="k-workbench-card k-workbench-card-failed"
      data-kind={object.kind}
      data-testid="card-boundary-fallback"
      role="status"
      style={{ left: object.position.x, top: object.position.y, width: object.size.width }}
    >
      <header>
        <Badge tone="neutral">{object.label}</Badge>
        <h3>{object.title}</h3>
      </header>
      <p>This card could not render. Its record is intact and the rest of the canvas is unaffected.</p>
      <button type="button" className="k-workbench-need-remedy" onClick={onRetry}>Retry</button>
    </article>
  );
}

export function WorkCard({
  object,
  arriving = false,
  explicitSize,
  overview = false,
  selected,
  selectedCount = 0,
  isDragging = false,
  isLinkSource = false,
  assignedAreaTitle,
  isAssignedToActiveArea = false,
  cardOverrides,
  onUpdateOverride,
  onHoverChange,
  onMeasure,
  onSelect,
  onFocusCard,
  onStartLink,
  onRemoveCard,
  onAskCard,
  onNeedRemedy,
  onFactSource,
  onMakePlanTasks,
  onOpenPlanTasks,
  planTaskBusy = false,
  onToggleAreaAssign,
  onPointerDown,
  onPointerMove,
  onPointerUp,
  onResizePointerDown,
  onResizePointerMove,
  onResizePointerUp,
  onOpen,
  taskStatus,
  approvalReady = false,
  confirmGate = null,
  gateReceipt = null,
  onGateSettled,
  approvalReceipt = null,
  approvalError = null,
  onTaskStatus,
  onRemoveStale,
  onCloseApproval,
  onNudge,
}: {
  object: WorkbenchObject;
  arriving?: boolean;
  explicitSize: boolean;
  overview?: boolean;
  selected: boolean;
  selectedCount?: number;
  isDragging?: boolean;
  isLinkSource?: boolean;
  assignedAreaTitle?: string;
  isAssignedToActiveArea?: boolean;
  cardOverrides?: Record<string, unknown>;
  onUpdateOverride?: (cellKey: string, nextValue: string | null) => void;
  onHoverChange: (hovering: boolean) => void;
  onMeasure: (id: string, width: number, height: number, tier?: 'standard' | 'overview') => void;
  onSelect: (additive: boolean) => void;
  onFocusCard: () => void;
  onStartLink: () => void;
  onRemoveCard: () => void;
  onAskCard?: () => void;
  onNeedRemedy?: (need: Need) => void;
  onFactSource?: (from: WorkbenchFactSource) => void;
  onMakePlanTasks?: (object: WorkbenchObject) => void;
  onOpenPlanTasks?: (object: WorkbenchObject) => void;
  planTaskBusy?: boolean;
  onToggleAreaAssign?: () => void;
  onPointerDown: (event: React.PointerEvent<HTMLElement>) => void;
  onPointerMove: (event: React.PointerEvent<HTMLElement>) => void;
  onPointerUp: () => void;
  onResizePointerDown: (event: React.PointerEvent<HTMLElement>) => void;
  onResizePointerMove: (event: React.PointerEvent<HTMLElement>) => void;
  onResizePointerUp: () => void;
  onOpen?: () => void;
  taskStatus?: string;
  approvalReady?: boolean;
  confirmGate?: ConfirmGateConfig | null;
  gateReceipt?: AskReceipt | null;
  onGateSettled?: (receipt: AskReceipt) => void;
  approvalReceipt?: AskReceipt | null;
  approvalError?: string | null;
  onTaskStatus?: () => void;
  onRemoveStale?: () => void;
  onCloseApproval?: () => void;
  onNudge: (dx: number, dy: number) => void;
}) {
  const cardRef = useRef<HTMLElement>(null);
  const [factsExpanded, setFactsExpanded] = useState(false);
  const [runsExpanded, setRunsExpanded] = useState(false);
  const [pointerInside, setPointerInside] = useState(false);
  const [focusInside, setFocusInside] = useState(false);
  const [onScreen, setOnScreen] = useState(true);
  useEffect(() => {
    const node = cardRef.current;
    if (!node || typeof IntersectionObserver !== 'function') return;
    const observer = new IntersectionObserver((entries) => {
      const entry = entries[0];
      if (entry) setOnScreen(entry.isIntersecting);
    });
    observer.observe(node);
    return () => observer.disconnect();
  }, []);
  const showQuickHandles = !isDragging && (pointerInside || focusInside || isLinkSource);

  useEffect(() => {
    const node = cardRef.current;
    if (!node || typeof ResizeObserver === 'undefined') return;
    const observer = new ResizeObserver((entries) => {
      const rect = entries[0]?.contentRect;
      if (!rect) return;
      onMeasure(
        object.id,
        rect.width,
        Math.max(node.offsetHeight, node.scrollHeight, rect.height),
        overview ? 'overview' : 'standard',
      );
    });
    observer.observe(node);
    return () => observer.disconnect();
  }, [object.id, overview, onMeasure]);

  const maxCollapsedFacts = 6;
  const visibleFacts = factsExpanded || object.facts.length <= maxCollapsedFacts
    ? object.facts
    : object.facts.slice(0, maxCollapsedFacts);
  const hiddenFactsCount = object.facts.length - visibleFacts.length;
  // C2: declared tone or a typed need, never a word matched in free text.
  const contested = object.meta?.callout?.tone === 'contested' || Boolean(object.meta?.need);

  return (
    <article
      ref={cardRef}
      className="k-workbench-card"
      data-kind={object.kind}
      data-provenance={object.provenance ?? 'catalog'}
      data-contested={contested ? 'true' : undefined}
      data-selected={selected ? 'true' : undefined}
      data-held={isDragging ? 'true' : undefined}
      data-link-source={isLinkSource ? 'true' : undefined}
      data-arrival={arriving ? 'true' : undefined}
      style={{
        left: object.position.x,
        top: object.position.y,
        width: object.size.width,
        ...(explicitSize
          ? { height: object.size.height }
          : object.chart && !overview
            ? { minHeight: Math.min(object.size.height, 256) }
            : {}),
      }}
      tabIndex={0}
      aria-label={`${object.label}: ${object.title}`}
      onPointerEnter={() => {
        setPointerInside(true);
        onHoverChange(true);
      }}
      onPointerLeave={() => {
        setPointerInside(false);
        onHoverChange(false);
      }}
      onFocus={() => setFocusInside(true)}
      onBlur={(event) => {
        if (!event.currentTarget.contains(event.relatedTarget as Node | null)) {
          setFocusInside(false);
        }
      }}
      onClick={(event) => onSelect(Boolean(event?.metaKey || event?.ctrlKey || event?.shiftKey))}
      onKeyDown={(event) => {
        const step = event.shiftKey ? 50 : 10;
        const moves: Record<string, [number, number]> = {
          ArrowLeft: [-step, 0], ArrowRight: [step, 0], ArrowUp: [0, -step], ArrowDown: [0, step],
        };
        const move = moves[event.key];
        if (move) {
          event.preventDefault();
          onNudge(move[0], move[1]);
        }
        if (event.key === ' ') {
          event.preventDefault();
          onSelect(event.metaKey || event.ctrlKey || event.shiftKey);
        }
        if (event.key === 'Enter' && onOpen) {
          event.preventDefault();
          onOpen();
        }
      }}
    >
      {selected && selectedCount === 1 && !isDragging && (
        <div
          className="k-workbench-node-toolbar"
          role="toolbar"
          aria-label={`${object.title} actions`}
          onClick={(event) => event.stopPropagation()}
          onPointerDown={(event) => event.stopPropagation()}
        >
          {onOpen && (
            <Button
              type="button"
              size="compact"
              className="k-workbench-open"
              onClick={onOpen}
            >
              {object.kind === 'approval' ? 'Review approval' : 'Open'}
            </Button>
          )}
          <Button type="button" variant="ghost" size="compact" onClick={onFocusCard} title="Center canvas on card">
            Focus
          </Button>
          <Button type="button" variant="ghost" size="compact" aria-pressed={isLinkSource} onClick={onStartLink} title="Connect link to another card">
            {isLinkSource ? 'Linking…' : 'Link'}
          </Button>
          {onToggleAreaAssign && (
            <Button type="button" variant="ghost" size="compact" onClick={onToggleAreaAssign}>
              {isAssignedToActiveArea ? 'Unassign' : 'Assign to area'}
            </Button>
          )}
          {onCloseApproval && approvalReady && !approvalReceipt && (
            <Button type="button" size="compact" data-testid="close-approval" onClick={onCloseApproval}>
              Close approval
            </Button>
          )}
          {onTaskStatus && (
            <Button type="button" variant="ghost" size="compact" onClick={onTaskStatus}>
              {taskStatus === 'done' ? 'Reopen task' : 'Mark done'}
            </Button>
          )}
          {onAskCard && (
            <Button type="button" variant="ghost" size="compact" onClick={onAskCard}>
              Ask
            </Button>
          )}
          <Button type="button" variant="ghost" size="compact" onClick={onRemoveCard} title="Remove card from canvas (records stay safe)">
            Remove
          </Button>
        </div>
      )}
      {showQuickHandles && !(selected && selectedCount === 1) && (
        <div
          className="k-workbench-hover-actions"
          onClick={(event) => event.stopPropagation()}
          onPointerDown={(event) => event.stopPropagation()}
        >
          <button
            type="button"
            className="k-workbench-hover-btn"
            aria-label={`Focus ${object.title}`}
            title="Focus card"
            onClick={onFocusCard}
          >
            <Crosshair size={13} />
          </button>
          {onOpen && (
            <button
              type="button"
              className="k-workbench-hover-btn"
              aria-label={`Open ${object.title}`}
              title="Open details"
              onClick={onOpen}
            >
              {object.kind === 'approval' ? 'Review' : 'Open'}
            </button>
          )}
        </div>
      )}
      {showQuickHandles && (
        <button
          type="button"
          className="k-workbench-link-handle"
          aria-label={`Connect link from ${object.title}`}
          title="Connect link from this card"
          onPointerDown={(event) => event.stopPropagation()}
          onClick={(event) => {
            event.stopPropagation();
            onStartLink();
          }}
        />
      )}
      <header
        className="k-workbench-drag"
        onPointerDown={onPointerDown}
        onPointerMove={onPointerMove}
        onPointerUp={onPointerUp}
        onPointerCancel={onPointerUp}
      >
        <Badge className="k-workbench-kind" tone={object.kind === 'chart' ? 'info' : 'neutral'}>{object.label}</Badge>
        {assignedAreaTitle !== undefined && <Badge tone="info">area · {assignedAreaTitle}</Badge>}
        <ProvenanceBadge kind={object.provenance ?? 'catalog'} />
        <h3>{object.title}</h3>
        <p>{object.detail}</p>
      </header>
      {object.meta?.hero && (
        <div className="k-workbench-hero" data-tone={object.meta.hero.tone ?? 'neutral'}>
          <strong data-metric>{object.meta.hero.value}</strong>
          <span>{object.meta.hero.label}</span>
        </div>
      )}
      {object.meta?.callout && (
        <div className="k-workbench-callout" data-tone={object.meta.callout.tone}>
          <span>{object.meta.callout.summary}</span>
        </div>
      )}
      {isLiveNeed(object.meta?.need) && (
        <div className="k-workbench-need" data-need={object.meta.need.kind} role="note">
          <span>{needSentence(object.meta.need)}</span>
          {onNeedRemedy && remedyFor(object.meta.need.kind) && (
            <button
              type="button"
              className="k-workbench-need-remedy"
              onClick={(event) => {
                event.stopPropagation();
                if (object.meta?.need) onNeedRemedy(object.meta.need);
              }}
              onPointerDown={(event) => event.stopPropagation()}
            >
              {remedyFor(object.meta.need.kind)!.label}
            </button>
          )}
        </div>
      )}
      {object.kind === 'agent_run' && object.ref?.domain === 'loop' && (
        <LoopPartsLane loopId={object.ref.id} live={object.meta?.activeFlow === true} />
      )}
      {object.meta?.pending && (
        <div className="k-workbench-pending" data-live={onScreen ? 'true' : 'false'} role="status">
          <span className="k-workbench-pending-dot" aria-hidden="true" />
          <span>{object.meta.pending.label}</span>
        </div>
      )}
      {object.kind === 'plan' && (
        <div className="k-plan-actions">
          {object.meta?.plan?.taskIds?.length ? (
            <button
              type="button"
              data-testid="plan-open-tasks"
              className="k-workbench-need-remedy"
              onClick={(event) => {
                event.stopPropagation();
                onOpenPlanTasks?.(object);
              }}
              onPointerDown={(event) => event.stopPropagation()}
            >
              Open in Tasks
            </button>
          ) : (
            <button
              type="button"
              data-testid="plan-make-tasks"
              className="k-workbench-need-remedy"
              disabled={planTaskBusy || !onMakePlanTasks}
              onClick={(event) => {
                event.stopPropagation();
                onMakePlanTasks?.(object);
              }}
              onPointerDown={(event) => event.stopPropagation()}
            >
              {planTaskBusy ? 'Creating tasks…' : 'Make tasks'}
            </button>
          )}
        </div>
      )}
      {object.kind === 'task' && onTaskStatus && (
        <div
          onClick={(event) => event.stopPropagation()}
          onPointerDown={(event) => event.stopPropagation()}
        >
          <Checkbox
            className="k-workbench-checklist"
            label={taskStatus === 'done' ? 'Completed' : 'Mark task done'}
            checked={taskStatus === 'done'}
            onChange={() => onTaskStatus()}
          />
        </div>
      )}
      {visibleFacts.length > 0 && (
        <dl>
          {visibleFacts.map((fact) => (
            <React.Fragment key={fact.label}>
              <dt>{fact.label}</dt>
              <dd data-metric>
                {fact.value}
                {fact.from && onFactSource && (
                  <button
                    type="button"
                    className="k-fact-source"
                    data-testid="fact-source"
                    aria-label={`Focus source: ${fact.from.domain} ${fact.from.id}`}
                    title={`${fact.from.domain} · ${fact.from.id}`}
                    onClick={(event) => {
                      event.stopPropagation();
                      onFactSource(fact.from!);
                    }}
                    onPointerDown={(event) => event.stopPropagation()}
                  >
                    <Link2 size={10} aria-hidden="true" />
                    {fact.from.domain}
                  </button>
                )}
              </dd>
            </React.Fragment>
          ))}
        </dl>
      )}
      {object.facts.length > maxCollapsedFacts && (
        <button
          type="button"
          className="k-workbench-facts-more"
          aria-expanded={factsExpanded}
          onClick={(event) => {
            event.stopPropagation();
            setFactsExpanded((prev) => !prev);
          }}
        >
          {factsExpanded ? 'Show fewer facts' : `+${hiddenFactsCount} more facts`}
        </button>
      )}
      {object.meta?.runs && object.meta.runs.length > 0 && (
        <>
          <ul className="k-workbench-runs" aria-label={`Run timeline for ${object.title}`}>
            {(runsExpanded ? object.meta.runs : object.meta.runs.slice(0, 6)).map((run) => (
              <li key={run.id} className="k-workbench-part-row" data-status={run.status.toLowerCase()}>
                <span className="k-workbench-part-id">{run.label}</span>
                <span className="k-workbench-part-status">{run.status}</span>
                {run.metric && <span className="k-workbench-part-metric" data-metric>{run.metric}</span>}
              </li>
            ))}
          </ul>
          {object.meta.runs.length > 6 && (
            <Button
              type="button"
              size="compact"
              variant="ghost"
              className="k-workbench-facts-more"
              aria-expanded={runsExpanded}
              onClick={(event) => {
                event.stopPropagation();
                setRunsExpanded((prev) => !prev);
              }}
            >
              {runsExpanded ? 'Show fewer runs' : `Show all ${object.meta.runs.length} runs`}
            </Button>
          )}
        </>
      )}
      {object.meta?.comparison && object.meta.comparison.rows.length > 0 && (
        <CompareMatrix
          comparison={object.meta.comparison}
          title={object.title}
          cardOverrides={cardOverrides}
          onUpdateOverride={onUpdateOverride}
        />
      )}
      {object.meta?.code && object.meta.code.content && (
        <CodeBlock code={object.meta.code} />
      )}
      {object.basis && <p className="k-workbench-basis">{object.basis}</p>}
      {object.sources?.length ? (
        <ul className="k-workbench-sources" aria-label={`Sources for ${object.title}`}>
          {object.sources.map((source) => (
            <li key={source.label} title={source.label}>
              {source.url
                ? <a href={source.url} target="_blank" rel="noreferrer">{formatSourceChipLabel(source.label)}</a>
                : <span>{formatSourceChipLabel(source.label)}</span>}
            </li>
          ))}
        </ul>
      ) : null}
      {object.chart && (
        <div className="k-workbench-chart" data-metric data-provenance={object.provenance ?? 'catalog'}>
          <RenderBoundary
            label={`chart ${object.id}`}
            fallback={(reset) => (
              <div className="k-workbench-chart-failed" role="status" data-testid="chart-boundary-fallback">
                <span>Chart unavailable — the recorded values are unchanged.</span>
                <button type="button" className="k-workbench-need-remedy" onClick={reset}>Retry</button>
              </div>
            )}
          >
            <Chart spec={overview ? { ...object.chart, detail: 'overview' } : object.chart} embedded />
          </RenderBoundary>
        </div>
      )}
      {(confirmGate || gateReceipt) && (
        <ConfirmCard gate={confirmGate} receipt={gateReceipt} onSettled={onGateSettled} />
      )}
      {approvalError && (
        <div role="alert" className="k-confirm-error">{approvalError}</div>
      )}
      {approvalReceipt && <AskReceiptBanner receipt={approvalReceipt} />}
      {onRemoveStale && (
        <div className="k-workbench-actions">
          <Button
            type="button"
            size="compact"
            variant="ghost"
            onClick={(event) => {
              event.stopPropagation();
              onRemoveStale();
            }}
          >
            Remove stale ref
          </Button>
        </div>
      )}
      {selected && (
        <span
          className="k-workbench-resize"
          aria-hidden="true"
          onPointerDown={onResizePointerDown}
          onPointerMove={onResizePointerMove}
          onPointerUp={onResizePointerUp}
          onPointerCancel={onResizePointerUp}
        />
      )}
    </article>
  );
}

const CODE_TOKEN_RE = /(\/\/.*|#.*|\b(?:OPENQASM|include|qreg|creg|gate|cx|cz|h|x|y|z|rx|ry|rz|u3|measure|def|return|import|from|for|in)\b|-?\d+(?:\.\d+)?)/g;

function highlightCodeLine(line: string) {
  const parts: React.ReactNode[] = [];
  let cursor = 0;
  let key = 0;
  for (const match of line.matchAll(CODE_TOKEN_RE)) {
    const at = match.index ?? 0;
    if (at > cursor) parts.push(line.slice(cursor, at));
    const token = match[0];
    const kind = token.startsWith('//') || token.startsWith('#')
      ? 'comment'
      : /^-?\d/.test(token)
        ? 'number'
        : 'keyword';
    parts.push(<span key={key++} className={`k-code-${kind}`}>{token}</span>);
    cursor = at + token.length;
  }
  if (cursor < line.length) parts.push(line.slice(cursor));
  return parts.length > 0 ? parts : ' ';
}

const CODE_CAP_LINES = 16;

export function CodeBlock({
  code,
  initialExpanded = false,
}: {
  code: { language: string; content: string; label?: string };
  initialExpanded?: boolean;
}) {
  const [expanded, setExpanded] = useState(initialExpanded);
  const [copied, setCopied] = useState(false);
  const lines = useMemo(() => code.content.split(/\r?\n/), [code.content]);
  const capped = !expanded && lines.length > CODE_CAP_LINES;
  const shown = capped ? lines.slice(0, CODE_CAP_LINES) : lines;

  return (
    <div
      className="k-workbench-code"
      onClick={(event) => event.stopPropagation()}
      onPointerDown={(event) => event.stopPropagation()}
    >
      <div className="k-workbench-code-head">
        <span>{code.label || code.language.toUpperCase()}</span>
        <div className="k-workbench-code-actions">
          <span>{lines.length} lines</span>
          <button
            type="button"
            onClick={() => {
              void navigator.clipboard?.writeText(code.content).then(
                () => { setCopied(true); setTimeout(() => setCopied(false), 1400); },
                () => setCopied(false),
              );
            }}
          >
            {copied ? 'Copied' : 'Copy'}
          </button>
        </div>
      </div>
      <pre data-language={code.language}>
        <code>
          {shown.map((line, index) => (
            <span key={index} className="k-workbench-code-line">
              {highlightCodeLine(line)}
            </span>
          ))}
        </code>
      </pre>
      {lines.length > CODE_CAP_LINES && (
        <button
          type="button"
          className="k-workbench-code-more"
          aria-expanded={expanded}
          onClick={() => setExpanded((prev) => !prev)}
        >
          {expanded ? 'Collapse to 16 lines' : `Show all ${lines.length} lines`}
        </button>
      )}
    </div>
  );
}

function parseComparableNumber(cell: string): number | null {
  const match = cell.trim().match(/^(-?\d+(?:\.\d+)?)\s*([a-zA-Z%]*)$/);
  if (!match) return null;
  const n = Number(match[1]);
  return Number.isFinite(n) ? n : null;
}

function unitSuffix(cell: string): string {
  const match = cell.trim().match(/^-?\d+(?:\.\d+)?\s*(.*)$/);
  return match ? match[1].trim() : '';
}

export function CompareMatrix({
  comparison,
  title,
  cardOverrides,
  onUpdateOverride,
}: {
  comparison: WorkbenchComparisonData;
  title: string;
  cardOverrides?: Record<string, unknown>;
  onUpdateOverride?: (cellKey: string, nextValue: string | null) => void;
}) {
  const [editingCell, setEditingCell] = useState<string | null>(null);
  const [draft, setDraft] = useState('');
  const [cellError, setCellError] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);

  const rowStats = useMemo(() => comparison.rows.map((row) => {
    const nums = row.values.map(parseComparableNumber);
    const units = row.values.map(unitSuffix);
    const allNums = nums.every((n): n is number => n !== null);
    const sameUnit = units.every((u) => u === units[0]);
    if (!allNums || !sameUnit || nums.length < 2) return null;
    const min = Math.min(...nums);
    const max = Math.max(...nums);
    return { nums, min, max, span: max - min };
  }), [comparison.rows]);

  const commitCell = (cellKey: string) => {
    if (!onUpdateOverride) return;
    const checked = validateManualOverrideValue(draft);
    if (!checked.ok) {
      setCellError(checked.error);
      return;
    }
    setCellError(null);
    onUpdateOverride(cellKey, checked.value);
    setEditingCell(null);
  };

  return (
    <div
      className="k-workbench-compare"
      onClick={(event) => event.stopPropagation()}
      onPointerDown={(event) => event.stopPropagation()}
    >
      <div className="k-workbench-compare-head">
        <span>Comparison matrix</span>
        <button
          type="button"
          className="k-chart-copy"
          onClick={() => {
            void navigator.clipboard?.writeText(comparisonCsv(comparison, cardOverrides)).then(
              () => { setCopied(true); setTimeout(() => setCopied(false), 1400); },
              () => setCopied(false),
            );
          }}
        >
          {copied ? 'Copied' : 'Copy CSV'}
        </button>
      </div>
      {cellError && (
        <div role="alert" className="k-workbench-compare-error">{cellError}</div>
      )}
      <div className="k-workbench-compare-wrap overflow-x-auto max-w-full">
        <table className="w-full table-auto">
          <caption className="sr-only">{title} comparison matrix</caption>
          <thead>
            <tr>
              {comparison.columns.map((column, colIdx) => (
                <th key={column} scope="col" className={colIdx === 0 ? 'k-compare-corner' : undefined}>
                  {column}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {comparison.rows.map((row, rIdx) => {
              const stats = rowStats[rIdx];
              return (
                <tr key={row.label}>
                  <th scope="row" title={row.label}>{row.label}</th>
                  {row.values.map((measuredVal, cIdx) => {
                    const cellKey = `${rIdx}:${cIdx}`;
                    const ov = cardOverrides?.[cellKey] as { value?: unknown } | undefined;
                    const manualValue = typeof ov?.value === 'string' && ov.value ? ov.value : null;
                    const numeric = stats ? stats.nums[cIdx] : null;
                    const isBest = Boolean(stats && stats.span > 0 && numeric === stats.min);
                    const relPct = stats && stats.span > 0 && numeric !== null
                      ? Math.max(8, Math.round(((stats.max - numeric) / stats.span) * 100))
                      : 0;
                    const isEditing = editingCell === cellKey;
                    const colName = comparison.columns[cIdx + 1] || `Col ${cIdx + 1}`;
                    return (
                      <td
                        key={cellKey}
                        data-provenance={manualValue ? 'proposed' : 'measured'}
                        data-manual={manualValue ? 'true' : undefined}
                      >
                        {isEditing ? (
                          <div className="k-compare-editor">
                            <Field
                              label={`Override ${row.label} ${colName}`}
                              hideLabel
                              value={draft}
                              aria-label={`Override ${row.label} ${colName}`}
                              onChange={(event) => setDraft(event.target.value)}
                              onKeyDown={(event) => {
                                if (event.key === 'Enter') {
                                  event.preventDefault();
                                  commitCell(cellKey);
                                } else if (event.key === 'Escape') {
                                  event.preventDefault();
                                  setEditingCell(null);
                                  setCellError(null);
                                }
                              }}
                            />
                            <button type="button" onClick={() => commitCell(cellKey)}>Save</button>
                            {manualValue && onUpdateOverride && (
                              <button
                                type="button"
                                onClick={() => {
                                  onUpdateOverride(cellKey, null);
                                  setEditingCell(null);
                                  setCellError(null);
                                }}
                              >
                                Revert
                              </button>
                            )}
                          </div>
                        ) : (
                          <div className="k-compare-cell">
                            {relPct > 0 && !manualValue && (
                              <span className="k-compare-bar" style={{ width: `${relPct}%` }} aria-hidden="true" />
                            )}
                            <span className="k-compare-val" data-metric>
                              {isBest && !manualValue && <i className="k-compare-best" title="Lowest measured value in row" />}
                              {manualValue ?? measuredVal}
                            </span>
                            {manualValue && (
                              <span className="k-compare-manual-meta" data-provenance="measured">
                                <span className="k-compare-manual-badge">MANUAL</span>
                                <span className="k-compare-orig" title={`Measured value: ${measuredVal}`}>orig {measuredVal}</span>
                              </span>
                            )}
                            {onUpdateOverride && (
                              <button
                                type="button"
                                className="k-compare-edit-btn"
                                aria-label={`Edit ${row.label} ${colName}`}
                                onClick={() => {
                                  setEditingCell(cellKey);
                                  setDraft(manualValue ?? measuredVal);
                                  setCellError(null);
                                }}
                              >
                                Edit
                              </button>
                            )}
                          </div>
                        )}
                      </td>
                    );
                  })}
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
    </div>
  );
}
