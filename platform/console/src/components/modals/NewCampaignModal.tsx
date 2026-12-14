'use client';

import React, { useState, useEffect, useRef } from 'react';
import { X, Sparkles, DollarSign } from 'lucide-react';
import { Button } from '@/components/ui/Button';
import { TextArea } from '@/components/ui/Forms';
import { useFocusTrap } from '@/lib/useFocusTrap';

interface NewCampaignModalProps {
  isOpen: boolean;
  onClose: () => void;
  authRequired?: boolean;
  onOpenLabs?: () => void;
  onCreate: (params: {
    title: string;
    targetMolecule: string;
    researchGoal?: string;
    spendLimitUSD: number;
    fresh: boolean;
  }) => Promise<void>;
}

interface MoleculePreset {
  id: string;
  symbol: string;
  name: string;
  qubits: number;
  bondDist: string;
  defaultTitle: string;
  description: string;
}

const PRESETS: MoleculePreset[] = [
  {
    id: 'H2',
    symbol: 'H₂',
    name: 'Hydrogen Molecule',
    qubits: 2,
    bondDist: '0.7414 Å',
    defaultTitle: 'H2 Ground State Potential Energy Surface',
    description: 'Minimal 2-qubit benchmark for variational quantum eigensolver verification.',
  },
  {
    id: 'LiH',
    symbol: 'LiH',
    name: 'Lithium Hydride',
    qubits: 4,
    bondDist: '1.5957 Å',
    defaultTitle: 'Lithium Hydride Ground State Dissociation',
    description: '4-qubit heteronuclear diatomic molecule with non-trivial ionic bonding character.',
  },
  {
    id: 'BeH2',
    symbol: 'BeH₂',
    name: 'Beryllium Hydride',
    qubits: 6,
    bondDist: '1.3300 Å',
    defaultTitle: 'BeH2 Linear Potential Energy Surface',
    description: '6-qubit linear polyatomic molecule testing active-space reduction and depth pruning.',
  },
  {
    id: 'H2O',
    symbol: 'H₂O',
    name: 'Water Molecule',
    qubits: 8,
    bondDist: '0.9575 Å',
    defaultTitle: 'H2O Asymmetric Stretch Active Space',
    description: '8-qubit bent triatomic system with strong electron correlation in the valence shell.',
  },
  {
    id: 'N2',
    symbol: 'N₂',
    name: 'Dinitrogen',
    qubits: 6,
    bondDist: '1.0977 Å',
    defaultTitle: 'N2 Triple Bond Dissociation VQE',
    description: '6-qubit strongly correlated triple bond dissociation challenge for quantum chemistry.',
  },
  {
    id: 'CO',
    symbol: 'CO',
    name: 'Carbon Monoxide',
    qubits: 6,
    bondDist: '1.1283 Å',
    defaultTitle: 'CO Dipole Ground State Optimization',
    description: '6-qubit polar molecule requiring precise multi-reference electron correlation.',
  },
  {
    id: 'TFIM-4q',
    symbol: 'TFIM',
    name: '1D Ising Spin Chain',
    qubits: 4,
    bondDist: 'g/J = 1.0',
    defaultTitle: '1D TFIM Quantum Phase Transition',
    description: '4-qubit Transverse-Field Ising Model for phase transition, finite-size scaling, and quench dynamics.',
  },
  {
    id: 'QEC-MultiDomain',
    symbol: 'QEC',
    name: 'QEC & Multi-Domain Frontier',
    qubits: 18,
    bondDist: 'CSS / Multi',
    defaultTitle: 'QEC & Multi-Domain Frontier Discovery',
    description: 'Multi-domain scope for qLDPC codes (Q1–Q5), chemistry VQE, spin chains, and QAOA without single-molecule filtering.',
  },
];

export function NewCampaignModal({ isOpen, onClose, authRequired, onOpenLabs, onCreate }: NewCampaignModalProps) {
  if (!isOpen) return null;
  return <NewCampaignModalBody onClose={onClose} authRequired={authRequired} onOpenLabs={onOpenLabs} onCreate={onCreate} />;
}

function NewCampaignModalBody({ onClose, authRequired, onOpenLabs, onCreate }: Omit<NewCampaignModalProps, 'isOpen'>) {
  const [selectedMolecule, setSelectedMolecule] = useState<string>('H2');
  const [customMolecule, setCustomMolecule] = useState<string>('');
  const [title, setTitle] = useState<string>('H2 Ground State Potential Energy Surface');
  const [titleTouched, setTitleTouched] = useState<boolean>(false);
  const [researchGoal, setResearchGoal] = useState<string>('');
  const [spendLimit, setSpendLimit] = useState<number>(100);
  const [isSubmitting, setIsSubmitting] = useState<boolean>(false);
  // Inline validation state: invalid input blocks onCreate (never a silent
  // fallback to the preset), and a server/transport refusal renders verbatim
  // with the modal kept OPEN.
  const [titleError, setTitleError] = useState<string | null>(null);
  const [moleculeError, setMoleculeError] = useState<string | null>(null);
  const [submitError, setSubmitError] = useState<string | null>(null);

  const modalRef = useRef<HTMLDivElement>(null);
  useFocusTrap(true, modalRef);

  // Auto-update title when selecting preset only if title was blank or a preset default.
  const handleSelectPreset = (preset: MoleculePreset) => {
    setSelectedMolecule(preset.id);
    setCustomMolecule('');
    setMoleculeError(null);
    const trimmed = title.trim();
    if (trimmed === '' || PRESETS.some((p) => p.defaultTitle === trimmed)) {
      setTitle(preset.defaultTitle);
      setTitleError(null);
    }
  };

  // Inline validators (Wave-2): trimmed title >= 3 chars; a non-empty custom
  // molecule must look like a chemical formula or SMILES. An invalid custom
  // value is an error next to the field — never a silent fallback to the
  // selected preset.
  const validateTitle = (v: string): string | null =>
    v.trim().length >= 3 ? null : 'Campaign name must be at least 3 characters (leading/trailing spaces ignored).';

  const validateCustomMolecule = (v: string): string | null => {
    const t = v.trim();
    if (t === '') return null;
    if (t.length > 200) {
      return `Custom molecule is ${t.length} characters (max 200) — shorten it or clear the field to use the preset.`;
    }
    if (!/[A-Za-z]/.test(t)) {
      return `Custom molecule "${t}" must contain an element symbol — fix it or clear the field to use the preset.`;
    }
    if (!/^[A-Za-z0-9@+\-\[\]\(\)=#$%\/\\.:*]+$/.test(t)) {
      return `Custom molecule "${t}" is not a valid formula/SMILES (no spaces; allowed: letters, digits, []()=#+@/%\\.:*-) — fix it or clear the field to use the preset.`;
    }
    return null;
  };

  useEffect(() => {
    const handleKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        onClose();
      }
    };
    window.addEventListener('keydown', handleKeyDown);
    return () => window.removeEventListener('keydown', handleKeyDown);
  }, [onClose]);

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (isSubmitting) return;
    // Inline gate: refuse to send while a field is invalid. No silent
    // fallback — an invalid custom molecule never degrades to the preset.
    const tErr = validateTitle(title);
    const mErr = validateCustomMolecule(customMolecule);
    setTitleError(tErr);
    setMoleculeError(mErr);
    if (tErr || mErr) return;
    const finalMolecule = customMolecule.trim() ? customMolecule.trim() : selectedMolecule;
    const finalTitle = title.trim();

    setIsSubmitting(true);
    setSubmitError(null);
    try {
      await onCreate({
        title: finalTitle,
        targetMolecule: finalMolecule,
        researchGoal: researchGoal.trim() || undefined,
        spendLimitUSD: spendLimit,
        fresh: true,
      });
      onClose();
    } catch (err) {
      // Server/transport refusal: keep the modal OPEN and show it verbatim.
      setSubmitError(err instanceof Error ? err.message : String(err));
    } finally {
      setIsSubmitting(false);
    }
  };

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center p-4 bg-black/75 backdrop-blur-md transition-opacity duration-200"
      onClick={(e) => {
        if (e.target === e.currentTarget && !isSubmitting) onClose();
      }}
      role="dialog"
      aria-modal="true"
      aria-labelledby="new-campaign-title"
    >
      <div
        ref={modalRef}
        className="w-full max-w-2xl bg-float border border-border-strong rounded-sheet shadow-[var(--shadow-float)] overflow-hidden transform transition-[color,background-color,border-color,box-shadow,opacity,transform,filter] animate-in fade-in zoom-in-95 duration-150 backdrop-blur-2xl flex flex-col max-h-[90vh]"
      >
        {/* Modal Header (GA-06: semantic close control, no traffic-light dots) */}
        <div className="h-11 px-5 border-b border-border bg-surface flex items-center justify-between select-none shrink-0">
          <span className="text-label font-semibold text-label-secondary font-sans tracking-wide flex items-center space-x-1.5">
            <Sparkles className="w-3.5 h-3.5 text-accent-ink" />
            <span>New Scientific Research Campaign</span>
          </span>
          <button
            type="button"
            onClick={onClose}
            disabled={isSubmitting}
            aria-label="Close new campaign dialog"
            className="inline-flex items-center gap-1 rounded-control px-2 py-1 text-caption text-muted hover:text-text hover:bg-fill-hover transition-[color,background-color] disabled:opacity-50"
          >
            <X className="w-3.5 h-3.5" aria-hidden="true" />
            <span>Close</span>
          </button>
        </div>

        {/* Modal Form Body (GA-06: scrollable content with sticky visible footer) */}
        <form onSubmit={handleSubmit} className="flex flex-col flex-1 min-h-0">
          <div className="p-6 pb-8 overflow-y-auto space-y-4 flex-1">
          {/* Header Introduction */}
          <div>
            <h2 id="new-campaign-title" className="text-subtitle font-bold text-text tracking-tight">
              Initiate Discovery Exploration
            </h2>
            <p className="text-label text-muted mt-1 leading-relaxed">
              Configure your scientific target (molecular chemistry, spin models, or QEC multi-domain), establish classical ground-truth anchors, and set sovereign guardrails.
            </p>
          </div>

          {authRequired && (
            <div role="status" data-testid="campaign-auth-notice" className="p-3 rounded-row bg-warning-wash border border-warning-edge text-warning-ink text-label flex flex-wrap items-center justify-between gap-2">
              <span>Sign in to a Lab first to create campaigns in multi-lab mode.</span>
              {onOpenLabs && (
                <Button
                  size="compact"
                  variant="secondary"
                  onClick={() => {
                    onClose();
                    onOpenLabs();
                  }}
                >
                  Open Labs Sign-In
                </Button>
              )}
            </div>
          )}

          {/* Campaign Title / Hypothesis */}
          <div className="space-y-1.5">
            <label htmlFor="new-campaign-title-input" className="block text-label font-semibold text-text">
              Research Campaign Name / Hypothesis
            </label>
            <input
              id="new-campaign-title-input"
              type="text"
              value={title}
              aria-label="Research campaign name or hypothesis"
              aria-invalid={titleError !== null}
              aria-describedby={titleError ? 'new-campaign-title-error' : undefined}
              onChange={(e) => {
                setTitle(e.target.value);
                setTitleTouched(true);
                if (titleError) setTitleError(validateTitle(e.target.value));
              }}
              placeholder="e.g., Lithium Hydride Ground State Dissociation"
              className="w-full px-3.5 py-2.5 rounded-row bg-field border border-border text-label text-text placeholder:text-faint focus:outline-none focus:border-accent focus:ring-1 focus:ring-accent-edge transition-[color,background-color,border-color,box-shadow,opacity,transform,filter] font-sans"
            />
            {titleError && (
              <p id="new-campaign-title-error" role="alert" data-testid="campaign-title-error" className="text-[12px] text-danger-ink font-sans">
                {titleError}
              </p>
            )}
          </div>

          {/* Optional Research Goal */}
          <TextArea
            label="Research Goal / Success Criterion (optional)"
            rows={2}
            value={researchGoal}
            onChange={(e) => setResearchGoal(e.target.value)}
            placeholder="e.g., Verify H2 chemical accuracy (|Δ| ≤ 1.6 mHa) or prove distance d≥3 for weight-5 BB qLDPC codes"
          />

          {/* Molecule Target Presets */}
          <div className="space-y-2">
            <div className="flex items-center justify-between">
              <label className="block text-label font-semibold text-text">
                Target Scientific System
              </label>
              <span className="text-[12px] text-muted font-mono">
                PySCF ab-initio anchor available on run
              </span>
            </div>

            <div className="grid grid-cols-2 sm:grid-cols-3 gap-2.5">
              {PRESETS.map((p) => {
                const isSelected = selectedMolecule === p.id && !customMolecule;
                return (
                  <button
                    key={p.id}
                    type="button"
                    onClick={() => handleSelectPreset(p)}
                    className={`p-3 rounded-card border text-left transition-[color,background-color,border-color,box-shadow,opacity,transform,filter] flex flex-col justify-between space-y-1 relative group ${
                      isSelected
                        ? 'bg-info-wash border-info-edge ring-1 ring-info-edge text-text shadow-sm'
                        : 'bg-card hover:bg-fill-hover border-border hover:border-border-strong text-label-secondary'
                    }`}
                  >
                    <div className="flex items-center justify-between">
                      <span className="text-body-strong font-bold font-mono tracking-tight text-text">
                        {p.symbol}
                      </span>
                      <span className="text-[12px] font-mono px-1.5 py-0.2 rounded-chip bg-fill text-info-ink">
                        {p.qubits}q
                      </span>
                    </div>
                    <div className="text-[12px] font-medium text-label-secondary truncate">
                      {p.name}
                    </div>
                    <div className="text-[12px] text-muted font-mono">
                      R = {p.bondDist}
                    </div>
                  </button>
                );
              })}
            </div>

            {/* Custom Molecule Input */}
            <div className="pt-1">
              <label htmlFor="new-campaign-molecule-input" className="sr-only">
                Custom chemical formula or SMILES
              </label>
              <input
                id="new-campaign-molecule-input"
                type="text"
                value={customMolecule}
                aria-label="Custom chemical formula or SMILES"
                aria-invalid={moleculeError !== null}
                aria-describedby={moleculeError ? 'new-campaign-molecule-error' : undefined}
                onChange={(e) => {
                  setCustomMolecule(e.target.value);
                  setMoleculeError(validateCustomMolecule(e.target.value));
                  if (e.target.value.trim() && !titleTouched) {
                    setTitle(`${e.target.value.trim()} Ground State Optimization`);
                    setTitleError(null);
                  }
                }}
                placeholder="Or specify custom chemical formula or SMILES (e.g. HF, CH4, Caffeine)..."
                className="w-full px-3.5 py-2 rounded-row bg-field border border-border text-label text-text placeholder:text-faint focus:outline-none focus:border-accent transition-[color,background-color,border-color,box-shadow,opacity,transform,filter] font-mono"
              />
              {moleculeError && (
                <p id="new-campaign-molecule-error" role="alert" data-testid="campaign-molecule-error" className="mt-1 text-[12px] text-danger-ink font-sans">
                  {moleculeError}
                </p>
              )}
            </div>
          </div>

          {/* Spend Budget Ceiling */}
          <div className="p-4 rounded-card bg-card border border-border space-y-2">
            <div className="flex justify-between items-center text-label">
              <span className="font-semibold text-text flex items-center space-x-1.5">
                <DollarSign className="w-3.5 h-3.5 text-success-ink" />
                <span>Spend Limit Mandate</span>
              </span>
              <span className="font-mono text-success-ink font-bold text-label">
                ${spendLimit.toFixed(2)} Maximum
              </span>
            </div>

            <input
              type="range"
              min="1"
              max="250"
              step="1"
              value={spendLimit}
              onChange={(e) => setSpendLimit(parseFloat(e.target.value))}
              className="w-full h-2 bg-fill rounded-control-compact appearance-none cursor-pointer accent-success focus:outline-none"
            />

            <div className="flex flex-wrap items-center justify-between gap-2 text-[12px] text-muted font-mono">
              <div className="flex items-center gap-1.5">
                {[0, 5, 25, 100, 250].map((preset) => (
                  <Button
                    key={preset}
                    size="compact"
                    variant={spendLimit === preset ? 'primary' : 'ghost'}
                    onClick={() => setSpendLimit(preset)}
                  >
                    ${preset}
                  </Button>
                ))}
              </div>
              <label className="inline-flex items-center gap-1">
                <span>Custom $</span>
                <input
                  type="number"
                  min={0}
                  max={10000}
                  step="1"
                  aria-label="Custom spend limit USD"
                  value={spendLimit}
                  onChange={(e) => {
                    const v = parseFloat(e.target.value);
                    if (Number.isFinite(v) && v >= 0) setSpendLimit(Math.min(10000, v));
                  }}
                  className="w-20 bg-field border border-border rounded-control-compact px-2 py-0.5 text-[12px] text-text font-mono"
                />
              </label>
            </div>
          </div>

          {/* Server refusal (verbatim, modal stays open) */}
          {submitError && (
            <div role="alert" data-testid="campaign-create-error" className="p-3 rounded-row bg-danger-wash border border-danger-edge text-danger-ink text-label">
              Campaign creation refused — nothing created ({submitError}).
            </div>
          )}
          </div>

          {/* Sticky Form Actions Footer (always above fold at 1440x900) */}
          <div className="px-6 py-3 border-t border-border bg-surface flex items-center justify-between shrink-0">
            <button
              type="button"
              onClick={onClose}
              disabled={isSubmitting}
              className="px-4 py-2 rounded-row text-label font-medium text-label-secondary hover:text-text hover:bg-fill-hover transition-[color,background-color,border-color,box-shadow,opacity,transform,filter] disabled:opacity-50"
            >
              Cancel
            </button>

            <button
              type="submit"
              disabled={isSubmitting}
              className="px-5 py-2.5 rounded-row bg-accent hover:bg-lit text-on-accent text-label font-semibold flex items-center space-x-2 transition-[color,background-color,border-color,box-shadow,opacity,transform,filter] shadow-lg active:scale-95 disabled:opacity-50"
            >
              <Sparkles className="w-3.5 h-3.5" />
              <span>{isSubmitting ? 'Creating Campaign...' : 'Create Research Campaign'}</span>
            </button>
          </div>
        </form>
      </div>
    </div>
  );
}
