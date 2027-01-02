'use client';

import React, { useState, useEffect, useRef } from 'react';
import {
  Search,
  Orbit,
  PlayCircle,
  Compass,
  Radio,
  Network,
  BookOpen,
  Plus,
  Zap,
  Info,
  Command,
  Shield,
  Sparkles,
  SlidersHorizontal,
  Database,
  FlaskConical,
  Settings,
  FileText,
  CircuitBoard,
  Rocket,
  GitBranch,
  Keyboard,
  LayoutDashboard,
  Box,
  Dna,
} from 'lucide-react';
import { SHORTCUTS } from '@/lib/shortcuts';
import { useFocusTrap } from '@/lib/useFocusTrap';
import { probeBloodVisualCapability } from '@/lib/blood-capability';

interface CommandPaletteProps {
  isOpen: boolean;
  onClose: () => void;
  onSelectSurface: (surfaceId: string) => void;
  onNewCampaign: () => void;
  onEmergencyAbort: () => void;
  onOpenAbout: () => void;
  onToggleCopilot?: () => void;
  onOpenShortcuts?: () => void;
  objects?: Array<{ id: string; label: string; title: string; kind: string }>;
  onOpenObject?: (id: string) => void;
}

export function CommandPalette({
  isOpen,
  onClose,
  onSelectSurface,
  onNewCampaign,
  onEmergencyAbort,
  onOpenAbout,
  onToggleCopilot,
  onOpenShortcuts,
  objects = [],
  onOpenObject,
}: CommandPaletteProps) {
  const [query, setQuery] = useState('');
  const [selectedIndex, setSelectedIndex] = useState(0);
  const inputRef = useRef<HTMLInputElement>(null);
  const panelRef = useRef<HTMLDivElement>(null);

  // Wave-2 a11y: trap Tab inside the palette, land focus on the search
  // input (first focusable), restore the invoker on close. Arrow/Enter/
  // Escape handling below is unchanged.
  useFocusTrap(isOpen, panelRef);

  const items = [
    {
      id: 'arena',
      title: 'Active Research Arena (Living Swarm Universe)',
      category: 'Surfaces',
      shortcut: SHORTCUTS.livingCanvas,
      icon: Orbit,
      action: () => onSelectSurface('arena'),
    },
    {
      id: 'bio',
      title: 'BioAlign Studio (Structure-Led Biology Workbench)',
      category: 'Surfaces',
      shortcut: undefined,
      icon: Dna,
      action: () => onSelectSurface('bio'),
    },
    {
      id: 'chemistry',
      title: 'Chemistry Studio (Quantum Chemistry Workbench)',
      category: 'Surfaces',
      shortcut: undefined,
      icon: FlaskConical,
      action: () => onSelectSurface('chemistry'),
    },
    {
      id: 'recorder',
      title: '4D Flight Recorder (Scrub Discovery Story)',
      category: 'Surfaces',
      shortcut: SHORTCUTS.flightRecorder,
      icon: PlayCircle,
      action: () => onSelectSurface('recorder'),
    },
    {
      id: 'manifold',
      title: 'Epistemic Manifold (Curvature & Belief Topology)',
      category: 'Surfaces',
      shortcut: SHORTCUTS.epistemicOrb,
      icon: Compass,
      action: () => onSelectSurface('manifold'),
    },
    {
      id: 'fleet',
      title: 'Quantum Fleet Radar (Simulators, IBM & Continuum)',
      category: 'Surfaces',
      shortcut: SHORTCUTS.fleetRadar,
      icon: Radio,
      action: () => onSelectSurface('fleet'),
    },
    {
      id: 'proofs',
      title: 'Merkle Proofs & Papers (Lean 4 ASTs & LaTeX)',
      category: 'Surfaces',
      shortcut: SHORTCUTS.livingNotebook,
      icon: BookOpen,
      action: () => onSelectSurface('proofs'),
    },
    {
      id: 'tribunal',
      title: 'Epistemic Tribunal Room (Multi-Agent Cross-Examination)',
      category: 'Proofs & Evidence',
      shortcut: SHORTCUTS.tribunalRoom,
      icon: Shield,
      action: () => onSelectSurface('tribunal'),
    },
    {
      id: 'gallery',
      title: 'Generative UI Studio (Scientific Widgets)',
      category: 'Proofs & Evidence',
      shortcut: SHORTCUTS.previewGallery,
      icon: Sparkles,
      action: () => onSelectSurface('gallery'),
    },
    {
      id: 'manuscripts',
      title: 'Manuscripts (Proofs · Systematic Notebooks)',
      category: 'Proofs & Evidence',
      shortcut: undefined,
      icon: FileText,
      action: () => onSelectSurface('manuscripts'),
    },
    {
      id: 'circuits',
      title: 'Circuit Codesign (Proofs · Hardware-Software Co-Design)',
      category: 'Proofs & Evidence',
      shortcut: undefined,
      icon: CircuitBoard,
      action: () => onSelectSurface('circuits'),
    },
    {
      id: 'qec',
      title: 'QEC Discovery Studio (Authoritative Runs, Gate-7 & Spool)',
      category: 'Proofs & Evidence',
      shortcut: undefined,
      icon: Shield,
      action: () => onSelectSurface('qec'),
    },
    {
      id: 'claims',
      title: 'Lab Claims Studio (Bitemporal Claims & Disputes)',
      category: 'Proofs & Evidence',
      shortcut: undefined,
      icon: BookOpen,
      action: () => onSelectSurface('claims'),
    },
    {
      id: 'board',
      title: 'Blackboard Lab (Blinded Coordinator & Leased Tasks)',
      category: 'Proofs & Evidence',
      shortcut: undefined,
      icon: GitBranch,
      action: () => onSelectSurface('board'),
    },
    {
      id: 'research',
      title: 'Research Evidence, Pipeline (Hypotheses/Plans) & Literature',
      category: 'Proofs & Evidence',
      shortcut: undefined,
      icon: FlaskConical,
      action: () => onSelectSurface('research'),
    },
    {
      id: 'missions',
      title: 'Mission Control (Durable Missions & Signed Reports)',
      category: 'Proofs & Evidence',
      shortcut: undefined,
      icon: Rocket,
      action: () => onSelectSurface('missions'),
    },
    {
      id: 'arena-workbench',
      title: 'Campaign Workbench (persistent research canvas)',
      category: 'Arena Views',
      shortcut: undefined,
      icon: LayoutDashboard,
      action: () => onSelectSurface('arena-workbench'),
    },
    {
      id: 'arena-orbital',
      title: 'Orbital Space (Arena View)',
      category: 'Arena Views',
      shortcut: undefined,
      icon: Rocket,
      action: () => onSelectSurface('arena-orbital'),
    },
    {
      id: 'arena-proof-dag',
      title: 'Proof DAG (Arena View)',
      category: 'Arena Views',
      shortcut: undefined,
      icon: GitBranch,
      action: () => onSelectSurface('arena-proof-dag'),
    },
    {
      id: 'arena-hardware-qpu',
      title: 'Hardware QPU (Arena View)',
      category: 'Arena Views',
      shortcut: undefined,
      icon: Radio,
      action: () => onSelectSurface('arena-hardware-qpu'),
    },
    {
      id: 'mesh',
      title: 'Local Sovereign Mesh (MLX · Ollama · Air-Gap)',
      category: 'Surfaces',
      shortcut: SHORTCUTS.cognitiveMesh,
      icon: Network,
      action: () => onSelectSurface('mesh'),
    },
    {
      id: 'guardrails',
      title: 'Guardrails (Spend, Rings & Mandates)',
      category: 'Mesh & Governance',
      shortcut: SHORTCUTS.sentinelGuardrails,
      icon: SlidersHorizontal,
      action: () => onSelectSurface('guardrails'),
    },
    {
      id: 'models',
      title: 'Hugging Face Model Hub (GGUF Quant Discovery)',
      category: 'Mesh & Governance',
      shortcut: SHORTCUTS.huggingFaceHub,
      icon: Database,
      action: () => onSelectSurface('models'),
    },
    {
      id: 'labs',
      title: 'Experimental Tenant Labs (Ed25519 Session Auth)',
      category: 'Mesh & Governance',
      shortcut: SHORTCUTS.laboratories,
      icon: FlaskConical,
      action: () => onSelectSurface('labs'),
    },
    {
      id: 'settings',
      title: 'Sovereign Settings & LLM Configuration (Local-First Air-Gap)',
      category: 'Mesh & Governance',
      shortcut: SHORTCUTS.sovereignAirGap,
      icon: Settings,
      action: () => onSelectSurface('settings'),
    },
    ...(onToggleCopilot
      ? [
          {
            id: 'toggle-copilot',
            title: 'Toggle Kubona Copilot',
            category: 'Actions',
            shortcut: SHORTCUTS.copilot,
            icon: Sparkles,
            action: onToggleCopilot,
          },
        ]
      : []),
    {
      id: 'experiment-lab',
      title: 'Experiment & Discovery Lab',
      category: 'Actions',
      shortcut: SHORTCUTS.experimentLab,
      icon: FlaskConical,
      action: () => onSelectSurface('experiment-lab'),
    },
    ...(onOpenShortcuts
      ? [
          {
            id: 'shortcuts-help',
            title: 'Keyboard Shortcuts Guide',
            category: 'Actions',
            shortcut: SHORTCUTS.help,
            icon: Keyboard,
            action: onOpenShortcuts,
          },
        ]
      : []),
    ...(onOpenObject && query.trim().length >= 2
      ? objects
          .filter((object) => `${object.label}: ${object.title}`.toLowerCase().includes(query.trim().toLowerCase()))
          .slice(0, 20)
          .map((object) => ({
          id: `object-${object.id}`,
          title: `${object.label}: ${object.title}`,
          category: 'Workbench objects',
          shortcut: undefined,
          icon: Box,
            action: () => onOpenObject(object.id),
          }))
      : []),
    {
      id: 'new-campaign',
      title: 'New Research Campaign',
      category: 'Actions',
      shortcut: SHORTCUTS.newCampaign,
      icon: Plus,
      action: onNewCampaign,
    },
    {
      id: 'about-lab',
      title: 'About Kubona Scientific Laboratory',
      category: 'Actions',
      shortcut: SHORTCUTS.about,
      icon: Info,
      action: onOpenAbout,
    },
    {
      id: 'emergency-abort',
      title: 'Emergency Abort (Ring 0 Intercept)',
      category: 'Safety',
      shortcut: SHORTCUTS.emergencyAbort,
      icon: Zap,
      // Single confirm lives at the execution site (page handleEmergencyAbort
      // — it also covers no-session and surfaces the abort receipt). This
      // entry delegates without re-confirming so there is exactly one gate.
      action: onEmergencyAbort,
    },
  ];

  const [fuzzyState, setFuzzyState] = useState<{
    query: string;
    hits: Map<number, number[]>;
    engine: string;
  }>({ query: '', hits: new Map(), engine: 'local' });

  useEffect(() => {
    const q = query.trim();
    if (!isOpen || !q) return;
    let cancelled = false;
    void probeBloodVisualCapability().then(async (supported) => {
      if (cancelled || !supported) return;
      try {
        const { fuzzyRankBlood } = await import('@/lib/blood-visual');
        const res = await fuzzyRankBlood(
          q,
          items.map((it) => it.title),
          32,
        );
        if (cancelled || !res.ok) return;
        const map = new Map<number, number[]>();
        for (const r of res.results) {
          map.set(r.index, r.positions);
        }
        setFuzzyState({ query: q, hits: map, engine: res.engine || 'blood-pkg-fuzzy' });
      } catch {
        // retain instant local substring filter
      }
    });
    return () => {
      cancelled = true;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [isOpen, query]);

  const trimmedQuery = query.trim();
  const fuzzyEngine = trimmedQuery && fuzzyState.query === trimmedQuery ? fuzzyState.engine : 'local';

  const filtered = (() => {
    const q = trimmedQuery;
    if (!q) return items.map((item, idx) => ({ item, positions: [] as number[], rank: idx }));
    if (fuzzyState.query === q && fuzzyState.hits.size > 0) {
      const matched: Array<{ item: (typeof items)[number]; positions: number[]; rank: number }> = [];
      let r = 0;
      for (const [idx, pos] of fuzzyState.hits.entries()) {
        if (items[idx]) {
          matched.push({ item: items[idx], positions: pos, rank: r++ });
        }
      }
      if (matched.length > 0) return matched;
    }
    return items
      .filter(
        (item) =>
          item.title.toLowerCase().includes(q.toLowerCase()) ||
          item.category.toLowerCase().includes(q.toLowerCase()),
      )
      .map((item, idx) => ({ item, positions: [] as number[], rank: idx }));
  })();

  useEffect(() => {
    if (isOpen) {
      const timer = setTimeout(() => {
        setQuery('');
        setSelectedIndex(0);
        inputRef.current?.focus();
      }, 0);
      return () => clearTimeout(timer);
    }
  }, [isOpen]);

  useEffect(() => {
    const handleKeyDown = (e: KeyboardEvent) => {
      if (!isOpen) return;

      if (e.key === 'ArrowDown') {
        e.preventDefault();
        setSelectedIndex((prev) => (prev + 1) % (filtered.length || 1));
      } else if (e.key === 'ArrowUp') {
        e.preventDefault();
        setSelectedIndex((prev) => (prev - 1 + filtered.length) % (filtered.length || 1));
      } else if (e.key === 'Enter') {
        e.preventDefault();
        if (filtered[selectedIndex]) {
          filtered[selectedIndex].item.action();
          onClose();
        }
      } else if (e.key === 'Escape') {
        e.preventDefault();
        onClose();
      }
    };

    if (typeof window === 'undefined') return;
    window.addEventListener('keydown', handleKeyDown);
    return () => window.removeEventListener('keydown', handleKeyDown);
  }, [isOpen, filtered, selectedIndex, onClose]);

  if (!isOpen) return null;

  return (
    <div
      className="fixed inset-0 z-50 flex items-start justify-center pt-24 p-4 bg-black/60 backdrop-blur-md animate-in fade-in duration-150"
      onClick={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
      role="dialog"
      aria-modal="true"
      aria-label="Command palette"
    >
      <div ref={panelRef} className="w-full max-w-lg bg-float border border-border-strong rounded-card shadow-[var(--shadow-float)] overflow-hidden backdrop-blur-2xl animate-in zoom-in-95 duration-150">
        {/* Search Input Bar with Apple Spotlight aesthetics */}
        <div className="h-14 px-4 border-b border-border flex items-center space-x-3 bg-surface">
          <Search className="w-5 h-5 text-muted shrink-0" />
          <input
            ref={inputRef}
            type="text"
            value={query}
            onChange={(e) => {
              setQuery(e.target.value);
              setSelectedIndex(0);
            }}
            placeholder="Type a surface name or command..."
            className="flex-1 bg-transparent text-body-strong text-text placeholder:text-faint focus:outline-none"
            aria-label="Search surfaces and actions"
          />
          <kbd className="px-2 py-0.5 rounded-chip bg-fill text-[12px] font-mono text-muted border border-border">
            Esc
          </kbd>
        </div>

        {/* Results List */}
        <div className="max-h-80 overflow-y-auto p-2 space-y-1">
          {filtered.length === 0 ? (
            <div className="py-8 text-center text-label text-muted font-medium">
              No matching surfaces or commands found
            </div>
          ) : (
            filtered.map(({ item, positions }, idx) => {
              const Icon = item.icon;
              const isSelected = idx === selectedIndex;
              const posSet = positions.length > 0 ? new Set(positions) : null;
              return (
                <button
                  key={item.id}
                  onClick={() => {
                    item.action();
                    onClose();
                  }}
                  onMouseEnter={() => setSelectedIndex(idx)}
                  className={`w-full px-3 py-2.5 rounded-row text-label flex items-center justify-between transition-[color,background-color,border-color,box-shadow,opacity,transform,filter] text-left ${
                    isSelected
                      ? 'bg-accent-soft text-text border border-accent-edge shadow-sm'
                      : 'text-label-secondary hover:bg-fill-hover border border-transparent'
                  }`}
                >
                  <div className="flex items-center space-x-3">
                    <div
                      className={`p-1.5 rounded-control-compact ${
                        isSelected ? 'bg-accent text-on-accent' : 'bg-fill text-label-secondary'
                      }`}
                    >
                      <Icon className="w-4 h-4" />
                    </div>
                    <div>
                      <div className="font-medium text-text">
                        {posSet
                          ? [...item.title].map((ch, ci) =>
                              posSet.has(ci) ? (
                                <mark key={ci} className="bg-transparent text-accent-ink font-bold underline">
                                  {ch}
                                </mark>
                              ) : (
                                <React.Fragment key={ci}>{ch}</React.Fragment>
                              ),
                            )
                          : item.title}
                      </div>
                      <div className="text-[12px] text-muted font-medium">{item.category}</div>
                    </div>
                  </div>
                  {item.shortcut && (
                    <kbd className="px-2 py-0.5 rounded-chip bg-fill text-[12px] font-mono text-label-secondary border border-border font-semibold">
                      {item.shortcut}
                    </kbd>
                  )}
                </button>
              );
            })
          )}
        </div>

        {/* Switchblade-Class Inline Live Preview Strip (`UIW-04`) */}
        {filtered[selectedIndex] && (
          <div
            className="border-t border-border bg-fill/40 px-4 py-2 flex flex-wrap items-center justify-between gap-2 text-caption font-mono text-label-secondary"
            data-testid="command-palette-inline-preview"
          >
            <span className="truncate">
              Preview: <strong className="text-text">{filtered[selectedIndex].item.title}</strong> ({filtered[selectedIndex].item.category})
            </span>
            <span className="text-accent-ink shrink-0">
              Blood Chromosphere · {fuzzyEngine}
            </span>
          </div>
        )}

        {/* Footer with Hint */}
        <div className="h-9 px-4 border-t border-border bg-surface flex items-center justify-between text-label text-muted font-medium">
          <span>Navigate with ↑ ↓ · Select with ↵ · {fuzzyEngine}</span>
          <span className="flex items-center space-x-1.5">
            <Command className="w-3.5 h-3.5 text-muted" />
            <kbd className="px-1.5 py-0.5 rounded-chip bg-fill text-[12px] font-mono text-label-secondary border border-border">
              {SHORTCUTS.commandPalette}
            </kbd>
            <span>to toggle</span>
          </span>
        </div>
      </div>
    </div>
  );
}
