'use client';

import React, { useCallback, useEffect, useId, useMemo, useRef, useState } from 'react';
import {
  Activity,
  AlertTriangle,
  Check,
  Copy,
  Dna,
  Download,
  FlaskConical,
  Globe,
  Info,
  Layers,
  Play,
  Plus,
  RotateCcw,
  RotateCw,
  Search,
  ShieldAlert,
  Trash2,
  Upload,
  ZoomIn,
  ZoomOut,
} from 'lucide-react';
import { Badge } from '@/components/ui/Badge';
import { Button } from '@/components/ui/Button';
import { IconButton, SegmentedControl } from '@/components/ui/Controls';
import { EmptyState } from '@/components/ui/EmptyState';
import { Checkbox, Field, FileInput, Select, TextArea } from '@/components/ui/Forms';
import { Disclosure } from '@/components/ui/Structure';
import { asRecord } from '@/lib/guards';

const LazyBloodShaderViewport = React.lazy(() => import('@/components/common/BloodShaderViewport'));
import { formatDecimal, formatPercent } from '@/lib/format-science';
import { loadBloodWasmCompute, type BloodWasmCompute } from '@/lib/blood-wasm';
import {
  createBioConjecture,
  fetchBioConjectureById,
  fetchBioConjectures,
  fetchExternalBioStructure,
  fetchJob,
  generateHypotheses,
  runExperiment,
  type BioConjectureRecord,
} from '@/domain/research';
import { isTerminalJobStatus, jobStatusLabel } from '@/lib/job-status';
import type { Job } from '@/types';
import {
  BIO_MAX_CHAIN_RESIDUES,
  BIO_MAX_STRUCTURE_BYTES,
  BIO_MAX_TARGETS,
  BIO_MAX_TOTAL_BYTES,
  BIO_MIN_CHAIN_RESIDUES,
  buildAlignedFasta,
  buildBioAlignSpec,
  buildBioRoCrateJson,
  buildBioValidationBrief,
  confidenceLevel,
  decodeBioAlignResult,
  defaultBioFalsifier,
  hydrateBioInputsFromJobParams,
  mapBioAlignment,
  parseBioStructurePreview,
  projectBioCloud,
  readBioStructureFile,
  resolvePreviewChain,
  roundTripBytesLabel,
  sampleBioPdb,
  summarizeBioConfidence,
  transformBioPoint,
  utf8Bytes,
  type BioAlignResult,
  type BioAlignmentMode,
  type BioChain,
  type BioDraftTarget,
  type BioMappedBlock,
  type BioMode,
  type BioPreviewResult,
  type BioProjectedPoint,
  type BioResidueConfidenceLevel,
} from '@/lib/bioalign';

const SAMPLE_QUERY = sampleBioPdb('A', 0, 18, 0);
const SAMPLE_TARGET = sampleBioPdb('B', 0, 18, 3);
const VIEW_W = 720;
const VIEW_H = 420;

type ResidueRef = { role: 'query' | 'target'; index: number };
type StructureView = 'query' | 'target' | 'superposed';

function clamp(value: number, min: number, max: number): number {
  return Math.min(max, Math.max(min, value));
}

function confidenceCssColor(level: BioResidueConfidenceLevel): string {
  switch (level) {
    case 'high':
      return 'var(--color-info)';
    case 'medium':
      return 'var(--chart-8)';
    case 'low':
      return 'var(--color-warning)';
    default:
      return 'var(--color-danger)';
  }
}

function residueColor(residue: { confidence: number | null }, byConfidence: boolean, fallback: string): string {
  if (!byConfidence || residue.confidence === null || !Number.isFinite(residue.confidence)) return fallback;
  return confidenceCssColor(confidenceLevel(residue.confidence));
}

function statusTone(status: string | null): 'neutral' | 'info' | 'success' | 'warning' | 'danger' {
  if (!status) return 'neutral';
  if (status === 'COMPLETED') return 'success';
  if (status === 'FAILED' || status === 'CANCELLED' || status === 'INTERRUPTED') return 'danger';
  if (status === 'RUNNING') return 'info';
  return 'warning';
}

function shortId(value: string): string {
  return value.length > 8 ? value.slice(0, 8) : value;
}

function formatSavedAt(value: string): string {
  return value ? value.replace('T', ' ').slice(0, 16) : 'time not recorded';
}

const TraceLayer = React.memo(function TraceLayer({
  queryProjected,
  targetProjected,
  queryChain,
  targetChain,
  queryColorByConfidence,
  targetColorByConfidence,
  alignedQuery,
  alignedTarget,
}: {
  queryProjected: BioProjectedPoint[];
  targetProjected: BioProjectedPoint[];
  queryChain: BioChain | null;
  targetChain: BioChain | null;
  queryColorByConfidence: boolean;
  targetColorByConfidence: boolean;
  alignedQuery: Set<number> | null;
  alignedTarget: Set<number> | null;
}) {
  const trace = (
    projected: BioProjectedPoint[],
    chain: BioChain | null,
    fallback: string,
    byConfidence: boolean,
    aligned: Set<number> | null,
  ) => {
    if (!chain || projected.length === 0) return null;
    const points = projected.map((point) => `${formatDecimal(point.x, 2)},${formatDecimal(point.y, 2)}`).join(' ');
    return (
      <g>
        {projected.length > 1 && (
          <polyline
            points={points}
            fill="none"
            stroke={fallback}
            strokeWidth={1.35}
            strokeOpacity={0.48}
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        )}
        {chain.residues.map((residue, index) => {
          const point = projected[index];
          if (!point) return null;
          const dimmed = aligned !== null && !aligned.has(index);
          return (
            <circle
              key={`${chain.id}-${residue.label}-${index}`}
              cx={point.x}
              cy={point.y}
              r={2.15}
              fill={residueColor(residue, byConfidence, fallback)}
              fillOpacity={dimmed ? 0.22 : 0.9}
            />
          );
        })}
      </g>
    );
  };
  return (
    <>
      {trace(queryProjected, queryChain, 'var(--chart-1)', queryColorByConfidence, alignedQuery)}
      {trace(targetProjected, targetChain, 'var(--chart-2)', targetColorByConfidence, alignedTarget)}
    </>
  );
});

function BioStructureViewport({
  queryProjected,
  targetProjected,
  queryChain,
  targetChain,
  queryColorByConfidence,
  targetColorByConfidence,
  alignedQuery,
  alignedTarget,
  connectors,
  selected,
  hovered,
  onHover,
  onSelect,
  yaw,
  pitch,
  onYawChange,
  onPitchChange,
  ariaLabel,
  emptyTitle,
  emptyBody,
}: {
  queryProjected: BioProjectedPoint[];
  targetProjected: BioProjectedPoint[];
  queryChain: BioChain | null;
  targetChain: BioChain | null;
  queryColorByConfidence: boolean;
  targetColorByConfidence: boolean;
  alignedQuery: Set<number> | null;
  alignedTarget: Set<number> | null;
  connectors: Array<{ from: BioProjectedPoint; to: BioProjectedPoint }>;
  selected: ResidueRef | null;
  hovered: ResidueRef | null;
  onHover: (ref: ResidueRef | null) => void;
  onSelect: (ref: ResidueRef) => void;
  yaw: number;
  pitch: number;
  onYawChange: (value: number) => void;
  onPitchChange: (value: number) => void;
  ariaLabel: string;
  emptyTitle: string;
  emptyBody: string;
}) {
  const hintId = useId();
  const svgRef = useRef<SVGSVGElement | null>(null);
  const dragRef = useRef<{
    pointerId: number;
    startX: number;
    startY: number;
    yaw: number;
    pitch: number;
    moved: boolean;
  } | null>(null);
  const hasPoints = queryProjected.length > 0 || targetProjected.length > 0;

  const nearest = (clientX: number, clientY: number): ResidueRef | null => {
    const svg = svgRef.current;
    if (!svg) return null;
    const rect = svg.getBoundingClientRect();
    if (rect.width <= 0 || rect.height <= 0) return null;
    const x = ((clientX - rect.left) / rect.width) * VIEW_W;
    const y = ((clientY - rect.top) / rect.height) * VIEW_H;
    const threshold = Math.max(11, (18 * VIEW_W) / rect.width);
    let best: ResidueRef | null = null;
    let bestDistance = threshold * threshold;
    const scan = (projected: BioProjectedPoint[], role: 'query' | 'target') => {
      for (let index = 0; index < projected.length; index += 1) {
        const point = projected[index];
        const dx = point.x - x;
        const dy = point.y - y;
        const distance = dx * dx + dy * dy;
        if (distance <= bestDistance) {
          bestDistance = distance;
          best = { role, index };
        }
      }
    };
    scan(queryProjected, 'query');
    scan(targetProjected, 'target');
    return best;
  };

  const projectedFor = (ref: ResidueRef | null): BioProjectedPoint | null => {
    if (!ref) return null;
    const list = ref.role === 'query' ? queryProjected : targetProjected;
    return list[ref.index] ?? null;
  };

  if (!hasPoints) {
    return (
      <div className="rounded-card border border-border bg-card p-4">
        <EmptyState title={emptyTitle}>{emptyBody}</EmptyState>
      </div>
    );
  }

  const selectedPoint = projectedFor(selected);
  const hoveredPoint = projectedFor(hovered);

  return (
    <div className="space-y-2">
      <div className="relative overflow-hidden rounded-card border border-border bg-canvas">
        <svg
          ref={svgRef}
          viewBox={`0 0 ${VIEW_W} ${VIEW_H}`}
          role="img"
          aria-label={ariaLabel}
          aria-describedby={hintId}
          tabIndex={0}
          className="block h-auto w-full touch-none select-none cursor-grab focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent"
          onPointerDown={(event) => {
            if (event.pointerType === 'mouse' && event.button !== 0) return;
            dragRef.current = {
              pointerId: event.pointerId,
              startX: event.clientX,
              startY: event.clientY,
              yaw,
              pitch,
              moved: false,
            };
            try {
              event.currentTarget.setPointerCapture(event.pointerId);
            } catch {
              /* pointer capture is best-effort */
            }
          }}
          onPointerMove={(event) => {
            const drag = dragRef.current;
            if (drag && drag.pointerId === event.pointerId) {
              const dx = event.clientX - drag.startX;
              const dy = event.clientY - drag.startY;
              if (Math.abs(dx) + Math.abs(dy) > 3) drag.moved = true;
              onYawChange(clamp(drag.yaw - dx * 0.01, -6.4, 6.4));
              onPitchChange(clamp(drag.pitch + dy * 0.008, -1.45, 1.45));
              return;
            }
            if (event.pointerType === 'touch') return;
            const hit = nearest(event.clientX, event.clientY);
            onHover(hit);
          }}
          onPointerUp={(event) => {
            const drag = dragRef.current;
            if (!drag || drag.pointerId !== event.pointerId) return;
            dragRef.current = null;
            try {
              event.currentTarget.releasePointerCapture(event.pointerId);
            } catch {
              /* pointer capture release is best-effort */
            }
            if (!drag.moved) {
              const hit = nearest(event.clientX, event.clientY);
              if (hit) onSelect(hit);
            }
          }}
          onPointerCancel={() => {
            dragRef.current = null;
            onHover(null);
          }}
          onPointerLeave={() => {
            if (!dragRef.current) onHover(null);
          }}
          onKeyDown={(event) => {
            switch (event.key) {
              case 'ArrowLeft':
                event.preventDefault();
                onYawChange(clamp(yaw - 0.14, -6.4, 6.4));
                break;
              case 'ArrowRight':
                event.preventDefault();
                onYawChange(clamp(yaw + 0.14, -6.4, 6.4));
                break;
              case 'ArrowUp':
                event.preventDefault();
                onPitchChange(clamp(pitch - 0.11, -1.45, 1.45));
                break;
              case 'ArrowDown':
                event.preventDefault();
                onPitchChange(clamp(pitch + 0.11, -1.45, 1.45));
                break;
              case 'Home':
                event.preventDefault();
                onYawChange(-0.45);
                onPitchChange(0.28);
                break;
              default:
                break;
            }
          }}
        >
          <title>{ariaLabel}</title>
          <rect x={0} y={0} width={VIEW_W} height={VIEW_H} fill="var(--color-canvas)" />
          <g aria-hidden="true" opacity={0.7}>
            <circle cx={VIEW_W / 2} cy={VIEW_H / 2} r={128} fill="none" stroke="var(--color-border)" strokeDasharray="3 8" />
            <circle cx={VIEW_W / 2} cy={VIEW_H / 2} r={196} fill="none" stroke="var(--color-border)" strokeDasharray="2 10" />
            <line x1={VIEW_W / 2} y1={24} x2={VIEW_W / 2} y2={VIEW_H - 24} stroke="var(--color-border)" strokeOpacity={0.5} />
            <line x1={24} y1={VIEW_H / 2} x2={VIEW_W - 24} y2={VIEW_H / 2} stroke="var(--color-border)" strokeOpacity={0.5} />
          </g>
          <TraceLayer
            queryProjected={queryProjected}
            targetProjected={targetProjected}
            queryChain={queryChain}
            targetChain={targetChain}
            queryColorByConfidence={queryColorByConfidence}
            targetColorByConfidence={targetColorByConfidence}
            alignedQuery={alignedQuery}
            alignedTarget={alignedTarget}
          />
          <g aria-hidden="true">
            {connectors.map((line, index) => (
              <line
                key={index}
                x1={line.from.x}
                y1={line.from.y}
                x2={line.to.x}
                y2={line.to.y}
                stroke="var(--color-accent)"
                strokeOpacity={0.58}
                strokeWidth={1.5}
              />
            ))}
            {selectedPoint && (
              <>
                <circle cx={selectedPoint.x} cy={selectedPoint.y} r={8.5} fill="none" stroke="var(--color-accent)" strokeWidth={2} />
                <circle cx={selectedPoint.x} cy={selectedPoint.y} r={3.4} fill="var(--color-accent)" />
              </>
            )}
            {hoveredPoint && hoveredPoint !== selectedPoint && (
              <>
                <circle cx={hoveredPoint.x} cy={hoveredPoint.y} r={6.5} fill="none" stroke="var(--color-info)" strokeWidth={1.5} />
                <circle cx={hoveredPoint.x} cy={hoveredPoint.y} r={2.6} fill="var(--color-info)" />
              </>
            )}
          </g>
        </svg>
        <div className="pointer-events-none absolute left-3 top-3 flex flex-wrap gap-1.5">
          <span className="rounded-chip border border-border bg-float/90 px-1.5 py-0.5 font-code text-caption text-label-secondary">
            Cα trace
          </span>
          <span className="rounded-chip border border-border bg-float/90 px-1.5 py-0.5 font-code text-caption text-label-secondary">
            {yaw >= 0 ? '+' : ''}{formatDecimal(yaw, 2)} yaw · {pitch >= 0 ? '+' : ''}{formatDecimal(pitch, 2)} pitch
          </span>
        </div>
      </div>
      <p id={hintId} className="text-caption text-muted">
        Drag to orbit · arrow keys rotate · select a residue to link the sequence mosaic and evidence ledger.
      </p>
    </div>
  );
}

function ConfidenceStrip({ chain }: { chain: BioChain }) {
  const summary = summarizeBioConfidence(chain);
  if (!summary.available) {
    return (
      <p className="text-caption text-muted">
        Experimental coordinates: B-factors are not interpreted as pLDDT.
      </p>
    );
  }
  const total = Math.max(chain.residues.length, 1);
  return (
    <div className="space-y-1">
      <div
        className="flex h-2 w-full overflow-hidden rounded-inset border border-border bg-track"
        role="img"
        aria-label={`pLDDT preview ribbon for chain ${chain.id}: mean ${formatDecimal(summary.mean, 1)}, ${summary.lowCount} below 70 of ${summary.total}`}
      >
        {summary.segments.map((segment, index) => (
          <span
            key={index}
            style={{
              width: `${((segment.to - segment.from) / total) * 100}%`,
              background: confidenceCssColor(segment.level),
            }}
          />
        ))}
      </div>
      <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-caption text-muted">
        <span className="font-code text-label-secondary">pLDDT preview</span>
        <span>mean {formatDecimal(summary.mean, 1)}</span>
        <span>{summary.lowCount} below 70 of {summary.total}</span>
        <span className="text-faint">B-factor preview; server Viterbi mask is authoritative</span>
      </div>
    </div>
  );
}

function SpecimenInsight({
  preview,
  chain,
  bytes,
  emptyHint,
}: {
  preview: BioPreviewResult | null;
  chain: BioChain | null;
  bytes: number;
  emptyHint: string;
}) {
  if (!preview) {
    return <p className="text-caption text-muted">{emptyHint}</p>;
  }
  if (!preview.ok) {
    return (
      <p role="status" className="rounded-inset border border-warning-edge bg-warning-wash px-2 py-1.5 text-caption text-warning-ink">
        Preview: {preview.error} Server parsing remains authoritative.
      </p>
    );
  }
  return (
    <div className="space-y-2 rounded-inset border border-border bg-card p-2">
      <div className="flex flex-wrap items-center gap-1.5">
        <Badge tone="neutral">{preview.format === 'cif' ? 'mmCIF' : 'PDB'}</Badge>
        <Badge tone={preview.predicted ? 'info' : 'neutral'}>
          {preview.predicted ? 'predicted model' : 'experimental coordinates'}
        </Badge>
        <span className="font-code text-caption text-muted">
          {roundTripBytesLabel(bytes)}
          {chain ? ` · ${chain.residues.length} Cα` : ' · no eligible chain'}
          {preview.chains.length > 1 ? ` · ${preview.chains.length} protein chains` : ''}
        </span>
      </div>
      {chain && <ConfidenceStrip chain={chain} />}
      {preview.warnings.length > 0 && (
        <p className="text-caption text-warning-ink" title={preview.warnings.join(' ')}>
          {preview.warnings[0]}
          {preview.warnings.length > 1 ? ` (+${preview.warnings.length - 1} more)` : ''}
        </p>
      )}
    </div>
  );
}

function LadderStep({
  index,
  title,
  badge,
  tone,
  children,
}: {
  index: number;
  title: string;
  badge: string;
  tone: 'info' | 'neutral' | 'success' | 'warning';
  children: React.ReactNode;
}) {
  return (
    <li className="relative flex gap-2.5 pl-1">
      <span className="mt-0.5 flex h-5 w-5 shrink-0 items-center justify-center rounded-capsule border border-border bg-card font-code text-caption text-label-secondary">
        {index}
      </span>
      <div className="min-w-0 flex-1 space-y-1 border-l border-border pl-2.5">
        <div className="flex flex-wrap items-center gap-1.5">
          <strong className="text-label text-text">{title}</strong>
          <Badge tone={tone}>{badge}</Badge>
        </div>
        <p className="text-caption text-muted">{children}</p>
      </div>
    </li>
  );
}

function MetricTile({ label, value, sublabel }: { label: string; value: string; sublabel?: string }) {
  return (
    <div className="rounded-inset border border-border bg-card p-2">
      <div className="font-code text-caption uppercase tracking-wider text-muted">{label}</div>
      <div className="font-code text-title-small font-semibold leading-tight text-text">{value}</div>
      {sublabel && <div className="text-caption text-faint">{sublabel}</div>}
    </div>
  );
}

function downloadBlobText(filename: string, content: string, mime: string) {
  if (typeof window === 'undefined') return;
  const blob = new Blob([content], { type: mime });
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = filename;
  document.body.appendChild(a);
  a.click();
  document.body.removeChild(a);
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

const LARGE_TEXTAREA_THRESHOLD = 32 * 1024;

/**
 * High-performance memoized structure textarea + file/gzip uploader (WP-B01).
 * Uses a ref-synced uncontrolled textarea for <= 32 KiB drafts and collapses
 * > 32 KiB structures into an in-memory Specimen File Card so Blink never
 * stalls laying out megabytes of PDB/mmCIF coordinates in DOM textareas.
 */
const FastStructureInput = React.memo(function FastStructureInput({
  label,
  value,
  onChange,
  rows = 3,
  placeholder,
  hint,
  onUploadFilename,
  uploadTestId,
}: {
  label: string;
  value: string;
  onChange: (next: string) => void;
  rows?: number;
  placeholder: string;
  hint: string;
  onUploadFilename?: (stem: string) => void;
  uploadTestId?: string;
}) {
  const id = useId();
  const textareaRef = useRef<HTMLTextAreaElement | null>(null);
  const fileRef = useRef<HTMLInputElement | null>(null);
  const [uploadError, setUploadError] = useState<string | null>(null);
  const isLarge = value.length > LARGE_TEXTAREA_THRESHOLD;

  useEffect(() => {
    const el = textareaRef.current;
    if (el && !isLarge && el.value !== value) {
      el.value = value;
    }
  }, [value, isLarge]);

  const handleFile = async (file: File | null) => {
    if (!file) return;
    setUploadError(null);
    try {
      const text = await readBioStructureFile(file);
      onChange(text);
      if (onUploadFilename) {
        const stem = file.name.replace(/\.(pdb|ent|cif|mmcif)(\.gz)?$/i, '').slice(0, 64);
        if (stem) onUploadFilename(stem);
      }
    } catch (err) {
      setUploadError(err instanceof Error ? err.message : 'Failed to read structure file');
    }
  };

  return (
    <div className="k-field min-w-0 space-y-1">
      <div className="flex items-center justify-between gap-2">
        {isLarge ? (
          <label className="k-field-label" htmlFor={id}>{label}</label>
        ) : (
          <span className="sr-only">{label}</span>
        )}
        <FileInput
          inputRef={fileRef}
          data-testid={uploadTestId}
          accept=".pdb,.ent,.cif,.mmcif,.gz"
          className="sr-only"
          aria-label="Upload structure file"
          onChange={(event) => {
            const f = event.target.files?.[0] ?? null;
            void handleFile(f);
            event.target.value = '';
          }}
        />
        <Button
          variant="ghost"
          size="compact"
          onClick={() => fileRef.current?.click()}
        >
          <Upload className="h-3 w-3" aria-hidden="true" /> File/.gz
        </Button>
      </div>
      {isLarge ? (
        <>
          <div
            id={id}
            data-testid={uploadTestId ? `${uploadTestId}-loaded` : undefined}
            className="flex items-center justify-between gap-2 rounded-inset border border-info-edge bg-info-wash px-2.5 py-2 text-caption text-info-ink"
          >
            <span className="truncate font-code">
              Loaded in memory ({roundTripBytesLabel(utf8Bytes(value))})
            </span>
            <Button
              variant="ghost"
              size="compact"
              onClick={() => onChange('')}
            >
              Remove
            </Button>
          </div>
          <span id={`${id}-description`} className={uploadError ? 'k-field-error' : 'k-field-hint'}>
            {uploadError || hint}
          </span>
        </>
      ) : (
        <TextArea
          label={label}
          textareaRef={textareaRef}
          defaultValue={value}
          onChange={(event) => onChange(event.target.value)}
          rows={rows}
          wrap="off"
          spellCheck={false}
          placeholder={placeholder}
          style={{ whiteSpace: 'pre', overflowWrap: 'normal' }}
          error={uploadError ?? undefined}
          hint={hint}
        />
      )}
    </div>
  );
});

export function BioAlignStudio({
  sessionId,
  jobs = [],
  onRefreshJobs,
}: {
  sessionId?: string | null;
  jobs?: Job[];
  onRefreshJobs?: () => void | Promise<void>;
}) {
  const [mode, setMode] = useState<BioMode>('align');
  const [alignmentMode, setAlignmentMode] = useState<BioAlignmentMode>('rigid');
  const [queryText, setQueryText] = useState('');
  const [queryChainId, setQueryChainId] = useState('');
  const [queryPaeJson, setQueryPaeJson] = useState('');
  const [queryDomainIndex, setQueryDomainIndex] = useState<number | null>(null);
  const [targets, setTargets] = useState<BioDraftTarget[]>([{ id: 'target-1', text: '' }]);
  const [maskLowConfidence, setMaskLowConfidence] = useState(true);
  const [includeSuperposedPdb, setIncludeSuperposedPdb] = useState(true);
  const [includeSequenceAlignment, setIncludeSequenceAlignment] = useState(true);
  const [fetchAccession, setFetchAccession] = useState('');
  const [fetchBusy, setFetchBusy] = useState(false);
  const [fetchStatus, setFetchStatus] = useState<string | null>(null);
  const [conjectures, setConjectures] = useState<BioConjectureRecord[]>([]);
  const [selectedConjecture, setSelectedConjecture] = useState<BioConjectureRecord | null>(null);
  const [conjectureBusy, setConjectureBusy] = useState(false);
  const [conjectureStatus, setConjectureStatus] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [activeJob, setActiveJob] = useState<Job | null>(null);
  const [result, setResult] = useState<BioAlignResult | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [activeHitIndex, setActiveHitIndex] = useState(0);
  const [selectedBlockIndex, setSelectedBlockIndex] = useState<number | null>(null);
  const [selectedResidue, setSelectedResidue] = useState<ResidueRef | null>(null);
  const [hoveredResidue, setHoveredResidue] = useState<ResidueRef | null>(null);
  const [viewMode, setViewMode] = useState<StructureView>('query');
  const [yaw, setYaw] = useState(-0.45);
  const [pitch, setPitch] = useState(0.28);
  const [zoom, setZoom] = useState(1);
  const [showAllBlocks, setShowAllBlocks] = useState(false);
  // Falsifier draft is intentionally ephemeral React state (never persisted
  // to localStorage/sessionStorage): reload restores the server-persisted
  // observation and discards the unrecorded draft. Durable falsifiers must be
  // submitted through the governed hypothesis/plan rail as proposed work.
  const [falsifier, setFalsifier] = useState('');
  const [briefGeneratedAt, setBriefGeneratedAt] = useState(() => new Date().toISOString());
  const [copyStatus, setCopyStatus] = useState<string | null>(null);
  const [hypothesisBusy, setHypothesisBusy] = useState(false);
  const [hypothesisStatus, setHypothesisStatus] = useState<string | null>(null);
  const [hypothesisError, setHypothesisError] = useState<string | null>(null);
  const autoHydratedRef = useRef(false);
  const activeJobRef = useRef<Job | null>(null);
  const onRefreshJobsRef = useRef(onRefreshJobs);
  useEffect(() => {
    activeJobRef.current = activeJob;
  }, [activeJob]);
  useEffect(() => {
    onRefreshJobsRef.current = onRefreshJobs;
  }, [onRefreshJobs]);

  const resetObservation = useCallback(() => {
    setActiveJob(null);
    setResult(null);
    setError(null);
    setNotice(null);
    setActiveHitIndex(0);
    setSelectedBlockIndex(null);
    setSelectedResidue(null);
    setHoveredResidue(null);
    setShowAllBlocks(false);
    setFalsifier('');
    setCopyStatus(null);
    setHypothesisStatus(null);
    setHypothesisError(null);
  }, []);

  const markDraftEdited = useCallback(() => {
    // Once the user edits or clears the draft, never auto-rehydrate a prior
    // completed job back over their form.
    autoHydratedRef.current = true;
    resetObservation();
    setViewMode('query');
    setYaw(-0.45);
    setPitch(0.28);
    setZoom(1);
  }, [resetObservation]);

  const queryPreview = useMemo<BioPreviewResult | null>(
    () => (queryText.trim() ? parseBioStructurePreview(queryText) : null),
    [queryText],
  );
  const activeQueryChain = useMemo(
    () => (queryPreview ? resolvePreviewChain(queryPreview, queryChainId === '__ALL__' ? '' : queryChainId) : null),
    [queryPreview, queryChainId],
  );

  const targetModels = useMemo(
    () => targets.map((target) => {
      const preview = target.text.trim() ? parseBioStructurePreview(target.text) : null;
      const resolvedChain = preview ? resolvePreviewChain(preview, target.chain === '__ALL__' ? '' : (target.chain ?? '')) : null;
      return { ...target, preview, resolvedChain };
    }),
    [targets],
  );

  const [wasmCompute, setWasmCompute] = useState<BloodWasmCompute | null>(null);
  useEffect(() => {
    let cancelled = false;
    void loadBloodWasmCompute().then((mod) => {
      if (!cancelled && mod) setWasmCompute(mod);
    });
    return () => {
      cancelled = true;
    };
  }, []);

  const wasmPreviewTm = useMemo<number | null>(() => {
    if (!wasmCompute || !activeQueryChain) return null;
    const primaryTarget = targetModels[0]?.resolvedChain;
    if (!primaryTarget) return null;
    if (activeQueryChain.residues.length < 4 || primaryTarget.residues.length < 4) return null;
    const qFlat = new Float64Array(activeQueryChain.residues.length * 3);
    for (let i = 0; i < activeQueryChain.residues.length; i += 1) {
      const r = activeQueryChain.residues[i];
      qFlat[i * 3] = r.x;
      qFlat[i * 3 + 1] = r.y;
      qFlat[i * 3 + 2] = r.z;
    }
    const tFlat = new Float64Array(primaryTarget.residues.length * 3);
    for (let i = 0; i < primaryTarget.residues.length; i += 1) {
      const r = primaryTarget.residues[i];
      tFlat[i * 3] = r.x;
      tFlat[i * 3 + 1] = r.y;
      tFlat[i * 3 + 2] = r.z;
    }
    return wasmCompute.bioalignRigidTm(qFlat, tFlat);
  }, [wasmCompute, activeQueryChain, targetModels]);

  const draftTargets = useMemo<BioDraftTarget[]>(
    () => targetModels.map((target) => ({
      id: target.id,
      text: target.text,
      chain: target.chain === '__ALL__' ? undefined : target.resolvedChain?.id,
      chains:
        target.chain === '__ALL__' && target.preview?.ok && target.preview.chains.length > 1
          ? target.preview.chains.map((c) => c.id)
          : undefined,
    })),
    [targetModels],
  );

  const queryChainsSelected = useMemo(
    () =>
      queryChainId === '__ALL__' && queryPreview?.ok && queryPreview.chains.length > 1
        ? queryPreview.chains.map((c) => c.id)
        : undefined,
    [queryChainId, queryPreview],
  );

  const singleTargetMode = mode === 'align' || mode === 'multimer' || mode === 'local_motif';
  const specDraft = useMemo(() => buildBioAlignSpec({
    mode,
    alignmentMode,
    queryText,
    queryChain: queryChainId === '__ALL__' ? undefined : activeQueryChain?.id,
    queryChains: queryChainsSelected,
    queryPaeJson: queryPaeJson || undefined,
    queryDomainIndex,
    targets: singleTargetMode ? draftTargets.slice(0, 1) : draftTargets,
    maskLowConfidence,
    includeSuperposedPdb,
    includeSequenceAlignment,
  }), [
    mode,
    alignmentMode,
    queryText,
    queryChainId,
    activeQueryChain?.id,
    queryChainsSelected,
    queryPaeJson,
    queryDomainIndex,
    singleTargetMode,
    draftTargets,
    maskLowConfidence,
    includeSuperposedPdb,
    includeSequenceAlignment,
  ]);

  const hasDraftContent = queryText.trim().length > 0 || targets.some((target) => target.text.trim().length > 0);
  const draftError = hasDraftContent && !specDraft.ok ? specDraft.error : null;
  // Preview validation is advisory input feedback; it disables local dispatch
  // on already-known parse/residue errors while the server remains the
  // authoritative fail-closed parser for bypassed requests.
  const previewErrors = useMemo(() => {
    const errors: string[] = [];
    if (queryText.trim() && queryPreview && !queryPreview.ok) errors.push(`Query: ${queryPreview.error}`);
    const checkedTargets = mode === 'align' ? targetModels.slice(0, 1) : targetModels;
    checkedTargets.forEach((target, index) => {
      if (target.text.trim() && target.preview && !target.preview.ok) {
        errors.push(`Target ${index + 1}: ${target.preview.error}`);
      }
    });
    return errors;
  }, [queryText, queryPreview, mode, targetModels]);
  const previewBlocker = previewErrors[0] ?? null;
  const runBlocker = draftError ?? previewBlocker;
  const savedJobs = useMemo(() => {
    const list: Job[] = [];
    for (const job of jobs) {
      if (!job || job.job_type !== 'bio_align') continue;
      if (!list.some((item) => item.id === job.id)) list.push(job);
    }
    if (activeJob && activeJob.job_type === 'bio_align' && !list.some((item) => item.id === activeJob.id)) {
      list.push(activeJob);
    }
    return list
      .filter((job) => isTerminalJobStatus(job.status) && jobStatusLabel(job.status) === 'COMPLETED')
      .sort((a, b) => String(b.created_at ?? '').localeCompare(String(a.created_at ?? '')));
  }, [jobs, activeJob]);

  const activeHit = result ? result.hits[Math.min(activeHitIndex, result.hits.length - 1)] : null;
  const maskSummary = useMemo(() => {
    if (!result) return null;
    const parts: string[] = [];
    const addMask = (label: string, meta: BioAlignResult['query'] | BioAlignResult['targets'][number] | null | undefined) => {
      if (!meta) return;
      const mask = meta.confidence_mask;
      if (mask.applied !== true) return;
      const masked = typeof mask.masked === 'number' && Number.isFinite(mask.masked) ? mask.masked : null;
      const total = meta.residues_total;
      const kept = meta.residues_considered;
      const method = typeof mask.method === 'string' ? mask.method : 'server-policy';
      parts.push(
        `${label}: ${kept ?? '—'}/${total ?? '—'} Cα kept` +
        (masked != null ? ` · ${masked} masked` : '') +
        ` (${method})`,
      );
    };
    addMask('Query', result.query);
    const targetMeta = result.targets.find((t) => t.id === activeHit?.target_id) ?? result.targets[0];
    addMask('Target', targetMeta);
    return parts.length > 0 ? parts.join(' · ') : null;
  }, [result, activeHit]);

  const activeTargetModel = useMemo(() => {
    if (activeHit) {
      const match = targetModels.find((target) => target.id === activeHit.target_id);
      if (match) return match;
    }
    return targetModels[0] ?? null;
  }, [activeHit, targetModels]);

  const resultTargetChain = useMemo(() => {
    if (!activeHit || !activeTargetModel?.preview) return null;
    const metadata = result?.targets.find((target) => target.id === activeHit.target_id);
    return resolvePreviewChain(activeTargetModel.preview, metadata?.chain || activeTargetModel.chain || activeTargetModel.resolvedChain?.id || '');
  }, [activeHit, activeTargetModel, result]);

  const resultQueryChain = useMemo(() => {
    if (!result || !queryPreview) return null;
    return resolvePreviewChain(queryPreview, result.query?.chain || activeQueryChain?.id || '');
  }, [result, queryPreview, activeQueryChain?.id]);

  const displayQueryChain = result ? resultQueryChain : activeQueryChain;
  const displayTargetChain = result && activeHit ? resultTargetChain : activeTargetModel?.resolvedChain ?? null;

  const alignmentMap = useMemo(() => {
    if (!result || !activeHit || !resultQueryChain || !resultTargetChain) return null;
    return mapBioAlignment(activeHit.pairs, resultQueryChain, resultTargetChain);
  }, [result, activeHit, resultQueryChain, resultTargetChain]);

  const selectedBlock: BioMappedBlock | null = useMemo(() => {
    if (!alignmentMap || selectedBlockIndex === null) return null;
    return alignmentMap.blocks[selectedBlockIndex] ?? null;
  }, [alignmentMap, selectedBlockIndex]);

  const pairIndex = useMemo(() => {
    const queryToTarget = new Map<number, number>();
    const targetToQuery = new Map<number, number>();
    for (const pair of alignmentMap?.pairs ?? []) {
      queryToTarget.set(pair.qIdx, pair.tIdx);
      targetToQuery.set(pair.tIdx, pair.qIdx);
    }
    return { queryToTarget, targetToQuery };
  }, [alignmentMap]);

  const blockIndexOfQuery = useCallback((qIdx: number): number | null => {
    if (!alignmentMap) return null;
    const index = alignmentMap.blocks.findIndex((block) => qIdx >= block.qStart && qIdx <= block.qEnd);
    return index >= 0 ? index : null;
  }, [alignmentMap]);

  const selectResidueRef = useCallback((ref: ResidueRef) => {
    setSelectedResidue(ref);
    if (!alignmentMap) {
      setSelectedBlockIndex(null);
      return;
    }
    if (ref.role === 'query') {
      const targetIndex = pairIndex.queryToTarget.get(ref.index);
      setSelectedBlockIndex(blockIndexOfQuery(ref.index));
      if (targetIndex !== undefined) {
        setViewMode('superposed');
      }
    } else {
      const queryIndex = pairIndex.targetToQuery.get(ref.index);
      if (queryIndex !== undefined) {
        setSelectedBlockIndex(blockIndexOfQuery(queryIndex));
        setViewMode('superposed');
      } else {
        setSelectedBlockIndex(null);
      }
    }
  }, [alignmentMap, pairIndex, blockIndexOfQuery]);

  const selectBlock = useCallback((index: number) => {
    if (!alignmentMap) return;
    const block = alignmentMap.blocks[index];
    if (!block) return;
    setSelectedBlockIndex(index);
    setSelectedResidue({ role: 'query', index: block.qStart });
    setViewMode('superposed');
  }, [alignmentMap]);

  const applyJob = useCallback((job: Job, refreshList: boolean) => {
    setActiveJob(job);
    const status = jobStatusLabel(job.status);
    if (status !== 'COMPLETED') {
      setBusy(false);
      setResult(null);
      if (status === 'FAILED' || status === 'CANCELLED' || status === 'INTERRUPTED') {
        const raw = asRecord(job.result_json);
        const detail = typeof raw.error === 'string'
          ? raw.error
          : typeof raw.error_message === 'string'
            ? raw.error_message
            : `BioAlign job ${status.toLowerCase()}; no computational observation was produced.`;
        setError(detail);
      }
      return;
    }
    const decoded = decodeBioAlignResult(asRecord(job.result_json));
    setBusy(false);
    if (!decoded.ok) {
      setResult(null);
      setFalsifier('');
      setNotice(null);
      setError(decoded.error);
      return;
    }
    setResult(decoded.result);
    setError(null);
    setActiveHitIndex(0);
    setSelectedBlockIndex(null);
    setSelectedResidue(null);
    setHoveredResidue(null);
    setShowAllBlocks(false);
    setViewMode('superposed');
    setYaw(-0.45);
    setPitch(0.28);
    setZoom(1);
    setFalsifier(defaultBioFalsifier(decoded.result, decoded.result.hits[0]));
    setBriefGeneratedAt(new Date().toISOString());
    setCopyStatus(null);
    setHypothesisStatus(null);
    setHypothesisError(null);
    setNotice(`BioAlign ${decoded.result.mode} settled · job ${shortId(job.id)}. Computational lead only; not an experimental discovery.`);
    if (refreshList) void onRefreshJobsRef.current?.();
  }, []);

  // Poll a queued/running governed job until it settles. A terminal failure
  // surfaces the job row's error; no result is synthesized on the client.
  const activeJobId = activeJob?.id ?? null;
  const activeJobStatus = activeJob ? jobStatusLabel(activeJob.status) : null;
  useEffect(() => {
    const jobId = activeJobId;
    if (!jobId || !sessionId) return;
    const currentJob = activeJobRef.current;
    if (!currentJob) return;
    if (isTerminalJobStatus(currentJob.status)) {
      if (jobStatusLabel(currentJob.status) === 'COMPLETED' && result === null) applyJob(currentJob, true);
      return;
    }
    let alive = true;
    let timer: ReturnType<typeof setTimeout> | null = null;
    const started = Date.now();
    const tick = async () => {
      const latest = await fetchJob(jobId, sessionId);
      if (!alive) return;
      if (latest) {
        const latestStatus = jobStatusLabel(latest.status);
        if (isTerminalJobStatus(latest.status)) {
          applyJob(latest, true);
          return;
        }
        setActiveJob(latest);
        if (latestStatus === 'RUNNING') setNotice(`BioAlign job ${shortId(latest.id)} is running on the local bridge…`);
      }
      if (Date.now() - started > 120000) {
        setBusy(false);
        setError(`BioAlign job ${shortId(jobId)} did not settle within 120 s. Inspect Flight Recorder; no result is inferred.`);
        return;
      }
      timer = setTimeout(tick, 650);
    };
    timer = setTimeout(tick, 250);
    return () => {
      alive = false;
      if (timer) clearTimeout(timer);
    };
  }, [activeJobId, activeJobStatus, sessionId, result, applyJob]);

  const loadSavedJob = useCallback((jobId: string) => {
    const job = savedJobs.find((item) => item.id === jobId);
    if (!job) return;
    const hydrated = hydrateBioInputsFromJobParams(job.params_json);
    if (hydrated) {
      setMode(hydrated.mode);
      setQueryText(hydrated.queryText);
      setQueryChainId(hydrated.queryChain);
      setTargets(hydrated.targets);
      setMaskLowConfidence(hydrated.maskLowConfidence);
    } else {
      setMode('align');
      setQueryText('');
      setQueryChainId('');
      setTargets([{ id: 'target-1', text: '' }]);
      setMaskLowConfidence(true);
    }
    setSelectedBlockIndex(null);
    setSelectedResidue(null);
    setHoveredResidue(null);
    setShowAllBlocks(false);
    setViewMode('superposed');
    setYaw(-0.45);
    setPitch(0.28);
    setZoom(1);
    applyJob(job, false);
  }, [savedJobs, applyJob]);

  // Return to a session's latest settled BioAlign observation when the
  // operator reopens the surface. Never runs while another observation is open.
  useEffect(() => {
    if (autoHydratedRef.current || !sessionId || activeJob || result || hasDraftContent) return;
    if (savedJobs.length === 0) return;
    autoHydratedRef.current = true;
    const newest = savedJobs[0];
    if (!newest) return;
    const timer = setTimeout(() => loadSavedJob(newest.id), 0);
    return () => clearTimeout(timer);
  }, [sessionId, savedJobs, activeJob, result, hasDraftContent, loadSavedJob]);

  const handleModeChange = (next: BioMode) => {
    markDraftEdited();
    setMode(next);
    if ((next === 'align' || next === 'multimer' || next === 'local_motif') && targets.length === 0) {
      setTargets([{ id: 'target-1', text: '' }]);
    } else if (next === 'msta' && targets.length < 2) {
      setTargets((curr) => (curr.length >= 2 ? curr : [...curr, { id: `target-${curr.length + 1}`, text: '' }]));
    }
  };

  const handleLoadDemo = () => {
    markDraftEdited();
    setMode('align');
    setAlignmentMode('rigid');
    setQueryText(SAMPLE_QUERY);
    setQueryChainId('A');
    setQueryPaeJson('');
    setQueryDomainIndex(null);
    setTargets([{ id: 'target-1', text: SAMPLE_TARGET, chain: 'B' }]);
    setMaskLowConfidence(true);
    setNotice('Loaded the synthetic 18-residue helix demo (not real protein data). Replace it with a real PDB/mmCIF structure.');
  };

  const handleClear = () => {
    markDraftEdited();
    setMode('align');
    setAlignmentMode('rigid');
    setQueryText('');
    setQueryChainId('');
    setQueryPaeJson('');
    setQueryDomainIndex(null);
    setTargets([{ id: 'target-1', text: '' }]);
    setMaskLowConfidence(true);
  };

  const handleQueryChange = useCallback((value: string) => {
    markDraftEdited();
    setQueryText(value);
  }, [markDraftEdited]);

  const updateTarget = useCallback((index: number, patch: Partial<BioDraftTarget>) => {
    markDraftEdited();
    setTargets((current) => current.map((target, targetIndex) => (
      targetIndex === index ? { ...target, ...patch } : target
    )));
  }, [markDraftEdited]);

  const handleOptInFetch = async (slot: 'query' | 'target') => {
    const acc = fetchAccession.trim();
    if (!acc) return;
    setFetchBusy(true);
    setFetchStatus(null);
    const res = await fetchExternalBioStructure({
      session_id: sessionId || undefined,
      accession: acc,
      include_pae: slot === 'query',
    });
    setFetchBusy(false);
    if (!res.ok) {
      setFetchStatus(`Fetch refused: ${res.error}`);
      return;
    }
    if (slot === 'query') {
      markDraftEdited();
      setQueryText(res.data);
      if (res.pae_json) setQueryPaeJson(res.pae_json);
    } else {
      updateTarget(0, { id: res.structure.id || acc, text: res.data });
    }
    setFetchStatus(`Loaded ${res.structure.id} (${roundTripBytesLabel(res.structure.bytes)}) into ${slot}.`);
  };

  useEffect(() => {
    if (!sessionId) return;
    let alive = true;
    void fetchBioConjectures(sessionId).then((res) => {
      if (alive && res.ok) setConjectures(res.conjectures);
    });
    return () => { alive = false; };
  }, [sessionId]);
  const visibleConjectures = useMemo(
    () => (sessionId ? conjectures.filter((c) => c.session_id === sessionId) : []),
    [sessionId, conjectures],
  );

  const handleRegisterConjecture = async () => {
    if (!sessionId || !result || !activeHit) return;
    setConjectureBusy(true);
    setConjectureStatus(null);
    const qId = result.query?.id || activeHit.query_id || 'query';
    const res = await createBioConjecture({
      session_id: sessionId,
      bio_align_job_id: activeJob?.id,
      title: `Structural lead: ${qId} vs ${activeHit.target_id}`,
      hypothesis: falsifier.trim() || defaultBioFalsifier(result, activeHit),
      query_id: qId,
      target_id: activeHit.target_id,
      tm_score: activeHit.tm_score,
      lddt_ca: activeHit.lddt_ca ?? undefined,
    });
    setConjectureBusy(false);
    if (!res.ok) {
      setConjectureStatus(`Conjecture refused: ${res.error}`);
      return;
    }
    setConjectures((prev) => [res.conjecture, ...prev]);
    setConjectureStatus(`Registered typed biological conjecture ${res.conjecture.id} (status=untested, claimable=false).`);
  };

  const addTarget = () => {
    markDraftEdited();
    setTargets((current) => {
      if (current.length >= BIO_MAX_TARGETS) return current;
      let number = current.length + 1;
      const ids = new Set(current.map((target) => target.id.trim()));
      while (ids.has(`target-${number}`)) number += 1;
      return [...current, { id: `target-${number}`, text: '' }];
    });
  };

  const removeTarget = (index: number) => {
    markDraftEdited();
    setTargets((current) => (current.length <= 1 ? current : current.filter((_, targetIndex) => targetIndex !== index)));
  };

  const handleRun = async () => {
    if (!sessionId) {
      setError('Select a campaign session before running BioAlign.');
      return;
    }
    if (!specDraft.ok) {
      setError(specDraft.error);
      return;
    }
    resetObservation();
    setBusy(true);
    setViewMode('query');
    const requestId = `bio-studio-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`;
    const submitted = await runExperiment(sessionId, specDraft.spec, requestId);
    if (!submitted.ok || !submitted.job) {
      setBusy(false);
      setError(submitted.error || 'BioAlign launch was refused before a job was created.');
      return;
    }
    setActiveJob(submitted.job);
    setNotice(`BioAlign job ${shortId(submitted.job.id)} submitted on the governed local rail.`);
  };

  const activeTargetMetadata = activeHit ? result?.targets.find((target) => target.id === activeHit.target_id) ?? null : null;

  const effectiveView: StructureView = useMemo(() => {
    if (viewMode === 'superposed' && (!result || !displayQueryChain || !displayTargetChain)) {
      return displayQueryChain ? 'query' : displayTargetChain ? 'target' : 'query';
    }
    if (viewMode === 'target' && !displayTargetChain) return displayQueryChain ? 'query' : 'target';
    if (viewMode === 'query' && !displayQueryChain) return displayTargetChain ? 'target' : 'query';
    return viewMode;
  }, [viewMode, result, displayQueryChain, displayTargetChain]);

  const geometry = useMemo(() => {
    const queryPoints: Array<[number, number, number]> = effectiveView === 'target' || !displayQueryChain
      ? []
      : displayQueryChain.residues.map((residue) => [residue.x, residue.y, residue.z]);
    const targetPoints: Array<[number, number, number]> = effectiveView === 'query' || !displayTargetChain
      ? []
      : displayTargetChain.residues.map((residue) => {
        const point: [number, number, number] = [residue.x, residue.y, residue.z];
        if (!activeHit || effectiveView !== 'superposed') return point;
        return transformBioPoint(point, activeHit.rotation, activeHit.translation);
      });
    const combined = [...queryPoints, ...targetPoints];
    const projected = projectBioCloud(combined, VIEW_W, VIEW_H, yaw, pitch, zoom);
    return {
      queryProjected: projected.points.slice(0, queryPoints.length),
      targetProjected: projected.points.slice(queryPoints.length),
    };
  }, [effectiveView, displayQueryChain, displayTargetChain, activeHit, yaw, pitch, zoom]);

  const overlayConnectors = useMemo(() => {
    if (!selectedBlock || effectiveView !== 'superposed' || !alignmentMap) return [];
    const out: Array<{ from: BioProjectedPoint; to: BioProjectedPoint }> = [];
    for (const pair of selectedBlock.pairs.slice(0, 48)) {
      const from = geometry.queryProjected[pair.qIdx];
      const to = geometry.targetProjected[pair.tIdx];
      if (from && to) out.push({ from, to });
    }
    return out;
  }, [selectedBlock, effectiveView, alignmentMap, geometry]);

  const focusedRef = hoveredResidue ?? selectedResidue;
  const focusedResidue = focusedRef
    ? (focusedRef.role === 'query' ? displayQueryChain : displayTargetChain)?.residues[focusedRef.index] ?? null
    : null;
  const pairedIndex = focusedRef
    ? focusedRef.role === 'query'
      ? pairIndex.queryToTarget.get(focusedRef.index)
      : pairIndex.targetToQuery.get(focusedRef.index)
    : undefined;
  const pairedResidue = pairedIndex !== undefined && focusedRef
    ? (focusedRef.role === 'query' ? displayTargetChain : displayQueryChain)?.residues[pairedIndex] ?? null
    : null;

  const queryColorByConfidence = effectiveView === 'query' && Boolean(queryPreview?.ok && queryPreview.predicted);
  const targetColorByConfidence = effectiveView === 'target' && Boolean(activeTargetModel?.preview?.ok && activeTargetModel.preview.predicted);
  const alignedQuery = useMemo(
    () => (effectiveView === 'superposed' && alignmentMap && alignmentMap.pairs.length > 0
      ? new Set(alignmentMap.pairs.map((pair) => pair.qIdx))
      : null),
    [effectiveView, alignmentMap],
  );
  const alignedTarget = useMemo(
    () => (effectiveView === 'superposed' && alignmentMap && alignmentMap.pairs.length > 0
      ? new Set(alignmentMap.pairs.map((pair) => pair.tIdx))
      : null),
    [effectiveView, alignmentMap],
  );

  const visibleBlocks = useMemo(() => {
    if (!alignmentMap) return [];
    const list = alignmentMap.blocks;
    return showAllBlocks ? list : list.slice(0, 6);
  }, [alignmentMap, showAllBlocks]);

  const validationBrief = useMemo(() => {
    if (!result || !activeHit) return '';
    return buildBioValidationBrief({
      result,
      hit: activeHit,
      falsifier,
      generatedAt: briefGeneratedAt,
      jobId: activeJob?.id,
    });
  }, [result, activeHit, falsifier, briefGeneratedAt, activeJob?.id]);

  const unsavedFalsifier = Boolean(falsifier.trim() && !hypothesisStatus);
  useEffect(() => {
    if (!unsavedFalsifier || typeof window === 'undefined') return;
    const onBeforeUnload = (event: BeforeUnloadEvent) => {
      event.preventDefault();
      event.returnValue = '';
    };
    window.addEventListener('beforeunload', onBeforeUnload);
    return () => window.removeEventListener('beforeunload', onBeforeUnload);
  }, [unsavedFalsifier]);

  const handleCopyBrief = async () => {
    if (!validationBrief) return;
    try {
      await navigator.clipboard.writeText(validationBrief);
      setCopyStatus('Validation brief copied. It remains a local draft, not a ledger claim.');
    } catch {
      setCopyStatus('Clipboard unavailable — select the brief preview below to copy it manually.');
    }
  };

  const handleSaveHypothesis = async () => {
    if (!sessionId) {
      setHypothesisError('Select a campaign session before saving a hypothesis draft.');
      return;
    }
    if (!result || !activeHit) {
      setHypothesisError('Run or load a BioAlign observation before saving a hypothesis draft.');
      return;
    }
    const proposedTest = falsifier.trim();
    if (!proposedTest) {
      setHypothesisError('Write a proposed falsifying test before saving the hypothesis draft.');
      return;
    }
    setHypothesisBusy(true);
    setHypothesisError(null);
    setHypothesisStatus(null);
    const queryId = result.query?.id || activeHit.query_id || 'query';
    const statement = `Structural similarity between query ${queryId} and target ${activeHit.target_id} (TM-score ${formatDecimal(activeHit.tm_score, 3)}, ${activeHit.aligned_residues} aligned C-alpha residues, RMSD ${formatDecimal(activeHit.rmsd, 2)} A) is a computational lead; test whether it predicts a shared function or interaction before treating it as biological evidence.`;
    const rationale = `BioAlign computational observation only (job ${activeJob?.id ?? 'unrecorded'}; input SHA-256 ${result.input_sha256 || 'not recorded'}; claimable=false, measured=false, hardware=false, experimental_validation=${result.experimental_validation}).`;
    const experimentHint = `mode=${result.mode}; query=${queryId}; target=${activeHit.target_id}; aligned_residues=${activeHit.aligned_residues}; tm_score=${formatDecimal(activeHit.tm_score, 4)}; input_sha256=${result.input_sha256 || 'not-recorded'}`;
    const response = await generateHypotheses(sessionId, {
      statement,
      rationale,
      falsifier: proposedTest,
      experiment_kind: 'bio_align',
      experiment_hint: experimentHint,
    });
    setHypothesisBusy(false);
    if (!response.ok) {
      setHypothesisError(response.error || 'Hypothesis draft refused');
      return;
    }
    const saved = response.data.hypotheses?.[0];
    if (saved) {
      setHypothesisStatus(`Saved proposed hypothesis ${saved.id} (status ${saved.status || 'proposed'}, source ${saved.source || 'manual'}). It is a hypothesis draft, not a claim or discovery.`);
    } else {
      setHypothesisStatus('Hypothesis draft already exists in this session; no duplicate was written and no claim was created.');
    }
  };

  const selectedRecord = result ? result.query : null;
  const viewLabel = effectiveView === 'superposed' ? 'Superposed query + target' : effectiveView === 'target' ? 'Target preview' : 'Query preview';

  return (
    <div data-testid="bioalign-studio" className="space-y-4 min-w-0">
      <header className="relative overflow-hidden rounded-panel border border-border bg-surface p-4 sm:p-5">
        <div className="pointer-events-none absolute inset-y-0 right-0 hidden w-1/2 opacity-60 lg:block" aria-hidden="true">
          <svg viewBox="0 0 420 180" className="h-full w-full" preserveAspectRatio="none">
            <path d="M0 150 C 110 20, 250 170, 420 36" fill="none" stroke="var(--chart-1)" strokeOpacity={0.28} strokeWidth={1.5} />
            <path d="M0 112 C 130 30, 280 146, 420 76" fill="none" stroke="var(--chart-8)" strokeOpacity={0.32} strokeWidth={1.5} />
            <path d="M0 62 C 140 155, 290 22, 420 118" fill="none" stroke="var(--chart-2)" strokeOpacity={0.24} strokeWidth={1.2} strokeDasharray="4 7" />
            {[0, 1, 2, 3, 4, 5, 6].map((index) => (
              <line
                key={index}
                x1={40 + index * 58}
                y1={22 + (index % 2) * 24}
                x2={54 + index * 56}
                y2={158 - (index % 3) * 18}
                stroke="var(--color-border-strong)"
                strokeOpacity={0.42}
                strokeWidth={1}
              />
            ))}
          </svg>
        </div>
        <div className="relative space-y-3">
          <div className="flex flex-wrap items-center gap-2">
            <Badge tone="info"><Dna className="mr-1 inline h-3 w-3" aria-hidden="true" />BioAlign Studio</Badge>
            <Badge tone="warning">Computational lead only</Badge>
            {wasmPreviewTm !== null && (
              <Badge tone="info" data-testid="bioalign-wasm-preview">
                Blood Wasm32 preview TM≈{formatDecimal(wasmPreviewTm, 3)}
              </Badge>
            )}
            <span className="font-code text-caption uppercase tracking-wider text-muted">
              structure-led conjectures · linked evidence · honest gates
            </span>
          </div>
          <div className="max-w-3xl space-y-1">
            <h2 className="text-title-large font-semibold text-text">Read structure before you argue biology.</h2>
            <p className="text-body text-muted">
              Link a C-alpha trace, a sequence alignment mosaic, and an evidence ledger in one place.
              BioAlign records a deterministic computational observation; it never promotes similarity to a
              discovery or experimental claim.
            </p>
          </div>
          <ol className="grid gap-2 sm:grid-cols-4" aria-label="BioAlign workflow">
            {[
              { n: '01', title: 'Frame specimens', detail: 'Paste query and targets', active: !result && !activeJob },
              { n: '02', title: 'Observe structure', detail: 'Rotate linked Cα loom', active: Boolean(activeQueryChain || result) },
              { n: '03', title: 'Compare evidence', detail: 'TM-score · RMSD · blocks', active: Boolean(result) },
              { n: '04', title: 'Draft a test', detail: 'Falsifier, not a claim', active: Boolean(result) },
            ].map((step) => (
              <li
                key={step.n}
                className={`rounded-inset border px-2.5 py-2 ${step.active ? 'border-info-edge bg-info-wash' : 'border-border bg-card'}`}
              >
                <div className="flex items-center gap-1.5">
                  <span className="font-code text-caption text-muted">{step.n}</span>
                  <span className="text-label font-medium text-text">{step.title}</span>
                </div>
                <p className="text-caption text-muted">{step.detail}</p>
              </li>
            ))}
          </ol>
        </div>
      </header>

      <div className="grid gap-4 xl:grid-cols-[17.5rem_minmax(0,1fr)_18.5rem]">
        {/* Specimen Bay */}
        <section aria-labelledby="bio-specimen-title" className="min-w-0 space-y-3 rounded-card border border-border bg-surface p-4">
          <div className="space-y-0.5">
            <div className="flex items-center gap-1.5">
              <Layers className="h-4 w-4 text-info-ink" aria-hidden="true" />
              <h3 id="bio-specimen-title" className="text-label font-semibold text-text">Specimen Bay</h3>
            </div>
            <p className="text-caption text-muted">Inline text only · no filesystem paths · server parsing is authoritative.</p>
          </div>

          <SegmentedControl
            label="BioAlign experiment mode"
            value={mode}
            onChange={(next) => handleModeChange(next as BioMode)}
            segments={[
              { value: 'align', label: 'Align pair' },
              { value: 'search', label: `Search (≤${BIO_MAX_TARGETS})` },
              { value: 'multimer', label: 'Multimer' },
              { value: 'local_motif', label: 'Motif' },
              { value: 'msta', label: 'MSTA' },
            ]}
          />

          {(mode === 'align' || mode === 'search') && (
            <Select
              label="Alignment geometry mode"
              value={alignmentMode}
              onChange={(event) => {
                markDraftEdited();
                setAlignmentMode(event.target.value as BioAlignmentMode);
              }}
              options={[
                { value: 'rigid', label: 'Rigid Cα (TM-align style)' },
                { value: 'flexible', label: 'Flexible hinge / multi-domain' },
                { value: 'circular_permutation', label: 'Circular permutation (2M cyclic)' },
                { value: 'auto', label: 'Auto (best of rigid / flex / CP)' },
              ]}
            />
          )}

          <div className="space-y-1.5 rounded-card border border-border bg-card p-2.5">
            <div className="flex items-center gap-1.5 font-code text-caption uppercase tracking-wider text-muted">
              <Globe className="h-3 w-3" aria-hidden="true" /> Opt-in PDB / AlphaFold fetch
            </div>
            <div className="flex gap-1.5 items-center">
              <Field
                label="PDB or AlphaFold accession"
                hideLabel
                value={fetchAccession}
                onChange={(event) => setFetchAccession(event.target.value)}
                placeholder="1MBO or P04637"
                className="min-w-0 flex-1"
              />
              <Button variant="secondary" size="compact" disabled={fetchBusy || !fetchAccession.trim()} onClick={() => void handleOptInFetch('query')}>
                Query
              </Button>
              <Button variant="secondary" size="compact" disabled={fetchBusy || !fetchAccession.trim()} onClick={() => void handleOptInFetch('target')}>
                Target
              </Button>
            </div>
            {fetchStatus && <p className="text-caption text-muted">{fetchStatus}</p>}
          </div>

          <div className="space-y-2 rounded-card border border-border bg-card p-3">
            <div className="flex items-center justify-between gap-2">
              <span className="font-code text-caption uppercase tracking-wider text-muted">Query specimen</span>
              <Badge tone="neutral">id query</Badge>
            </div>
            <FastStructureInput
              label="Query structure (PDB or mmCIF)"
              uploadTestId="bio-upload-query"
              value={queryText}
              onChange={handleQueryChange}
              rows={4}
              placeholder="Paste first-model PDB/mmCIF protein text, upload .pdb/.cif/.gz, or load the synthetic helix demo."
              hint={`${roundTripBytesLabel(utf8Bytes(queryText))} · max ${roundTripBytesLabel(BIO_MAX_STRUCTURE_BYTES)}`}
            />
            {queryPreview?.ok && queryPreview.chains.length > 1 && (
              <Select
                label="Query chain"
                value={queryChainId === '__ALL__' ? '__ALL__' : (activeQueryChain?.id ?? '')}
                onChange={(event) => {
                  markDraftEdited();
                  setQueryChainId(event.target.value);
                }}
                options={[
                  ...queryPreview.chains.map((chain) => ({
                    value: chain.id,
                    label: `Chain ${chain.id} · ${chain.residues.length} Cα`,
                  })),
                  { value: '__ALL__', label: `All ${queryPreview.chains.length} chains merged (${queryPreview.chains.map((c) => c.id).join('+')})` },
                ]}
              />
            )}
            <div className="flex flex-wrap items-center gap-2">
              <label className="inline-flex cursor-pointer items-center gap-1 rounded-inset border border-border bg-surface px-2 py-1 text-caption text-muted hover:text-text">
                <Upload className="h-3 w-3" aria-hidden="true" />
                {queryPaeJson ? `PAE loaded (${roundTripBytesLabel(utf8Bytes(queryPaeJson))})` : 'Attach PAE .json'}
                <FileInput
                  accept=".json"
                  className="sr-only"
                  aria-label="Upload query PAE JSON"
                  onChange={(event) => {
                    const f = event.target.files?.[0];
                    if (f) {
                      void f.text().then((t) => {
                        markDraftEdited();
                        setQueryPaeJson(t);
                      });
                    }
                    event.target.value = '';
                  }}
                />
              </label>
              {queryPaeJson && (
                <Select
                  label="PAE domain"
                  hideLabel
                  value={queryDomainIndex ? String(queryDomainIndex) : ''}
                  onChange={(event) => {
                    markDraftEdited();
                    setQueryDomainIndex(event.target.value ? Number(event.target.value) : null);
                  }}
                  options={[
                    { value: '', label: 'Full chain (all PAE domains)' },
                    { value: '1', label: 'PAE Domain 1' },
                    { value: '2', label: 'PAE Domain 2' },
                    { value: '3', label: 'PAE Domain 3' },
                    { value: '4', label: 'PAE Domain 4' },
                  ]}
                />
              )}
            </div>
            <SpecimenInsight
              preview={queryPreview}
              chain={activeQueryChain}
              bytes={utf8Bytes(queryText)}
              emptyHint="Paste or upload a first-model protein chain to see its Cα trace and confidence preview."
            />
          </div>

          {singleTargetMode ? (
            <div className="space-y-2 rounded-card border border-border bg-card p-3">
              <div className="flex items-center justify-between gap-2">
                <span className="font-code text-caption uppercase tracking-wider text-muted">Target specimen</span>
                <Badge tone="neutral">1 target</Badge>
              </div>
              <Field
                label="Target 1 ID"
                value={targets[0]?.id ?? ''}
                onChange={(event) => updateTarget(0, { id: event.target.value })}
                placeholder="e.g. 1ash"
              />
              <FastStructureInput
                label="Target 1 structure (PDB or mmCIF)"
                uploadTestId="bio-upload-target-1"
                value={targets[0]?.text ?? ''}
                onChange={(next) => updateTarget(0, { text: next })}
                onUploadFilename={(stem) => updateTarget(0, { id: stem })}
                rows={4}
                placeholder="Paste or upload the target protein chain."
                hint={`max ${roundTripBytesLabel(BIO_MAX_STRUCTURE_BYTES)} per structure`}
              />
              {targetModels[0]?.preview?.ok && targetModels[0].preview.chains.length > 1 && (
                <Select
                  label="Target 1 chain"
                  value={targets[0]?.chain === '__ALL__' ? '__ALL__' : (targetModels[0].resolvedChain?.id ?? '')}
                  onChange={(event) => updateTarget(0, { chain: event.target.value })}
                  options={[
                    ...targetModels[0].preview.chains.map((chain) => ({
                      value: chain.id,
                      label: `Chain ${chain.id} · ${chain.residues.length} Cα`,
                    })),
                    {
                      value: '__ALL__',
                      label: `All ${targetModels[0].preview.chains.length} chains merged (${targetModels[0].preview.chains.map((c) => c.id).join('+')})`,
                    },
                  ]}
                />
              )}
              <SpecimenInsight
                preview={targetModels[0]?.preview ?? null}
                chain={targetModels[0]?.resolvedChain ?? null}
                bytes={utf8Bytes(targets[0]?.text ?? '')}
                emptyHint="Paste or upload the target protein chain to preview it."
              />
            </div>
          ) : (
            <div className="space-y-2">
              {targetModels.map((target, index) => (
                <div key={`${index}-${target.id}`} className="space-y-2 rounded-card border border-border bg-card p-3">
                  <div className="flex items-center justify-between gap-2">
                    <span className="font-code text-caption uppercase tracking-wider text-muted">Target {index + 1}</span>
                    <IconButton
                      label={`Remove target ${index + 1}`}
                      disabled={targets.length <= 1}
                      onClick={() => removeTarget(index)}
                    >
                      <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                    </IconButton>
                  </div>
                  <Field
                    label={`Target ${index + 1} ID`}
                    value={target.id}
                    onChange={(event) => updateTarget(index, { id: event.target.value })}
                    placeholder={`target-${index + 1}`}
                  />
                  <FastStructureInput
                    label={`Target ${index + 1} structure (PDB or mmCIF)`}
                    uploadTestId={`bio-upload-target-${index + 1}`}
                    value={target.text}
                    onChange={(next) => updateTarget(index, { text: next })}
                    onUploadFilename={(stem) => updateTarget(index, { id: stem })}
                    rows={3}
                    placeholder="Paste or upload a target protein chain."
                    hint={`max ${roundTripBytesLabel(BIO_MAX_STRUCTURE_BYTES)} per structure`}
                  />
                  {target.preview?.ok && target.preview.chains.length > 1 && (
                    <Select
                      label={`Target ${index + 1} chain`}
                      value={target.chain === '__ALL__' ? '__ALL__' : (target.resolvedChain?.id ?? '')}
                      onChange={(event) => updateTarget(index, { chain: event.target.value })}
                      options={[
                        ...target.preview.chains.map((chain) => ({
                          value: chain.id,
                          label: `Chain ${chain.id} · ${chain.residues.length} Cα`,
                        })),
                        {
                          value: '__ALL__',
                          label: `All ${target.preview.chains.length} chains merged (${target.preview.chains.map((c) => c.id).join('+')})`,
                        },
                      ]}
                    />
                  )}
                  <SpecimenInsight
                    preview={target.preview}
                    chain={target.resolvedChain}
                    bytes={utf8Bytes(target.text)}
                    emptyHint="Paste or upload a target chain to preview it."
                  />
                </div>
              ))}
              <Button
                variant="secondary"
                size="compact"
                onClick={addTarget}
                disabled={targets.length >= BIO_MAX_TARGETS}
                className="w-full"
              >
                <Plus className="h-3.5 w-3.5" aria-hidden="true" /> Add target ({targets.length}/{BIO_MAX_TARGETS})
              </Button>
            </div>
          )}

          <Checkbox
            label="Mask low-confidence pLDDT stretches (server-side Viterbi heuristic)"
            checked={maskLowConfidence}
            onChange={(event) => {
              markDraftEdited();
              setMaskLowConfidence(event.target.checked);
            }}
          />
          <Checkbox
            label="Emit superposed PDB & orthogonal sequence alignment"
            checked={includeSuperposedPdb}
            onChange={(event) => {
              markDraftEdited();
              setIncludeSuperposedPdb(event.target.checked);
              setIncludeSequenceAlignment(event.target.checked);
            }}
          />
          <p className="text-caption text-muted">
            Bounds: {roundTripBytesLabel(BIO_MAX_STRUCTURE_BYTES)}/structure · {roundTripBytesLabel(BIO_MAX_TOTAL_BYTES)} total ·
            {' '}{BIO_MIN_CHAIN_RESIDUES}–{BIO_MAX_CHAIN_RESIDUES} residues/chain · ≤{BIO_MAX_TARGETS} targets ·
            all inputs inline; no URLs or paths.
          </p>
          {runBlocker && (
            <p role="status" className="rounded-inset border border-warning-edge bg-warning-wash px-2 py-1.5 text-caption text-warning-ink">
              {runBlocker}
            </p>
          )}
          {!sessionId && (
            <p role="status" className="rounded-inset border border-border bg-card px-2 py-1.5 text-caption text-muted">
              Select a campaign session to launch a governed BioAlign job.
            </p>
          )}
          <div className="flex flex-wrap gap-2">
            <Button variant="primary" size="compact" pending={busy} disabled={busy || !sessionId || !specDraft.ok || Boolean(previewBlocker)} onClick={() => void handleRun()}>
              <Play className="h-3.5 w-3.5" aria-hidden="true" /> Run BioAlign
            </Button>
            <Button variant="secondary" size="compact" disabled={busy} onClick={handleLoadDemo}>
              Load synthetic helix demo
            </Button>
            <Button variant="ghost" size="compact" disabled={busy} onClick={handleClear}>
              Clear
            </Button>
          </div>
          {runBlocker === null && !hasDraftContent && (
            <p className="text-caption text-muted">
              Start by pasting a PDB/mmCIF structure, or load the explicitly labelled synthetic helix demo.
            </p>
          )}
        </section>

        {/* Observation Deck */}
        <section aria-labelledby="bio-observation-title" className="min-w-0 space-y-3 rounded-card border border-border bg-surface p-4">
          <div className="flex flex-wrap items-start justify-between gap-2">
            <div className="space-y-0.5">
              <div className="flex items-center gap-1.5">
                <Activity className="h-4 w-4 text-info-ink" aria-hidden="true" />
                <h3 id="bio-observation-title" className="text-label font-semibold text-text">Observation Deck</h3>
              </div>
              <p className="text-caption text-muted">
                {result ? `${viewLabel} · server fit loaded` : `${viewLabel} · client preview (authoritative server fit pending)`}
              </p>
            </div>
            <div className="flex flex-wrap items-center gap-1.5">
              <IconButton label="Rotate structure left" onClick={() => setYaw((value) => clamp(value - 0.22, -6.4, 6.4))}>
                <RotateCcw className="h-3.5 w-3.5" aria-hidden="true" />
              </IconButton>
              <IconButton label="Rotate structure right" onClick={() => setYaw((value) => clamp(value + 0.22, -6.4, 6.4))}>
                <RotateCw className="h-3.5 w-3.5" aria-hidden="true" />
              </IconButton>
              <IconButton label="Zoom structure in" onClick={() => setZoom((value) => clamp(value + 0.12, 0.65, 1.9))}>
                <ZoomIn className="h-3.5 w-3.5" aria-hidden="true" />
              </IconButton>
              <IconButton label="Zoom structure out" onClick={() => setZoom((value) => clamp(value - 0.12, 0.65, 1.9))}>
                <ZoomOut className="h-3.5 w-3.5" aria-hidden="true" />
              </IconButton>
              <Button
                variant="ghost"
                size="compact"
                onClick={() => {
                  setYaw(-0.45);
                  setPitch(0.28);
                  setZoom(1);
                }}
              >
                Reset view
              </Button>
            </div>
          </div>

          <SegmentedControl
            label="Structure view"
            value={effectiveView}
            onChange={(next) => setViewMode(next as StructureView)}
            segments={[
              { value: 'query', label: 'Query', disabled: !displayQueryChain },
              { value: 'superposed', label: 'Superpose', disabled: !result || !displayQueryChain || !displayTargetChain },
              { value: 'target', label: 'Target', disabled: !displayTargetChain },
            ]}
          />

          <BioStructureViewport
            queryProjected={geometry.queryProjected}
            targetProjected={geometry.targetProjected}
            queryChain={effectiveView === 'target' ? null : displayQueryChain}
            targetChain={effectiveView === 'query' ? null : displayTargetChain}
            queryColorByConfidence={queryColorByConfidence}
            targetColorByConfidence={targetColorByConfidence}
            alignedQuery={alignedQuery}
            alignedTarget={alignedTarget}
            connectors={overlayConnectors}
            selected={selectedResidue}
            hovered={hoveredResidue}
            onHover={setHoveredResidue}
            onSelect={selectResidueRef}
            yaw={yaw}
            pitch={pitch}
            onYawChange={setYaw}
            onPitchChange={setPitch}
            ariaLabel={
              geometry.queryProjected.length + geometry.targetProjected.length > 0
                ? `${viewLabel}: ${displayQueryChain && effectiveView !== 'target' ? `${displayQueryChain.residues.length} query residues` : ''}${effectiveView === 'superposed' ? ' and ' : ''}${displayTargetChain && effectiveView !== 'query' ? `${displayTargetChain.residues.length} target residues` : ''}. Interactive C-alpha structure viewer; drag or use arrow keys.`
                : 'BioAlign structure viewer with no coordinates loaded.'
            }
            emptyTitle={result ? 'Structure geometry unavailable for this saved result' : 'No structure to observe yet'}
            emptyBody={
              result
                ? 'The observation metrics are valid, but the saved job did not carry the raw input structures needed to draw the linked trace. Rerun with the structures loaded.'
                : 'Paste a PDB/mmCIF query in Specimen Bay, or load the synthetic helix demo, to inspect its C-alpha trace before running BioAlign.'
            }
          />

          {maskSummary && (
            <p role="status" data-testid="bio-mask-summary" className="rounded-inset border border-info-edge bg-info-wash px-2.5 py-1.5 text-caption text-info-ink">
              pLDDT mask applied · {maskSummary}
            </p>
          )}

          <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-caption text-muted" aria-label="Structure viewer legend">
            {effectiveView !== 'target' && (
              <span className="inline-flex items-center gap-1.5">
                <span className="h-2 w-2 rounded-capsule" style={{ background: 'var(--chart-1)' }} aria-hidden="true" />
                Query Cα
              </span>
            )}
            {effectiveView !== 'query' && (
              <span className="inline-flex items-center gap-1.5">
                <span className="h-2 w-2 rounded-capsule" style={{ background: 'var(--chart-2)' }} aria-hidden="true" />
                {effectiveView === 'superposed' ? 'Target fit' : 'Target Cα'}
              </span>
            )}
            {effectiveView === 'superposed' && alignedQuery && alignedTarget && (
              <span className="inline-flex items-center gap-1.5">
                <span className="h-2 w-2 rounded-capsule" style={{ background: 'var(--color-accent)' }} aria-hidden="true" />
                Aligned residues · highlighted
              </span>
            )}
            {(queryColorByConfidence || targetColorByConfidence) && (
              <span className="inline-flex flex-wrap items-center gap-1.5">
                <span>pLDDT:</span>
                {[
                  ['high', '≥90'],
                  ['medium', '70–89'],
                  ['low', '50–69'],
                  ['very-low', '<50'],
                ].map(([level, label]) => (
                  <span key={level} className="inline-flex items-center gap-1">
                    <span className="h-2 w-2 rounded-capsule" style={{ background: confidenceCssColor(level as BioResidueConfidenceLevel) }} aria-hidden="true" />
                    {label}
                  </span>
                ))}
              </span>
            )}
            <span className="text-faint">Cα only · no all-atom surface or ligand view</span>
          </div>

          {focusedResidue && (
            <div
              role="status"
              aria-live="polite"
              data-testid="bio-residue-focus"
              className="rounded-inset border border-border bg-card px-2.5 py-2 text-caption"
            >
              <span className="font-code text-label-secondary">
                {focusedRef?.role === 'query' ? 'Query' : 'Target'} chain {(focusedRef?.role === 'query' ? displayQueryChain : displayTargetChain)?.id ?? '—'} · residue {focusedResidue.label} ({focusedResidue.name})
              </span>
              {pairedResidue ? (
                <span className="text-muted">
                  {' '}↔ {(focusedRef?.role === 'query' ? displayTargetChain : displayQueryChain)?.id ?? '—'} residue {pairedResidue.label} ({pairedResidue.name})
                </span>
              ) : (
                <span className="text-muted"> · not in the aligned pair map</span>
              )}
            </div>
          )}

          <div className="space-y-2 rounded-card border border-border bg-card p-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div>
                <div className="text-label font-semibold text-text">Alignment Loom</div>
                <p className="text-caption text-muted">
                  {alignmentMap
                    ? `${alignmentMap.pairs.length} aligned pairs · ${alignmentMap.blocks.length} contiguous blocks · linked to the trace above`
                    : 'Run BioAlign to map aligned residue blocks across query and target.'}
                </p>
              </div>
              {alignmentMap && alignmentMap.blocks.length > 0 && (
                <Badge tone="info"><Dna className="mr-1 inline h-3 w-3" aria-hidden="true" />{alignmentMap.blocks.length} blocks</Badge>
              )}
            </div>
            {!result && (
              <p className="text-caption text-muted">
                The mosaic stays empty until a governed server result exists; the preview above never substitutes for an alignment record.
              </p>
            )}
            {result && !alignmentMap && (
              <p role="status" className="text-caption text-warning-ink">
                Residue-pair map unavailable for this observation (no pairs or preview chain mismatch). Metrics remain valid; rerun to link residues.
              </p>
            )}
            {result && alignmentMap && (
              <>
                {alignmentMap.pairs.length > 0 ? (
                  <svg
                    viewBox="0 0 720 116"
                    role="img"
                    aria-label="Alignment mosaic: aligned residue ribbons connect query positions on the top track to target positions on the bottom track"
                    className="block h-auto w-full rounded-inset border border-border bg-canvas"
                  >
                    <line x1={24} y1={30} x2={696} y2={30} stroke="var(--color-border-strong)" strokeWidth={1} />
                    <line x1={24} y1={86} x2={696} y2={86} stroke="var(--color-border-strong)" strokeWidth={1} />
                    <text x={24} y={18} fontSize={10} fill="var(--color-muted)" fontFamily="monospace">
                      Query chain {resultQueryChain?.id} · {resultQueryChain?.residues.length} Cα
                    </text>
                    <text x={24} y={108} fontSize={10} fill="var(--color-muted)" fontFamily="monospace">
                      Target chain {resultTargetChain?.id} · {resultTargetChain?.residues.length} Cα
                    </text>
                    {alignmentMap.blocks.map((block, index) => {
                      const qLen = Math.max(resultQueryChain?.residues.length ?? 1, 1);
                      const tLen = Math.max(resultTargetChain?.residues.length ?? 1, 1);
                      const xq0 = 24 + (block.qStart / Math.max(qLen - 1, 1)) * 672;
                      const xq1 = 24 + (block.qEnd / Math.max(qLen - 1, 1)) * 672;
                      const xt0 = 24 + (block.tStart / Math.max(tLen - 1, 1)) * 672;
                      const xt1 = 24 + (block.tEnd / Math.max(tLen - 1, 1)) * 672;
                      const selected = selectedBlockIndex === index;
                      const width = Math.max(2.5, Math.min(14, 2.5 + block.pairs.length * 0.18));
                      const x0q = Math.min(xq0, xq1);
                      const x1q = Math.max(xq0, xq1);
                      const x0t = Math.min(xt0, xt1);
                      const x1t = Math.max(xt0, xt1);
                      return (
                        <g
                          key={index}
                          onClick={() => selectBlock(index)}
                          style={{ cursor: 'pointer' }}
                        >
                          <path
                            d={`M ${x0q} 30 L ${x1q} 30 L ${x1t} 86 L ${x0t} 86 Z`}
                            fill={selected ? 'var(--color-accent)' : 'var(--chart-8)'}
                            fillOpacity={selected ? 0.42 : 0.16}
                            stroke={selected ? 'var(--color-accent)' : 'var(--chart-8)'}
                            strokeOpacity={selected ? 0.9 : 0.55}
                            strokeWidth={width}
                            strokeLinejoin="round"
                          />
                          <title>
                            Block {index + 1}: query {block.pairs[0]?.qLabel}–{block.pairs[block.pairs.length - 1]?.qLabel} ↔ target {block.pairs[0]?.tLabel}–{block.pairs[block.pairs.length - 1]?.tLabel} ({block.pairs.length} pairs)
                          </title>
                        </g>
                      );
                    })}
                  </svg>
                ) : (
                  <p className="text-caption text-muted">No residue pairs were returned for this hit (limit or incompatible inputs).</p>
                )}
                {alignmentMap.blocks.length > 0 && (
                  <div className="flex flex-wrap gap-1.5" role="group" aria-label="Alignment blocks">
                    {visibleBlocks.map((block, index) => {
                      const first = block.pairs[0];
                      const last = block.pairs[block.pairs.length - 1];
                      return (
                        <Button
                          key={index}
                          variant={selectedBlockIndex === index ? 'primary' : 'secondary'}
                          size="compact"
                          aria-pressed={selectedBlockIndex === index}
                          onClick={() => selectBlock(index)}
                        >
                          B{index + 1} · {block.pairs.length} pairs · Q {first?.qLabel}–{last?.qLabel} ↔ T {first?.tLabel}–{last?.tLabel}
                        </Button>
                      );
                    })}
                    {alignmentMap.blocks.length > 6 && (
                      <Button variant="ghost" size="compact" onClick={() => setShowAllBlocks((value) => !value)}>
                        {showAllBlocks ? 'Show fewer blocks' : `Show all ${alignmentMap.blocks.length} blocks`}
                      </Button>
                    )}
                  </div>
                )}
              </>
            )}
          </div>

          <Disclosure open summary="Blood WebGPU Contact, PAE & Hinge Map (Center Stage)">
            <React.Suspense fallback={<div className="text-caption text-muted">Loading Blood WebGPU contact map…</div>}>
              <LazyBloodShaderViewport
                defaultShader="bioalign_contact"
                compact
                initialParams={{
                  focus_res: selectedResidue?.index ?? 45,
                }}
              />
            </React.Suspense>
            {/* PROD-18: Live Blood pkg/kmeans Fold Clustering over real settled alignments (ZERO hardcoded arrays) */}
            <BioAlignLiveKmeansPanel activeHit={activeHit} savedJobs={savedJobs} />
          </Disclosure>
        </section>

        {/* Evidence Ledger */}
        <section aria-labelledby="bio-evidence-title" className="min-w-0 space-y-3 rounded-card border border-border bg-surface p-4">
          <div className="flex flex-wrap items-start justify-between gap-2">
            <div className="space-y-0.5">
              <div className="flex items-center gap-1.5">
                <ShieldAlert className="h-4 w-4 text-warning-ink" aria-hidden="true" />
                <h3 id="bio-evidence-title" className="text-label font-semibold text-text">Evidence Ledger</h3>
              </div>
              <p className="text-caption text-muted">Observation first. Validation is a separate act.</p>
            </div>
            <Badge tone={activeHit ? 'warning' : activeJob ? statusTone(activeJobStatus) : 'neutral'}>
              {activeHit ? 'Computational lead' : activeJob ? `Job ${activeJobStatus}` : 'No observation'}
            </Badge>
          </div>

          {savedJobs.length > 0 && (
            <Select
              label="Saved BioAlign observations"
              value={activeJob && savedJobs.some((job) => job.id === activeJob.id) ? activeJob.id : ''}
              onChange={(event) => loadSavedJob(event.target.value)}
              options={[
                { value: '', label: 'Select a saved observation…', disabled: true },
                ...savedJobs.slice(0, 20).map((job) => ({
                  value: job.id,
                  label: `${shortId(job.id)} · ${formatSavedAt(job.created_at)} · ${jobStatusLabel(job.status)}`,
                })),
              ]}
            />
          )}

          {error && (
            <div role="alert" className="space-y-1 rounded-inset border border-danger-edge bg-danger-wash px-2.5 py-2 text-caption text-danger-ink">
              <div className="flex items-center gap-1.5 font-semibold">
                <AlertTriangle className="h-3.5 w-3.5" aria-hidden="true" /> BioAlign refused / unavailable
              </div>
              <p className="break-words">{error}</p>
            </div>
          )}
          {notice && (
            <p role="status" aria-live="polite" className="rounded-inset border border-border bg-card px-2.5 py-1.5 text-caption text-label-secondary">
              {notice}
            </p>
          )}
          {busy && !activeHit && (
            <p role="status" aria-live="polite" className="rounded-inset border border-info-edge bg-info-wash px-2.5 py-1.5 text-caption text-info-ink">
              {activeJob ? `Waiting for BioAlign job ${shortId(activeJob.id)} to settle…` : 'Submitting BioAlign to the governed job rail…'}
            </p>
          )}

          {!result && !error && !busy && (
            <EmptyState title="No computational observation yet">
              Load a query and target, then run BioAlign. Metrics and the linked evidence stay empty until the server settles a job.
            </EmptyState>
          )}

          {result && activeHit && (
            <>
              <div className="space-y-2 rounded-card border border-border bg-card p-3">
                <div className="flex flex-wrap items-start justify-between gap-2">
                  <div>
                    <div className="font-code text-caption uppercase tracking-wider text-muted">Lead target</div>
                    <div data-testid="bio-lead-target" className="text-title font-semibold text-text break-all">{activeHit.target_id}</div>
                    <div className="text-caption text-muted">
                      query {activeHit.query_id || result.query?.id || 'query'} · {result.mode} · job {activeJob ? shortId(activeJob.id) : '—'}
                    </div>
                  </div>
                  <Badge tone="warning"><Search className="mr-1 inline h-3 w-3" aria-hidden="true" />similarity, not proof</Badge>
                </div>
                <div className="grid grid-cols-2 gap-2">
                  <MetricTile label="TM-score (query)" value={formatDecimal(activeHit.tm_score, 4)} sublabel={activeHit.alignment_mode_used ? `mode: ${activeHit.alignment_mode_used}` : 'normalised by query length'} />
                  <MetricTile label="TM-score (target)" value={formatDecimal(activeHit.tm_score_target, 4)} sublabel="normalised by target length" />
                  <MetricTile label="Cα RMSD" value={`${formatDecimal(activeHit.rmsd, 3)} Å`} sublabel="least-squares fit" />
                  <MetricTile label="Aligned residues" value={String(activeHit.aligned_residues)} sublabel={`${formatPercent(activeHit.sequence_identity, 1)} identity`} />
                  {activeHit.lddt_ca != null && (
                    <MetricTile label="lDDT-Cα" value={formatDecimal(activeHit.lddt_ca, 3)} sublabel="superposition-free local accuracy" />
                  )}
                  {activeHit.dali_contact_score != null && (
                    <MetricTile label="Dali S" value={formatDecimal(activeHit.dali_contact_score, 1)} sublabel={activeHit.empirical_z != null ? `empirical Z ${formatDecimal(activeHit.empirical_z, 2)}` : 'distance-matrix score'} />
                  )}
                  <MetricTile label="Longer-chain cover" value={formatPercent(activeHit.coverage, 1)} sublabel={`${formatPercent(activeHit.query_coverage, 1)} query · ${formatPercent(activeHit.target_coverage, 1)} target`} />
                  <MetricTile label="Ranges" value={`${activeHit.query_range.start ?? '—'}–${activeHit.query_range.end ?? '—'}`} sublabel={`target ${activeHit.target_range.start ?? '—'}–${activeHit.target_range.end ?? '—'}`} />
                </div>

                {/* v2 Structural Diagnostics (Chirality, Coiled-Coil, Flexible Hinges, Circular Permutation) */}
                {Boolean(activeHit.target_diagnostics?.chirality_warning || activeHit.query_diagnostics?.chirality_warning) && (
                  <p role="alert" data-testid="bio-chirality-warning" className="rounded-inset border border-danger-edge bg-danger-wash px-2 py-1.5 text-caption text-danger-ink">
                    <strong>Chirality alert:</strong>{' '}
                    {String(activeHit.target_diagnostics?.chirality_warning || activeHit.query_diagnostics?.chirality_warning)}
                  </p>
                )}
                {Boolean(activeHit.target_diagnostics?.coiled_coil_warning || activeHit.query_diagnostics?.coiled_coil_warning) && (
                  <p role="status" data-testid="bio-coiled-coil-warning" className="rounded-inset border border-warning-edge bg-warning-wash px-2 py-1.5 text-caption text-warning-ink">
                    <strong>Low-complexity / coiled-coil alert:</strong>{' '}
                    {String(activeHit.target_diagnostics?.coiled_coil_warning || activeHit.query_diagnostics?.coiled_coil_warning)}
                  </p>
                )}
                {activeHit.permutation_cut_point != null && (
                  <p data-testid="bio-cp-badge" className="rounded-inset border border-info-edge bg-info-wash px-2 py-1.5 text-caption text-info-ink">
                    Circular permutation detected · optimal cut point at target residue index {activeHit.permutation_cut_point}
                  </p>
                )}
                {Array.isArray(activeHit.domains) && activeHit.domains.length > 0 && (
                  <div data-testid="bio-flexible-domains" className="space-y-1 rounded-inset border border-info-edge bg-info-wash p-2 text-caption text-info-ink">
                    <div className="font-semibold">Flexible domains ({activeHit.domains.length}) &amp; hinges ({activeHit.hinges?.length ?? 0})</div>
                    {activeHit.domains.map((dom, dIdx) => (
                      <div key={dIdx} className="font-code">
                        D{dIdx + 1}: Q {String(dom.q_start ?? '—')}–{String(dom.q_end ?? '—')} ↔ T {String(dom.t_start ?? '—')}–{String(dom.t_end ?? '—')} · RMSD {formatDecimal(Number(dom.rmsd ?? 0), 2)} Å
                      </div>
                    ))}
                    {activeHit.hinges?.map((h, hIdx) => (
                      <div key={hIdx} className="font-code">
                        Hinge {hIdx + 1}: Q {String(h.query_residue ?? '—')} · rotation {formatDecimal(Number(h.rotation_deg ?? 0), 1)}°
                      </div>
                    ))}
                  </div>
                )}
                {result.pae_analysis && Array.isArray(result.pae_analysis.domains) && (
                  <div data-testid="bio-pae-domains" className="space-y-1 rounded-inset border border-border bg-surface p-2 text-caption text-label-secondary">
                    <div className="font-semibold text-text">
                      PAE domains ({String(result.pae_analysis.domain_count ?? 0)})
                    </div>
                    {(result.pae_analysis.domains as Array<Record<string, unknown>>).map((d, di) => (
                      <div key={di} className="font-code">
                        Domain {String(d.domain_index ?? di + 1)}: res {String(d.start_index ?? '—')}–{String(d.end_index ?? '—')} ({String(d.length ?? '—')} aa · mean PAE {formatDecimal(Number(d.mean_intra_pae ?? 0), 2)} Å)
                      </div>
                    ))}
                  </div>
                )}
                {result.multimer && Array.isArray(result.multimer.chain_pairs) && (
                  <div data-testid="bio-multimer-summary" className="space-y-1 rounded-inset border border-border bg-surface p-2 text-caption text-label-secondary">
                    <div className="font-semibold text-text">
                      Quaternary complex · mmTM {formatDecimal(Number(result.multimer.mm_tm_score_query ?? 0), 4)} · complex RMSD {formatDecimal(Number(result.multimer.complex_rmsd ?? 0), 3)} Å
                    </div>
                    {(result.multimer.chain_pairs as Array<Record<string, unknown>>).map((cp, ci) => (
                      <div key={ci} className="font-code">
                        Chain {String(cp.query_chain)} ↔ {String(cp.target_chain)}: TM {formatDecimal(Number(cp.tm_score_query ?? 0), 3)} · shift {formatDecimal(Number(cp.quaternary_shift_deg ?? 0), 1)}°
                      </div>
                    ))}
                  </div>
                )}
                {result.local_motif && (
                  <div data-testid="bio-motif-summary" className="space-y-1 rounded-inset border border-info-edge bg-info-wash p-2 text-caption text-info-ink">
                    <div className="font-semibold">
                      Local 3D active-site motif · RMSD {formatDecimal(Number(result.local_motif.motif_rmsd ?? 0), 3)} Å ({String(result.local_motif.aligned_residues ?? 0)} residues)
                    </div>
                  </div>
                )}
                {result.msta && typeof result.msta.aligned_fasta === 'string' && (
                  <div data-testid="bio-msta-summary" className="space-y-1 rounded-inset border border-border bg-surface p-2 text-caption text-label-secondary">
                    <div className="font-semibold text-text">
                      MSTA anchor: {String(result.msta.anchor_id)} · {String(result.msta.structure_count)} structures
                    </div>
                  </div>
                )}

                {/* Export downloads: Superposed PDB, Aligned FASTA, RO-Crate JSON */}
                <div className="flex flex-wrap gap-1.5 pt-1">
                  {activeHit.superposed_pdb && (
                    <Button
                      variant="secondary"
                      size="compact"
                      data-testid="bio-download-pdb"
                      onClick={() => downloadBlobText(`bioalign_${activeHit.target_id}_superposed.pdb`, activeHit.superposed_pdb!, 'chemical/x-pdb')}
                    >
                      <Download className="h-3 w-3" aria-hidden="true" /> Superposed PDB
                    </Button>
                  )}
                  <Button
                    variant="secondary"
                    size="compact"
                    data-testid="bio-download-fasta"
                    onClick={() => downloadBlobText(`bioalign_${activeHit.target_id}.fasta`, buildAlignedFasta(result, activeHit), 'text/plain')}
                  >
                    <Download className="h-3 w-3" aria-hidden="true" /> FASTA
                  </Button>
                  <Button
                    variant="secondary"
                    size="compact"
                    data-testid="bio-download-rocrate"
                    onClick={() => downloadBlobText(`bioalign_${activeHit.target_id}_rocrate.json`, buildBioRoCrateJson(result, activeHit, activeJob?.id), 'application/json')}
                  >
                    <Download className="h-3 w-3" aria-hidden="true" /> RO-Crate
                  </Button>
                </div>

                <p className="text-caption text-muted">
                  TM-score is structural similarity, not a homology probability. No Z-score / E-value is computed
                  (<span className="font-code">z_score: null</span>).
                </p>
              </div>

              {result.hits.length > 1 && (
                <div className="space-y-1.5">
                  <div className="font-code text-caption uppercase tracking-wider text-muted">Candidate leads ({result.hits.length})</div>
                  <div className="flex flex-col gap-1.5" role="group" aria-label="Candidate leads">
                    {result.hits.map((hit, index) => (
                      <Button
                        key={`${hit.target_id}-${index}`}
                        variant={index === activeHitIndex ? 'primary' : 'secondary'}
                        size="compact"
                        aria-pressed={index === activeHitIndex}
                        onClick={() => {
                          setActiveHitIndex(index);
                          setSelectedBlockIndex(null);
                          setSelectedResidue(null);
                          setHoveredResidue(null);
                          setHypothesisStatus(null);
                          setHypothesisError(null);
                          setViewMode('superposed');
                        }}
                        className="justify-between text-left"
                      >
                        <span>#{hit.rank} {hit.target_id}</span>
                        <span className="font-code text-caption">TM {formatDecimal(hit.tm_score, 3)} · {hit.aligned_residues} pairs</span>
                      </Button>
                    ))}
                  </div>
                </div>
              )}

              <div className="space-y-2 rounded-card border border-border bg-card p-3" data-testid="bio-discovery-ladder">
                <div className="font-code text-caption uppercase tracking-wider text-muted">Discovery ladder</div>
                <ol className="space-y-2.5">
                  <LadderStep index={1} title="Computed observation" badge="Recorded" tone="info">
                    Deterministic C-alpha {result.mode} result from {result.algorithm.name} v{result.algorithm.version}.
                    Input SHA-256 {result.input_sha256 ? `${result.input_sha256.slice(0, 12)}…` : 'not recorded'}.
                  </LadderStep>
                  <LadderStep index={2} title="Falsifiable conjecture" badge="Draft required" tone="neutral">
                    A conjecture is a promise to be checked. Use the validation brief below to state a test that
                    could fail; nothing is recorded until an operator acts.
                  </LadderStep>
                  <LadderStep index={3} title="Experimental finding" badge="Locked · not assessed" tone="neutral">
                    No wet-lab evidence is attached. <span className="font-code">claimable=false</span>,{' '}
                    <span className="font-code">measured=false</span>,{' '}
                    <span className="font-code">experimental_validation=not_assessed</span>. Kubona refuses to
                    promote structure similarity into a claim or discovery.
                  </LadderStep>
                </ol>
              </div>

              <div className="space-y-2 rounded-card border border-border bg-card p-3">
                <div className="flex items-center gap-1.5">
                  <FlaskConical className="h-4 w-4 text-info-ink" aria-hidden="true" />
                  <div className="text-label font-semibold text-text">Conjecture handoff</div>
                </div>
                <TextArea
                  label="Proposed falsifying test"
                  value={falsifier}
                  onChange={(event) => {
                    setFalsifier(event.target.value);
                    setHypothesisStatus(null);
                    setHypothesisError(null);
                  }}
                  rows={4}
                  hint="Draft only: describe an independent experiment whose negative outcome would refute this lead."
                />
                <div className="flex flex-wrap items-center gap-2">
                  <Button variant="secondary" size="compact" onClick={() => void handleCopyBrief()}>
                    <Copy className="h-3.5 w-3.5" aria-hidden="true" /> Copy validation brief
                  </Button>
                  <Button
                    variant="primary"
                    size="compact"
                    data-testid="bio-save-hypothesis"
                    pending={hypothesisBusy}
                    disabled={!sessionId || !falsifier.trim() || hypothesisBusy}
                    onClick={() => void handleSaveHypothesis()}
                  >
                    <FlaskConical className="h-3.5 w-3.5" aria-hidden="true" /> Save as hypothesis draft
                  </Button>
                  <Button
                    variant="secondary"
                    size="compact"
                    data-testid="bio-register-conjecture"
                    pending={conjectureBusy}
                    disabled={!sessionId || conjectureBusy}
                    onClick={() => void handleRegisterConjecture()}
                  >
                    <Dna className="h-3.5 w-3.5" aria-hidden="true" /> Register bio conjecture
                  </Button>
                  {copyStatus && (
                    <span role="status" aria-live="polite" className="inline-flex items-center gap-1 text-caption text-label-secondary">
                      <Check className="h-3.5 w-3.5 text-success" aria-hidden="true" /> {copyStatus}
                    </span>
                  )}
                </div>
                {conjectureStatus && (
                  <p role="status" data-testid="bio-conjecture-status" className="rounded-inset border border-info-edge bg-info-wash px-2 py-1.5 text-caption text-info-ink">
                    {conjectureStatus}
                  </p>
                )}
                {visibleConjectures.length > 0 && (
                  <div className="space-y-1 rounded-inset border border-border bg-surface p-2 text-caption" data-testid="bio-conjectures-list">
                    <div className="font-code text-muted">Tracked bio conjectures ({visibleConjectures.length})</div>
                    {visibleConjectures.slice(0, 5).map((c) => (
                      <div key={c.id} className="flex items-center justify-between gap-2">
                        <Button
                          variant="ghost"
                          size="compact"
                          onClick={() => {
                            void fetchBioConjectureById(c.id, sessionId || undefined).then((res) => {
                              if (res.ok) setSelectedConjecture(res.conjecture);
                            });
                          }}
                        >
                          <span className="truncate text-text">{c.title}</span>
                        </Button>
                        <Badge tone={c.status === 'confirmed_in_vivo' ? 'success' : c.status === 'refuted_in_vitro' ? 'danger' : 'warning'}>
                          {c.status}
                        </Badge>
                      </div>
                    ))}
                    {selectedConjecture && selectedConjecture.session_id === sessionId && (
                      <div className="rounded-inset border border-border bg-card p-1.5 font-code text-caption text-muted">
                        {selectedConjecture.id} · validation={selectedConjecture.experimental_validation} · transitions={selectedConjecture.history.length}
                      </div>
                    )}
                  </div>
                )}
                {hypothesisStatus && (
                  <p role="status" data-testid="bio-hypothesis-status" className="rounded-inset border border-success-edge bg-success-wash px-2 py-1.5 text-caption text-success-ink">
                    {hypothesisStatus}
                  </p>
                )}
                {hypothesisError && (
                  <p role="alert" data-testid="bio-hypothesis-error" className="text-caption text-danger-ink">
                    {hypothesisError}
                  </p>
                )}
                {unsavedFalsifier && (
                  <p role="status" data-testid="bio-falsifier-unsaved" className="rounded-inset border border-warning-edge bg-warning-wash px-2 py-1.5 text-caption text-warning-ink">
                    Unsaved local draft — reload or navigation discards this falsifier unless you choose Save as hypothesis draft.
                  </p>
                )}
                <p className="text-caption text-muted">
                  The brief stays a local draft and copying it writes no claim. Save as hypothesis draft persists only a
                  proposed hypothesis through the governed session rail; it creates no claim, discovery, or experimental finding.
                </p>
                <Disclosure summary="Validation brief preview">
                  <pre className="max-h-72 overflow-auto whitespace-pre-wrap break-words rounded-inset border border-border bg-canvas p-2 font-code text-caption text-label-secondary">
                    {validationBrief}
                  </pre>
                </Disclosure>
              </div>

              <Disclosure summary="Provenance, limits & raw evidence">
                <div className="space-y-2 text-caption text-label-secondary">
                  <dl className="grid grid-cols-[7rem_minmax(0,1fr)] gap-x-2 gap-y-1.5">
                    <dt className="font-code text-muted">Engine</dt>
                    <dd className="break-all">{result.algorithm.name} v{result.algorithm.version} · deterministic={String(result.algorithm.deterministic)}</dd>
                    <dt className="font-code text-muted">Z-score</dt>
                    <dd>not reported (null). {result.algorithm.note}</dd>
                    <dt className="font-code text-muted">Evidence gate</dt>
                    <dd className="font-code break-all">claimable=false · measured=false · hardware=false · discovery_claim=false · experimental_validation=not_assessed</dd>
                    <dt className="font-code text-muted">Query metadata</dt>
                    <dd className="break-all">
                      {selectedRecord?.id ?? activeHit.query_id} · chain {selectedRecord?.chain ?? resultQueryChain?.id ?? '—'} ·{' '}
                      {selectedRecord?.residues_considered ?? resultQueryChain?.residues.length ?? '—'}/
                      {selectedRecord?.residues_total ?? resultQueryChain?.residues.length ?? '—'} Cα considered ·{' '}
                      {selectedRecord?.predicted_model ? 'predicted model' : 'experimental coords'}
                    </dd>
                    <dt className="font-code text-muted">Target metadata</dt>
                    <dd className="break-all">
                      {activeHit.target_id} · chain {activeTargetMetadata?.chain ?? resultTargetChain?.id ?? '—'} ·{' '}
                      {activeTargetMetadata?.residues_considered ?? resultTargetChain?.residues.length ?? '—'}/
                      {activeTargetMetadata?.residues_total ?? resultTargetChain?.residues.length ?? '—'} Cα considered ·{' '}
                      {activeTargetMetadata?.predicted_model || activeTargetModel?.preview?.ok && activeTargetModel.preview.predicted ? 'predicted model' : 'experimental coords'}
                    </dd>
                    <dt className="font-code text-muted">Input SHA-256</dt>
                    <dd className="break-all font-code">{result.input_sha256 || 'not recorded'}</dd>
                    <dt className="font-code text-muted">Source SHA-256</dt>
                    <dd className="break-all font-code">
                      query {selectedRecord?.source_sha256 || 'not recorded'}
                      {activeTargetMetadata?.source_sha256 ? `· target ${activeTargetMetadata.source_sha256}` : ''}
                    </dd>
                    {selectedRecord?.confidence_mask && Object.keys(selectedRecord.confidence_mask).length > 0 && (
                      <>
                        <dt className="font-code text-muted">Masking</dt>
                        <dd className="break-all">
                          query masked {String(selectedRecord.confidence_mask.masked ?? 0)} residue(s) · server policy {String(selectedRecord.confidence_mask.method ?? '—')}
                        </dd>
                        {Array.isArray(selectedRecord.confidence_mask.masked_residue_labels)
                          && selectedRecord.confidence_mask.masked_residue_labels.length > 0 && (
                          <>
                            <dt className="font-code text-muted">Masked residues</dt>
                            <dd className="break-all font-code" data-testid="bio-masked-residues">
                              {(selectedRecord.confidence_mask.masked_residue_labels as unknown[])
                                .filter((label): label is string => typeof label === 'string' && label.length > 0)
                                .slice(0, 32)
                                .join(', ')}
                              {Number(selectedRecord.confidence_mask.masked_residue_count ?? 0) > 32
                                ? ` … (+${Number(selectedRecord.confidence_mask.masked_residue_count) - 32} more)`
                                : ''}
                            </dd>
                          </>
                        )}
                      </>
                    )}
                  </dl>
                  <p>{result.epistemic_note}</p>
                  <div>
                    <div className="font-code text-muted">Limits</div>
                    <ul className="list-disc space-y-1 pl-4">
                      {result.limitations.map((line, index) => <li key={index}>{line}</li>)}
                    </ul>
                  </div>
                  <Disclosure summary="Raw result JSON">
                    <pre className="max-h-64 overflow-auto whitespace-pre-wrap break-words rounded-inset border border-border bg-canvas p-2 font-code text-caption text-label-secondary">
                      {JSON.stringify(result, null, 2)}
                    </pre>
                  </Disclosure>
                </div>
              </Disclosure>
            </>
          )}

          {!result && (
            <div className="space-y-2 rounded-card border border-border bg-card p-3">
              <div className="font-code text-caption uppercase tracking-wider text-muted">Discovery ladder (idle)</div>
              <ol className="space-y-2.5">
                <LadderStep index={1} title="Computed observation" badge="Awaiting job" tone="neutral">
                  Deterministic C-alpha metrics appear only after a settled BioAlign job; no preview is promoted to evidence.
                </LadderStep>
                <LadderStep index={2} title="Falsifiable conjecture" badge="Locked" tone="neutral">
                  A structural lead is a conjecture to test, not a finding. The handoff brief opens after an observation exists.
                </LadderStep>
                <LadderStep index={3} title="Experimental finding" badge="Locked" tone="neutral">
                  Claimable=false by design. Wet-lab validation is a separate evidence class and is not implemented here.
                </LadderStep>
              </ol>
            </div>
          )}

          <p className="flex items-start gap-1.5 text-caption text-faint">
            <Info className="mt-0.5 h-3.5 w-3.5 shrink-0" aria-hidden="true" />
            Kubona&apos;s production bar: no claim without an anchor or receipt, and no structure-similarity hit becomes
            an experimental discovery.
          </p>
        </section>
      </div>
    </div>
  );
}

function BioAlignLiveKmeansPanel({
  activeHit,
  savedJobs,
}: {
  activeHit: { target_id?: string; tm_score: number; rmsd: number } | null;
  savedJobs: Array<{ id?: string; result?: { tm_score?: number; rmsd?: number; best_tm_score?: number } }>;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [clusters, setClusters] = useState<Array<{ id: string; cluster: number; tm_score: number; rmsd: number }>>([]);
  const [inertia, setInertia] = useState<number | null>(null);

  const runLiveKmeans = useCallback(async () => {
    setBusy(true);
    setError(null);
    try {
      const points: Array<{ id: string; tm_score: number; rmsd: number }> = [];
      if (activeHit && Number.isFinite(activeHit.tm_score)) {
        points.push({
          id: activeHit.target_id || 'active-hit',
          tm_score: activeHit.tm_score,
          rmsd: Number.isFinite(activeHit.rmsd) ? activeHit.rmsd : 0,
        });
      }
      for (const j of savedJobs.slice(0, 12)) {
        const tm = j.result?.tm_score ?? j.result?.best_tm_score;
        if (typeof tm === 'number' && Number.isFinite(tm)) {
          points.push({
            id: (j.id || 'job').slice(0, 12),
            tm_score: tm,
            rmsd: typeof j.result?.rmsd === 'number' ? j.result.rmsd : 0,
          });
        }
      }
      const { API_BASE } = await import('@/lib/api');
      const res = await fetch(`${API_BASE}/api/bio/kmeans`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ k: Math.min(3, Math.max(1, points.length || 2)), dims: 2, seed: 42, points }),
      });
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      const data = (await res.json()) as {
        ok?: boolean;
        clustered?: boolean;
        inertia?: number;
        clusters?: Array<{ id: string; cluster: number; tm_score: number; rmsd: number }>;
      };
      setClusters(Array.isArray(data.clusters) ? data.clusters : []);
      setInertia(typeof data.inertia === 'number' ? data.inertia : null);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Blood pkg/kmeans clustering unavailable');
    } finally {
      setBusy(false);
    }
  }, [activeHit, savedJobs]);

  useEffect(() => {
    if (!activeHit && savedJobs.length === 0) return;
    const timer = setTimeout(() => {
      void runLiveKmeans();
    }, 0);
    return () => clearTimeout(timer);
  }, [activeHit, savedJobs.length, runLiveKmeans]);

  return (
    <div className="mt-2.5 rounded-control border border-border bg-field p-2.5 font-mono text-caption space-y-2" data-testid="bioalign-kmeans-constellation">
      <div className="flex flex-wrap items-center justify-between gap-2 pb-1.5 border-b border-border/60">
        <span className="font-semibold text-text">Blood pkg/kmeans Fold Clustering (Live Settled Alignments)</span>
        <div className="flex items-center gap-2">
          <span className="text-accent-ink">
            {activeHit
              ? `Active TM=${formatDecimal(activeHit.tm_score, 3)} · RMSD=${formatDecimal(activeHit.rmsd, 2)} Å`
              : inertia !== null
                ? `Inertia=${formatDecimal(inertia, 4)}`
                : 'Awaiting settled alignment'}
          </span>
          <Button size="compact" variant="secondary" disabled={busy} onClick={() => void runLiveKmeans()}>
            {busy ? 'Clustering…' : 'Cluster Cohort'}
          </Button>
        </div>
      </div>
      {error && <p className="text-micro text-warning-ink">{error}</p>}
      {clusters.length === 0 ? (
        <p className="text-micro text-muted">
          No settled BioAlign observations recorded yet. Run an alignment above to cluster real TM-score / RMSD vectors via Blood pkg/kmeans.
        </p>
      ) : (
        <div className="grid grid-cols-2 sm:grid-cols-4 gap-1.5 text-micro">
          {clusters.map((c) => (
            <div key={`${c.id}-${c.cluster}`} className="rounded-chip border border-border bg-surface px-2 py-1">
              <div className="text-text font-semibold truncate">{c.id}</div>
              <div className="text-success-ink">
                C{c.cluster + 1} · TM {formatDecimal(c.tm_score, 3)} · {formatDecimal(c.rmsd, 2)} Å
              </div>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

