'use client';

import React, { useState, useEffect, useCallback, useRef, useMemo } from 'react';
import { Button } from '@/components/ui/Button';
import { Checkbox, Field, Select } from '@/components/ui/Forms';
import {
  Cpu,
  RefreshCw,
  Sliders,
  Send,
  Zap,
  Globe,
  Database,
  CheckCircle2,
  AlertCircle,
  AlertTriangle,
  ShieldAlert,
  ArrowUp,
  ArrowDown,
  Plus,
  Trash2,
  Radar,
} from 'lucide-react';
import {
  cancelLLMEvalBootstrap,
  clearLLMProviderKey,
  discoverLocalLLMProviders,
  fetchCapabilities,
  fetchLLMEvalBootstrap,
  fetchLLMSettings,
  probeOperatorAccess,
  startLLMEvalBootstrap,
  saveLLMSettings,
  setRuntimeOperatorBearer,
  UNAUTH_EVENT,
  fetchLLMModels,
  testLLM,
  verifyLLMProvider,
  type CapabilitiesPayload,
  type DiscoveredLocalProbe,
  type DiscoveredLocalServer,
  type LLMEvalBootstrapRun,
  type VerifyProviderResult,
} from '@/lib/api';
import { subscribeInvalidation } from '@/domain/invalidation';
import { formatDecimal } from '@/lib/format-science';
import { modelDrift } from '@/lib/model-catalogue';
import { AirGapToggleButton } from '@/components/common/AirGapControl';
import { BudgetSummaryStrip } from '@/components/common/BudgetSummaryStrip';
import { useWriteSettlement } from '@/domain/use-write-settlement';
import { fetchAccess, hasOperatorBearer, useAuthPhase } from '@/domain/auth-state';
import { writeSettlementLabel } from '@/domain/write-settlement';

let settingsTabSeq = 0;

interface ProviderConfig {
  type: string;
  name: string;
  base_url: string;
  api_key?: string;
  default_model: string;
  wire?: string;
  enabled: boolean;
  is_local: boolean;
  timeout_sec: number;
  last_success_at?: string;
  has_key?: boolean;
  secret_source?: 'env' | 'sealed_db' | 'plaintext_db' | 'none' | string;
  key_status?: 'missing' | 'set' | 'valid' | 'invalid' | string;
  last_fault?: string;
  last_checked_at?: string;
  clear_key?: boolean;
}

interface ModelTarget {
  provider: string;
  model: string;
}

interface RoleModelAssignment {
  role: string;
  provider: string;
  model: string;
  fallback?: ModelTarget[];
  temperature?: number;
  top_p?: number;
  seed?: number;
  max_tokens?: number;
  reasoning_effort?: string;
}

interface RoleMeta {
  role: string;
  group: 'interactive' | 'tribunal' | 'autonomous' | string;
  label: string;
  description: string;
}

interface SettingsPayload {
  active_provider: string;
  active_model: string;
  air_gapped: boolean;
  temperature: number;
  max_tokens: number;
  disable_dsml_fallback?: boolean;
  cloud_llm_opt_in?: boolean;
  production_mode?: boolean;
  revision?: number;
  providers: Record<string, ProviderConfig>;
  role_assignments: Record<string, RoleModelAssignment>;
  role_catalog?: RoleMeta[];
}

interface ModelCapabilities {
  vision?: boolean;
  tools?: boolean;
  reasoning?: boolean;
  structured_output?: boolean;
  streaming?: boolean;
}

interface ModelInfo {
  id: string;
  owned_by?: string;
  max_model_len?: number;
  context_window?: number;
  max_output_tokens?: number;
  provider: string;
  is_default?: boolean;
  capabilities?: ModelCapabilities;
  priced?: boolean;
  price_source?: string;
  input_per_1k_usd?: number;
  output_per_1k_usd?: number;
}

interface TestResult {
  success: boolean;
  provider?: string;
  wire?: string;
  reply?: string;
  model?: string;
  duration_ms?: number;
  gen_tok_per_sec?: number;
  prompt_tok_per_sec?: number;
  attempt_count?: number;
  cost_usd?: number;
  error?: string;
}

const DEFAULT_ROLE_META: RoleMeta[] = [
  { role: 'copilot', group: 'interactive', label: 'Copilot', description: 'Primary interactive research assistant and command-dock chat' },
  { role: 'codesign', group: 'interactive', label: 'Co-Design', description: 'Bounded quantum-circuit co-design proposal and hardware tradeoffs' },
  { role: 'ansatz-scout', group: 'tribunal', label: 'Ansatz Scout', description: 'Proposes candidate Hamiltonians, variational circuits, and experiments' },
  { role: 'disconfirmation-officer', group: 'tribunal', label: 'Disconfirmation Officer', description: 'Adversarially critiques proposals and hunts counter-evidence' },
  { role: 'device-auditor', group: 'tribunal', label: 'Device Auditor', description: 'Verifies hardware topology, noise constraints, and calibration telemetry' },
  { role: 'epistemic-scribe', group: 'tribunal', label: 'Epistemic Scribe', description: 'Synthesizes tribunal evidence into consensus and claim records' },
  { role: 'coder', group: 'autonomous', label: 'Autoresearch Coder', description: 'Generates bounded code and circuit mutations in autoresearch loops' },
  { role: 'critic', group: 'autonomous', label: 'Autoresearch Critic', description: 'Evaluates candidate diffs and rejects speculative regressions' },
  { role: 'supervisor', group: 'autonomous', label: 'Meta-Search Supervisor', description: 'Guides outer meta-search evolution strategies across stalled frontiers' },
];

const ROLE_GROUP_HEADERS: Array<{ key: string; title: string }> = [
  { key: 'interactive', title: 'Interactive Assistant' },
  { key: 'tribunal', title: 'Research Tribunal' },
  { key: 'autonomous', title: 'Autonomous Loops' },
];

const DEFAULT_PROVIDER_URLS: Record<string, string> = {
  strata: 'http://127.0.0.1:47831/v1',
  omlx: 'http://127.0.0.1:8787/v1',
  ollama: 'http://127.0.0.1:11434/v1',
  lmstudio: 'http://127.0.0.1:1234/v1',
  openai: 'https://api.openai.com/v1',
  anthropic: 'https://api.anthropic.com/v1',
  google: 'https://generativelanguage.googleapis.com/v1beta',
  opencode: 'https://opencode.ai/inference/openai/v1',
  openrouter: 'https://openrouter.ai/api/v1',
  nvidia: 'https://integrate.api.nvidia.com/v1',
  xai: 'https://api.x.ai/v1',
  mistral: 'https://api.mistral.ai/v1',
  groq: 'https://api.groq.com/openai/v1',
  custom: 'http://127.0.0.1:8080/v1',
};

const WIRE_OPTIONS = [
  { value: '', label: 'auto (provider default)' },
  { value: 'chat_completions', label: 'chat_completions (/chat/completions)' },
  { value: 'openai_responses', label: 'openai_responses (/responses)' },
  { value: 'anthropic_messages', label: 'anthropic_messages (/v1/messages)' },
  { value: 'gemini', label: 'gemini (:generateContent)' },
  { value: 'ollama_native', label: 'ollama_native (/api/chat)' },
];

function locateSaveSection(
  reason: string,
  settings: SettingsPayload,
): { section: string; provider?: string; message: string } {
  const lower = reason.toLowerCase();
  for (const [pt, pc] of Object.entries(settings.providers)) {
    if (lower.includes(pt.toLowerCase()) || (pc.name && lower.includes(pc.name.toLowerCase()))) {
      return { section: `provider ${pc.name}`, provider: pt, message: reason };
    }
  }
  if (lower.includes('temperature') || lower.includes('top_p') || lower.includes('max_token') || lower.includes('max token') || lower.includes('reasoning')) {
    return { section: 'generation defaults', message: reason };
  }
  if (lower.includes('active_model') || lower.includes('active model')) {
    return { section: 'generation defaults', message: reason };
  }
  if (lower.includes('active_provider') || lower.includes('active provider')) {
    return { section: 'generation defaults', message: reason };
  }
  if (lower.includes('role') || lower.includes('routing') || lower.includes('assign') || lower.includes('fallback')) {
    return { section: 'agent routing', message: reason };
  }
  if (lower.includes('air_gap') || lower.includes('air-gap') || lower.includes('airgap')) {
    return { section: 'air-gap controls', message: reason };
  }
  if (lower.includes('dsml')) {
    return { section: 'air-gap controls', message: reason };
  }
  if (lower.includes('api key') || lower.includes('api_key') || lower.includes('apikey')) {
    return { section: 'provider credentials', message: reason };
  }
  return { section: 'general', message: reason };
}

function providerStandingBadge(pc: ProviderConfig): { label: string; toneClass: string } | null {
  if (pc.key_status === 'valid') {
    return {
      label: 'KEY VALID',
      toneClass: 'text-success-ink bg-success-wash border-success-edge',
    };
  }
  if (pc.key_status === 'invalid') {
    return {
      label: `KEY INVALID${pc.last_fault && pc.last_fault !== 'none' ? ` · ${pc.last_fault}` : ''}`,
      toneClass: 'text-danger-ink bg-danger-wash border-danger-edge',
    };
  }
  if (!pc.is_local && pc.key_status === 'set') {
    return {
      label: 'KEY SET (UNVERIFIED)',
      toneClass: 'text-warning-ink bg-warning-wash border-warning-edge',
    };
  }
  if (!pc.is_local && (pc.key_status === 'missing' || pc.has_key === false)) {
    return {
      label: 'KEY MISSING',
      toneClass: 'text-muted bg-tile border-border',
    };
  }
  if (pc.is_local && pc.last_fault && pc.last_fault !== 'none') {
    return {
      label: pc.last_fault.toUpperCase(),
      toneClass: 'text-warning-ink bg-warning-wash border-warning-edge',
    };
  }
  return null;
}

export function LLMSettings() {
  const [settings, setSettings] = useState<SettingsPayload | null>(null);
  const [baseline, setBaseline] = useState<string | null>(null);
  const [omlxModels, setOmlxModels] = useState<ModelInfo[]>([]);
  const [modelErrors, setModelErrors] = useState<Record<string, string>>({});
  const [clearingKeyFor, setClearingKeyFor] = useState<string | null>(null);
  const [verifyingFor, setVerifyingFor] = useState<string | null>(null);
  const [verifyResults, setVerifyResults] = useState<Record<string, VerifyProviderResult>>({});
  const [verifyErrors, setVerifyErrors] = useState<Record<string, string>>({});
  const verifyGenRef = useRef<Record<string, number>>({});

  const [discovering, setDiscovering] = useState(false);
  const [discoveredServers, setDiscoveredServers] = useState<DiscoveredLocalServer[] | null>(null);
  const [discoveredPorts, setDiscoveredPorts] = useState<number[]>([]);
  const [discoveredProbes, setDiscoveredProbes] = useState<DiscoveredLocalProbe[]>([]);
  const [discoverError, setDiscoverError] = useState<string | null>(null);

  const [expandedRoles, setExpandedRoles] = useState<Record<string, boolean>>({});
  const [profileStatus, setProfileStatus] = useState<string | null>(null);

  const [saving, setSaving] = useState(false);
  const [testing, setTesting] = useState(false);
  const [testResult, setTestResult] = useState<TestResult | null>(null);
  const [testPrompt, setTestPrompt] = useState('Confirm you are active and describe how you optimize a VQE ansatz.');
  const [benchProvider, setBenchProvider] = useState('');
  const [benchRole, setBenchRole] = useState('copilot');
  const [benchModel, setBenchModel] = useState('');

  const [saveStatus, setSaveStatus] = useState<string>('');
  const [pendingEvalAck, setPendingEvalAck] = useState(false);
  const [saveSectionError, setSaveSectionError] = useState<{ section: string; provider?: string; message: string } | null>(null);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [peerEditing, setPeerEditing] = useState(false);
  const [operatorBearerInput, setOperatorBearerInput] = useState('');
  const [operatorBearerActive, setOperatorBearerActive] = useState(false);
  const [operatorAuthPending, setOperatorAuthPending] = useState(false);
  const [operatorAuthError, setOperatorAuthError] = useState<string | null>(null);
  const [dependencyGraph, setDependencyGraph] = useState<CapabilitiesPayload['dependency_graph'] | null>(null);
  const [dependencyBusy, setDependencyBusy] = useState(false);
  const [dependencyError, setDependencyError] = useState<string | null>(null);
  const [evalRun, setEvalRun] = useState<LLMEvalBootstrapRun | null>(null);
  const [evalBootstrapBusy, setEvalBootstrapBusy] = useState(false);
  const [evalBootstrapError, setEvalBootstrapError] = useState<string | null>(null);
  const [evalRole, setEvalRole] = useState('copilot');
  const [evalProvider, setEvalProvider] = useState('');
  const [evalModel, setEvalModel] = useState('');
  const [evalMaxTokens, setEvalMaxTokens] = useState('512');
  const [evalTimeoutSec, setEvalTimeoutSec] = useState('120');
  const [evalBudgetUsd, setEvalBudgetUsd] = useState('0');
  const [evalReasoningEffort, setEvalReasoningEffort] = useState('');
  const [evalStructuredOutput, setEvalStructuredOutput] = useState(false);
  const [evalConfirm, setEvalConfirm] = useState(false);
  const tabIdRef = useRef<string>('');
  const editChannelRef = useRef<BroadcastChannel | null>(null);
  const settlement = useWriteSettlement();
  const authPhase = useAuthPhase();
  const [settingsWriteAllowed, setSettingsWriteAllowed] = useState(false);
  const refreshAccess = useCallback(async (): Promise<boolean> => {
    try {
      const access = await fetchAccess();
      const allowed = access?.settings_write_allowed === true;
      setSettingsWriteAllowed(allowed);
      return allowed;
    } catch {
      setSettingsWriteAllowed(false);
      return false;
    }
  }, []);
  useEffect(() => {
    let live = true;
    void fetchAccess().then((access) => {
      if (live) setSettingsWriteAllowed(access?.settings_write_allowed === true);
    }).catch(() => {
      if (live) setSettingsWriteAllowed(false);
    });
    return () => { live = false; };
  }, [authPhase]);
  // Clear the memory-only operator bearer whenever this surface unmounts or
  // the backend reports unauthorized; nothing is persisted to browser storage.
  useEffect(() => {
    const clearRuntime = () => {
      setRuntimeOperatorBearer(null);
      setOperatorBearerActive(false);
      setSettingsWriteAllowed(false);
    };
    const onUnauthorized = () => clearRuntime();
    window.addEventListener(UNAUTH_EVENT, onUnauthorized);
    return () => {
      window.removeEventListener(UNAUTH_EVENT, onUnauthorized);
      setRuntimeOperatorBearer(null);
    };
  }, []);
  const applyOperatorBearer = useCallback(async () => {
    const candidate = operatorBearerInput.trim();
    if (!candidate) {
      setOperatorAuthError('Enter an operator bearer before enabling operator authority.');
      return;
    }
    setOperatorAuthPending(true);
    setOperatorAuthError(null);
    try {
      const access = await probeOperatorAccess(candidate);
      if (!access || access.settings_write_allowed !== true) {
        setOperatorAuthError('Operator bearer refused — the backend did not grant settings write authority. Nothing was stored or changed.');
        return;
      }
      setRuntimeOperatorBearer(candidate);
      setOperatorBearerActive(true);
      setSettingsWriteAllowed(true);
      setOperatorBearerInput('');
    } finally {
      setOperatorAuthPending(false);
    }
  }, [operatorBearerInput]);
  const clearOperatorBearer = useCallback(async () => {
    setRuntimeOperatorBearer(null);
    setOperatorBearerActive(false);
    setOperatorBearerInput('');
    setOperatorAuthError(null);
    await refreshAccess();
  }, [refreshAccess]);
  // Global LLM settings writes are operator-authorized. The backend reports
  // exactly whether this request may write (operator bearer, or default-lab
  // single-lab local session); multi-lab lab sessions stay read-only.
  const writable = operatorBearerActive || hasOperatorBearer() || settingsWriteAllowed;
  const defaultEvalModel = settings?.active_model || settings?.providers[settings.active_provider]?.default_model || '';
  const effectiveEvalProvider = evalProvider || settings?.active_provider || '';
  const effectiveEvalModel = evalModel || defaultEvalModel;
  const evalRunId = evalRun?.run_id ?? '';
  const evalRunStatus = evalRun?.status ?? '';
  useEffect(() => {
    if (!evalRunId || (evalRunStatus !== 'running' && evalRunStatus !== 'cancelling')) return;
    const timer = setInterval(() => {
      void fetchLLMEvalBootstrap(evalRunId).then((res) => {
        if (res.ok && res.data.run) setEvalRun(res.data.run);
        else if (!res.ok) setEvalBootstrapError(res.error);
      });
    }, 1000);
    return () => clearInterval(timer);
  }, [evalRunId, evalRunStatus]);
  const handleCheckDependencies = useCallback(async () => {
    setDependencyBusy(true);
    setDependencyError(null);
    try {
      const caps = await fetchCapabilities();
      if (!caps?.dependency_graph || !Array.isArray(caps.dependency_graph.nodes)) {
        setDependencyError('Dependency readiness unavailable — /api/capabilities did not return a dependency graph.');
        setDependencyGraph(null);
        return;
      }
      setDependencyGraph(caps.dependency_graph);
    } catch (err) {
      setDependencyError(err instanceof Error ? err.message : String(err));
    } finally {
      setDependencyBusy(false);
    }
  }, []);
  const handleEvalBootstrapStart = useCallback(async () => {
    if (!writable || !settings) {
      setEvalBootstrapError('Operator authority is required to start a bounded eval run.');
      return;
    }
    if (!evalConfirm) {
      setEvalBootstrapError('Explicit confirmation is required before starting a bounded eval run.');
      return;
    }
    const provider = effectiveEvalProvider.trim();
    const model = effectiveEvalModel.trim();
    if (!provider || !model) {
      setEvalBootstrapError('Provider and model are required.');
      return;
    }
    const maxTokens = Number(evalMaxTokens);
    const timeoutSec = Number(evalTimeoutSec);
    const budget = Number(evalBudgetUsd);
    if (!Number.isSafeInteger(maxTokens) || maxTokens < 1 || maxTokens > 32768) {
      setEvalBootstrapError('max_tokens must be an integer in [1,32768].');
      return;
    }
    if (!Number.isSafeInteger(timeoutSec) || timeoutSec < 1 || timeoutSec > 900) {
      setEvalBootstrapError('timeout_s must be an integer in [1,900].');
      return;
    }
    if (!Number.isFinite(budget) || budget < 0 || budget > 1000) {
      setEvalBootstrapError('budget_usd must be a finite number in [0,1000].');
      return;
    }
    setEvalBootstrapBusy(true);
    setEvalBootstrapError(null);
    try {
      const res = await startLLMEvalBootstrap({
        role: evalRole.trim() || 'copilot', provider, model,
        max_tokens: maxTokens, timeout_s: timeoutSec, budget_usd: budget,
        ...(evalReasoningEffort ? { reasoning_effort: evalReasoningEffort } : {}),
        structured_output: evalStructuredOutput,
        confirm: true,
      });
      if (!res.ok) {
        setEvalBootstrapError(res.error);
        return;
      }
      setEvalRun(res.data.run);
      setEvalConfirm(false);
    } finally {
      setEvalBootstrapBusy(false);
    }
  }, [effectiveEvalModel, effectiveEvalProvider, evalBudgetUsd, evalConfirm, evalMaxTokens, evalReasoningEffort, evalRole, evalStructuredOutput, evalTimeoutSec, settings, writable]);
  const handleEvalBootstrapCancel = useCallback(async () => {
    setEvalBootstrapBusy(true);
    try {
      const res = await cancelLLMEvalBootstrap(evalRun?.run_id);
      if (res.ok && res.data.run) setEvalRun(res.data.run);
      else if (!res.ok) setEvalBootstrapError(res.error);
    } finally {
      setEvalBootstrapBusy(false);
    }
  }, [evalRun?.run_id]);
  const [tokenError, setTokenError] = useState<string | null>(null);
  const [keyEdits, setKeyEdits] = useState<Record<string, string>>({});
  const dirty =
    (settings != null && baseline != null && JSON.stringify(settings) !== baseline) ||
    Object.values(keyEdits).some((v) => v.trim() !== '');

  useEffect(() => {
    if (!tabIdRef.current) {
      tabIdRef.current = typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function'
        ? crypto.randomUUID()
        : `tab-${settingsTabSeq += 1}`;
    }
    if (typeof BroadcastChannel === 'undefined') return;
    const channel = new BroadcastChannel('kubona-llm-settings-edit');
    editChannelRef.current = channel;
    let clearTimer: ReturnType<typeof setTimeout> | null = null;
    channel.onmessage = (event: MessageEvent) => {
      const data = event.data as { type?: unknown; tabId?: unknown } | null;
      if (!data || data.type !== 'editing' || data.tabId === tabIdRef.current) return;
      setPeerEditing(true);
      if (clearTimer) clearTimeout(clearTimer);
      clearTimer = setTimeout(() => setPeerEditing(false), 4000);
    };
    return () => {
      channel.close();
      editChannelRef.current = null;
      if (clearTimer) clearTimeout(clearTimer);
    };
  }, []);

  useEffect(() => {
    if (!dirty || !editChannelRef.current) return;
    editChannelRef.current.postMessage({ type: 'editing', tabId: tabIdRef.current });
  }, [dirty, settings, keyEdits]);

  const modelLookup = useMemo(() => {
    const map = new Map<string, ModelInfo>();
    for (const m of omlxModels) {
      map.set(`${m.provider}:${m.id}`, m);
    }
    return map;
  }, [omlxModels]);

  const activeProvider = settings?.active_provider;
  const settingsProviders = settings?.providers;
  const loadModels = useCallback(() => {
    const providerSet = new Set<string>(['omlx']);
    if (activeProvider) providerSet.add(activeProvider);
    if (settingsProviders) {
      for (const [pt, pc] of Object.entries(settingsProviders)) {
        if (pc.enabled) providerSet.add(pt);
      }
    }
    const providers = Array.from(providerSet);
    const lists = providers.map((p) =>
      fetchLLMModels(p).then(
        (data) => {
          const models = Array.isArray((data as { models?: ModelInfo[] })?.models)
            ? (data as { models: ModelInfo[] }).models.map((m) => ({ ...m, provider: m.provider || p }))
            : [];
          const err = typeof (data as { error?: unknown })?.error === 'string'
            ? String((data as { error: string }).error).trim()
            : '';
          return { provider: p, models, error: err };
        },
        (err) => ({ provider: p, models: [] as ModelInfo[], error: err instanceof Error ? err.message : String(err) }),
      ),
    );
    void Promise.all(lists).then((results) => {
      const all: ModelInfo[] = [];
      const errs: Record<string, string> = {};
      for (const r of results) {
        if (r.error) errs[r.provider] = r.error;
        for (const m of r.models) {
          if (!all.some((x) => x.id === m.id && x.provider === m.provider)) {
            all.push(m);
          }
        }
      }
      setModelErrors(errs);
      setOmlxModels(all);
    });
  }, [activeProvider, settingsProviders]);

  const loadAll = useCallback(() => {
    fetchLLMSettings()
      .then((data) => {
        if (data) {
          setSettings(data as unknown as SettingsPayload);
          setBaseline(JSON.stringify(data));
        } else {
          setLoadError('Settings refused — backend returned nothing. Retry to reload.');
        }
      })
      .catch((err) => setLoadError(`Failed to load LLM settings: ${err instanceof Error ? err.message : String(err)}`));
  }, []);

  useEffect(() => {
    loadModels();
  }, [loadModels]);

  useEffect(() => {
    loadAll();
  }, [loadAll]);

  useEffect(() => {
    return subscribeInvalidation(['llm'], () => {
      if (!dirty) {
        loadAll();
      }
    });
  }, [dirty, loadAll]);

  const handleSave = async (acknowledgeUnevaluated = false) => {
    if (!settings) return;
    if (!writable) {
      setSaveStatus('Read-only session — LLM settings writes require operator authority (operator bearer, or default lab admin in single-lab local mode). Nothing changed.');
      return;
    }
    setSaving(true);
    setSaveStatus('');
    setSaveSectionError(null);
    if (!acknowledgeUnevaluated) setPendingEvalAck(false);
    const requestId = settlement.begin('LLM settings');
    try {
      const providers: Record<string, ProviderConfig> = {};
      for (const [pt, pc] of Object.entries(settings.providers)) {
        providers[pt] = { ...pc, api_key: keyEdits[pt] ?? '' };
      }
      const res = await saveLLMSettings({
        ...settings,
        providers,
        ...(acknowledgeUnevaluated ? { acknowledge_unevaluated: true } : {}),
      } as unknown as Record<string, unknown>);
      if (res.ok) {
        settlement.applied(requestId, 'LLM settings persisted');
        setPendingEvalAck(false);
        setSaveStatus('✅ Settings persisted successfully to SQLite ledger.');
        setKeyEdits({});
        setBaseline(JSON.stringify(settings));
        loadAll();
      } else if (res.evalGate) {
        const reason = res.error || 'copilot model is unevaluated on the pinned fixtures';
        settlement.refused(requestId, reason);
        setPendingEvalAck(true);
        setSaveStatus(`⚠ Save refused — ${reason}. Nothing changed; acknowledge deliberately to save anyway.`);
      } else if (res.conflict) {
        const reason = res.error || 'settings changed since they were loaded';
        settlement.refused(requestId, reason);
        loadAll();
        setSaveStatus(`❌ Save refused — settings changed since this page was loaded (${reason}). Reloaded the current settings; nothing from this save was written.`);
      } else {
        const reason = res.error || 'no reason';
        settlement[res.unknown ? 'unknown' : 'refused'](requestId, reason);
        const mapped = locateSaveSection(reason, settings);
        setSaveSectionError(mapped);
        setSaveStatus(`❌ Failed to persist settings — backend refused (${mapped.section}: ${reason}). Nothing changed.`);
      }
    } catch (err) {
      const reason = err instanceof Error ? err.message : String(err);
      settlement.unknown(requestId, reason);
      const mapped = locateSaveSection(reason, settings);
      setSaveSectionError(mapped);
      setSaveStatus(`❌ Network error (${mapped.section}: ${reason}) — nothing changed.`);
    } finally {
      setSaving(false);
    }
  };

  const handleClearKey = async (pt: string) => {
    setClearingKeyFor(pt);
    setSaveSectionError(null);
    const requestId = settlement.begin(`clear key (${pt})`);
    try {
      const res = await clearLLMProviderKey(pt);
      if (res.ok) {
        settlement.applied(requestId, `removed key for ${pt}`);
        setKeyEdits((prev) => {
          const next = { ...prev };
          delete next[pt];
          return next;
        });
        if (res.settings) {
          setSettings(res.settings as unknown as SettingsPayload);
          setBaseline(JSON.stringify(res.settings));
        } else {
          loadAll();
        }
        setSaveStatus(`Removed stored API key for ${pt}.`);
      } else {
        const reason = res.error || 'clear refused';
        settlement.refused(requestId, reason);
        setSaveSectionError({ section: `provider ${pt}`, provider: pt, message: reason });
        setSaveStatus(`❌ Failed to remove key for ${pt}: ${reason}`);
      }
    } finally {
      setClearingKeyFor(null);
    }
  };

  const handleVerifyProvider = async (pt: string) => {
    if (!settings) return;
    const pc = settings.providers[pt];
    if (!pc) return;
    const nextGen = (verifyGenRef.current[pt] ?? 0) + 1;
    verifyGenRef.current[pt] = nextGen;
    setVerifyingFor(pt);
    setVerifyErrors((prev) => ({ ...prev, [pt]: '' }));
    try {
      const transientKey = (keyEdits[pt] ?? '').trim();
      const res = await verifyLLMProvider(pt, {
        api_key: transientKey || undefined,
        base_url: pc.base_url || undefined,
        wire: pc.wire || undefined,
        check_generation: nextGen,
      });
      if (verifyGenRef.current[pt] !== nextGen) {
        return;
      }
      if (res.verification) {
        setVerifyResults((prev) => ({ ...prev, [pt]: res.verification! }));
        if (res.verification.models && res.verification.models.length > 0) {
          const discovered: ModelInfo[] = res.verification.models
            .map((raw) => {
              const m = raw as Partial<ModelInfo>;
              return {
                ...m,
                id: String(m.id ?? ''),
                provider: String(m.provider || pt),
              };
            })
            .filter((m) => m.id !== '');
          setOmlxModels((prev) => {
            const retained = prev.filter((x) => x.provider !== pt);
            return [...retained, ...discovered];
          });
        }
        if (res.settings) {
          const serverSnap = res.settings as unknown as SettingsPayload;
          if (!dirty) {
            setSettings(serverSnap);
            setBaseline(JSON.stringify(serverSnap));
          } else {
            const updatedProv = serverSnap.providers?.[pt];
            if (updatedProv) {
              setSettings((prev) =>
                prev
                  ? {
                      ...prev,
                      providers: {
                        ...prev.providers,
                        [pt]: {
                          ...prev.providers[pt],
                          key_status: updatedProv.key_status,
                          last_fault: updatedProv.last_fault,
                          last_checked_at: updatedProv.last_checked_at,
                        },
                      },
                    }
                  : prev,
              );
            }
          }
        }
      } else {
        setVerifyErrors((prev) => ({ ...prev, [pt]: res.error || 'Verification refused' }));
      }
    } finally {
      if (verifyGenRef.current[pt] === nextGen) {
        setVerifyingFor((cur) => (cur === pt ? null : cur));
      }
    }
  };

  const handleDiscoverLocal = async () => {
    setDiscovering(true);
    setDiscoverError(null);
    try {
      const res = await discoverLocalLLMProviders();
      if (res.error) {
        setDiscoverError(res.error);
      }
      setDiscoveredServers(res.servers ?? []);
      setDiscoveredPorts(res.ports_scanned ?? []);
      setDiscoveredProbes(res.probes ?? []);
    } catch (err) {
      setDiscoverError(err instanceof Error ? err.message : String(err));
    } finally {
      setDiscovering(false);
    }
  };

  const handleAttachDiscovered = (server: DiscoveredLocalServer) => {
    if (!settings) return;
    const candidateType =
      server.provider === 'ollama' || server.provider === 'lmstudio' || server.provider === 'omlx' || server.provider === 'strata'
        ? server.provider
        : 'custom';
    const targetType = settings.providers[candidateType] ? candidateType : 'custom';
    const prevCfg = settings.providers[targetType];
    if (!prevCfg) return;
    const firstModel = server.models?.[0] || prevCfg.default_model;
    setSettings((prev) => {
      if (!prev) return prev;
      return {
        ...prev,
        providers: {
          ...prev.providers,
          [targetType]: {
            ...prev.providers[targetType],
            base_url: server.base_url,
            enabled: true,
            wire: server.wire || prev.providers[targetType].wire,
            default_model: firstModel || prev.providers[targetType].default_model,
          },
        },
      };
    });
    if (server.models && server.models.length > 0) {
      setOmlxModels((prev) => {
        const retained = prev.filter((x) => x.provider !== targetType);
        return [
          ...retained,
          ...server.models.map((id) => ({
            id,
            max_model_len: server.context_window,
            provider: targetType,
          })),
        ];
      });
    }
    setProfileStatus(
      `Staged ${server.provider} (${server.base_url}) onto provider slot "${targetType}". Click Save Settings to persist.`,
    );
  };

  const setProvider = (pt: string, patch: Partial<ProviderConfig>) => {
    setSettings((prev) => {
      if (!prev) return prev;
      return { ...prev, providers: { ...prev.providers, [pt]: { ...prev.providers[pt], ...patch } } };
    });
  };

  const setRole = (role: string, patch: Partial<RoleModelAssignment>) => {
    setSettings((prev) => {
      if (!prev) return prev;
      return {
        ...prev,
        role_assignments: { ...prev.role_assignments, [role]: { ...prev.role_assignments[role], ...patch } },
      };
    });
  };

  const moveFallbackHop = (role: string, index: number, delta: -1 | 1) => {
    const assign = settings?.role_assignments[role];
    if (!assign?.fallback) return;
    const targetIdx = index + delta;
    if (targetIdx < 0 || targetIdx >= assign.fallback.length) return;
    const copy = [...assign.fallback];
    const [item] = copy.splice(index, 1);
    copy.splice(targetIdx, 0, item);
    setRole(role, { fallback: copy });
  };

  const removeFallbackHop = (role: string, index: number) => {
    const assign = settings?.role_assignments[role];
    if (!assign?.fallback) return;
    const copy = assign.fallback.filter((_, idx) => idx !== index);
    setRole(role, { fallback: copy.length > 0 ? copy : undefined });
  };

  const addFallbackHop = (role: string) => {
    if (!settings) return;
    const assign = settings.role_assignments[role];
    const existing = assign?.fallback ?? [];
    const fallbackProv =
      Object.entries(settings.providers).find(([pt, pc]) => pc.enabled && pt !== assign?.provider)?.[0] ||
      settings.active_provider ||
      'omlx';
    const fallbackModel =
      settings.providers[fallbackProv]?.default_model || settings.active_model || '';
    setRole(role, {
      fallback: [...existing, { provider: fallbackProv, model: fallbackModel }],
    });
  };

  const fillUnassignedRoles = () => {
    if (!settings) return;
    const targetModel = settings.active_model || settings.providers[settings.active_provider]?.default_model || '';
    if (!targetModel) {
      setProfileStatus('Cannot fill unassigned roles: Active model is empty.');
      return;
    }
    let count = 0;
    const nextRoles: Record<string, RoleModelAssignment> = { ...settings.role_assignments };
    for (const [role, assign] of Object.entries(nextRoles)) {
      if (!assign.model) {
        nextRoles[role] = { ...assign, provider: settings.active_provider, model: targetModel };
        count += 1;
      }
    }
    setSettings({ ...settings, role_assignments: nextRoles });
    setProfileStatus(
      count > 0
        ? `Filled ${count} unassigned role(s) with ${settings.active_provider}:${targetModel}. Click Save Settings to persist.`
        : 'All roles already have explicit model assignments.',
    );
  };

  const applyRoutingProfile = (mode: 'sovereign' | 'hybrid' | 'frontier') => {
    if (!settings) return;
    const enabledLocals = ['omlx', 'ollama', 'lmstudio', 'strata', 'custom'].filter(
      (pt) => settings.providers[pt]?.enabled && settings.providers[pt]?.is_local,
    );
    const localProv = enabledLocals[0] || 'omlx';
    const localModel =
      settings.providers[localProv]?.default_model ||
      omlxModels.find((m) => m.provider === localProv)?.id ||
      (settings.providers[settings.active_provider]?.is_local ? settings.active_model : '') ||
      '';

    const cloudCandidates = ['anthropic', 'openai', 'openrouter', 'google', 'nvidia', 'xai', 'mistral', 'groq', 'opencode'].filter(
      (pt) => settings.providers[pt]?.enabled && !settings.providers[pt]?.is_local && settings.providers[pt]?.has_key !== false,
    );
    const cloudProv = cloudCandidates[0] || '';
    const cloudModel = cloudProv
      ? settings.providers[cloudProv]?.default_model || omlxModels.find((m) => m.provider === cloudProv)?.id || ''
      : '';

    const nextRoles: Record<string, RoleModelAssignment> = { ...settings.role_assignments };

    if (mode === 'sovereign') {
      if (!localModel) {
        setProfileStatus(`Staged Sovereign Local profile requires a model id on ${localProv}.`);
        return;
      }
      for (const [role, assign] of Object.entries(nextRoles)) {
        nextRoles[role] = {
          ...assign,
          provider: localProv,
          model: localModel,
        };
      }
      setSettings({
        ...settings,
        air_gapped: true,
        active_provider: localProv,
        active_model: localModel,
        role_assignments: nextRoles,
      });
      setProfileStatus(`Applied Sovereign Local profile (${localProv}:${localModel}, Air-Gap ON). Save Settings to persist.`);
      return;
    }

    if (!cloudProv || !cloudModel) {
      setProfileStatus('Hybrid / High-Rigor profile requires at least one enabled cloud provider with an API key and default model.');
      return;
    }

    if (mode === 'hybrid') {
      for (const [role, assign] of Object.entries(nextRoles)) {
        const useLocal = (role === 'epistemic-scribe' || role === 'critic') && Boolean(localModel);
        const primaryProv = useLocal ? localProv : cloudProv;
        const primaryModel = useLocal ? localModel : cloudModel;
        const fallback =
          !useLocal && localModel
            ? [{ provider: localProv, model: localModel }]
            : assign.fallback;
        nextRoles[role] = {
          ...assign,
          provider: primaryProv,
          model: primaryModel,
          fallback,
        };
      }
      setSettings({
        ...settings,
        active_provider: cloudProv,
        active_model: cloudModel,
        role_assignments: nextRoles,
      });
      setProfileStatus(`Applied Cost-Aware Hybrid profile (frontier ${cloudProv}, local scribe/critic ${localProv || 'none'}). Save Settings to persist.`);
      return;
    }

    // High-Rigor Frontier
    for (const [role, assign] of Object.entries(nextRoles)) {
      const highRigor = role === 'ansatz-scout' || role === 'disconfirmation-officer' || role === 'device-auditor' || role === 'supervisor';
      const deterministic = role === 'device-auditor' || role === 'critic';
      nextRoles[role] = {
        ...assign,
        provider: cloudProv,
        model: cloudModel,
        reasoning_effort: highRigor ? 'high' : assign.reasoning_effort,
        temperature: deterministic ? 0.2 : assign.temperature,
      };
    }
    setSettings({
      ...settings,
      active_provider: cloudProv,
      active_model: cloudModel,
      role_assignments: nextRoles,
    });
    setProfileStatus(`Applied High-Rigor Frontier profile (${cloudProv}:${cloudModel}). Save Settings to persist.`);
  };

  const modelOptions = (current: string): string[] => {
    const opts = [...omlxModels.map((m) => m.id)];
    if (settings) {
      for (const pc of Object.values(settings.providers)) {
        if (pc.enabled && pc.default_model && !opts.includes(pc.default_model)) opts.push(pc.default_model);
      }
    }
    if (current && !opts.includes(current)) opts.unshift(current);
    return opts;
  };

  const handleRunTest = async () => {
    setTesting(true);
    setTestResult(null);
    try {
      const data = await testLLM(testPrompt, benchRole || 'copilot', {
        provider: benchProvider || undefined,
        model: benchModel.trim() || undefined,
      });
      if (data) {
        setTestResult(data as unknown as TestResult);
      } else {
        setTestResult({ success: false, error: 'No response from intelligence orchestrator.' });
      }
    } catch (err) {
      setTestResult({ success: false, error: String(err) });
    } finally {
      setTesting(false);
    }
  };

  const monoModelWarning = useMemo(() => {
    if (!settings) return null;
    const scout = settings.role_assignments['ansatz-scout'];
    const officer = settings.role_assignments['disconfirmation-officer'];
    const scoutProv = scout?.provider || settings.active_provider;
    const scoutModel = scout?.model || settings.active_model;
    const offProv = officer?.provider || settings.active_provider;
    const offModel = officer?.model || settings.active_model;
    if (scoutProv && scoutModel && scoutProv === offProv && scoutModel === offModel) {
      return `Mono-model tribunal advisory: Ansatz Scout and Disconfirmation Officer share ${scoutProv}:${scoutModel}. Consider assigning distinct models or providers to reduce correlated blind spots.`;
    }
    return null;
  }, [settings]);

  if (!settings) {
    return (
      <div className="p-12 text-center space-y-3">
        {loadError ? (
          <>
            <div className="text-danger-ink text-label">Settings load failed — {loadError} Nothing loaded.</div>
            <button
              onClick={() => { setLoadError(null); loadAll(); }}
              className="px-4 py-1.5 rounded-row bg-fill hover:bg-fill-hover text-text border border-border text-label font-semibold"
            >
              Retry load
            </button>
          </>
        ) : (
          <div className="space-y-3">
            <div className="text-muted text-label flex items-center justify-center space-x-2">
              <RefreshCw className="w-4 h-4 animate-spin text-accent" />
              <span>Loading Sovereign Intelligence Configuration...</span>
            </div>
            <div data-testid="llm-settings-skeleton" className="space-y-2 max-w-xl mx-auto" aria-hidden="true">
              <div className="h-4 w-1/2 mx-auto rounded-chip bg-fill animate-pulse" />
              <div className="h-24 rounded-card bg-card border border-border animate-pulse" />
              <div className="h-24 rounded-card bg-card border border-border animate-pulse" />
            </div>
          </div>
        )}
      </div>
    );
  }

  const effectiveBenchTarget = benchModel.trim() || settings.active_model || '(role default)';

  return (
    <div className="relative rounded-sheet overflow-hidden bg-page border border-border shadow-xl p-7 space-y-6">
      {!writable && (
        <div role="status" className="rounded-row border border-warning-edge bg-warning-wash px-3 py-2 text-label text-warning-ink">
          LLM settings are read-only in this session. Reads and model browsing stay public; writes require operator authority (an operator bearer entered above, or default lab admin in single-lab local mode). Save and acknowledgement are disabled.
        </div>
      )}
      {peerEditing && (
        <div role="status" data-testid="llm-peer-editing" className="rounded-row border border-warning-edge bg-warning-wash px-3 py-2 text-label text-warning-ink">
          Another tab is editing LLM settings. Saves are revision-checked — a stale tab is refused with 409 and nothing from its save is written.
        </div>
      )}
      <div className="rounded-row border border-border bg-surface px-3 py-2.5 space-y-2" data-testid="operator-bearer-control">
        <div className="flex items-center gap-1.5 text-label font-semibold text-text">
          <ShieldAlert className="h-4 w-4 text-warning-ink" aria-hidden="true" />
          Operator bearer (memory only)
        </div>
        <p className="text-caption text-muted">
          Optional: supply an operator bearer to authorize global LLM settings writes from this lab session.
          It is kept only in memory for this tab — never in localStorage or sessionStorage — and is cleared on reload,
          when you navigate away from Settings, or with Clear. Requests in this view carry it as an explicit
          Authorization bearer; cookies and CSRF protections are unchanged.
        </p>
        {operatorBearerActive ? (
          <div role="status" className="flex flex-wrap items-center justify-between gap-2 rounded-inset border border-success-edge bg-success-wash px-2.5 py-1.5 text-caption text-success-ink">
            <span>Operator bearer active in memory for this Settings view. Writes use explicit bearer precedence over the lab cookie.</span>
            <Button size="compact" variant="secondary" onClick={() => void clearOperatorBearer()}>Clear operator bearer</Button>
          </div>
        ) : (
          <div className="flex flex-wrap items-end gap-2">
            <Field
              label="Operator bearer"
              type="password"
              autoComplete="off"
              spellCheck={false}
              value={operatorBearerInput}
              onChange={(event) => setOperatorBearerInput(event.target.value)}
              placeholder="KUBONA_API_TOKEN or operator-scoped kbt_ token"
              hint="Kept in React state until applied; never persisted or echoed."
              className="flex-1 min-w-[16rem]"
            />
            <Button
              size="compact"
              variant="secondary"
              pending={operatorAuthPending}
              disabled={!operatorBearerInput.trim() || operatorAuthPending}
              onClick={() => void applyOperatorBearer()}
            >
              Use operator bearer
            </Button>
          </div>
        )}
        {operatorAuthError && (
          <p role="alert" data-testid="operator-bearer-error" className="text-caption text-danger-ink">
            {operatorAuthError}
          </p>
        )}
      </div>
      {/* Header & Primary Controls */}
      <div className="flex flex-wrap items-center justify-between gap-4 border-b border-border pb-5">
        <div className="flex items-center space-x-3.5">
          <div className="w-10 h-10 rounded-card bg-info-wash border border-info-edge flex items-center justify-center">
            <Sliders className="w-5 h-5 text-info-ink" />
          </div>
          <div>
            <h2 className="text-body-large font-semibold text-text tracking-tight flex items-center space-x-2">
              <span>Sovereign Intelligence Configuration</span>
              <span className="w-2 h-2 rounded-capsule bg-success" />
            </h2>
            <p className="text-label text-muted mt-0.5">
              Local Apple Silicon Neural Engine (oMLX, Ollama), cloud models, ordered role failover, and air-gap controls
            </p>
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-2 sm:gap-3">
          {dirty && (
            <span className="px-2.5 py-1 rounded-capsule text-[12px] font-mono bg-warning-wash text-warning-ink border border-warning-edge">
              Unsaved changes
            </span>
          )}
          {loadError && (
            <button
              onClick={() => { setLoadError(null); loadAll(); }}
              className="px-3 py-1.5 rounded-row bg-tile hover:bg-fill-hover border border-border text-label-secondary text-label font-semibold"
              title={loadError}
            >
              Retry load
            </button>
          )}
          <AirGapToggleButton
            value={settings.air_gapped}
            offLabel="Air-Gap: OFF (Cloud Egress Allowed)"
            onToggle={() =>
              setSettings({
                ...settings,
                air_gapped: !settings.air_gapped,
              })
            }
          />

          <button
            onClick={() =>
              setSettings({
                ...settings,
                disable_dsml_fallback: !settings.disable_dsml_fallback,
              })
            }
            aria-label={`DSML fallback: ${settings.disable_dsml_fallback ? 'KILLED' : 'ON'} — toggle tool-invocation fallback`}
            title="When on, model text is never parsed as tool calls. Save to apply."
            className={`px-3.5 py-1.5 rounded-row text-label font-semibold flex items-center space-x-2 border transition-[color,background-color,border-color,box-shadow,opacity,transform,filter] shadow-sm active:scale-95 ${
              settings.disable_dsml_fallback
                ? 'bg-warning-wash border-warning-edge text-warning-ink'
                : 'bg-tile hover:bg-fill-hover border-border text-label-secondary'
            }`}
          >
            <ShieldAlert className="w-3.5 h-3.5 text-warning-ink" />
            <span>DSML fallback: {settings.disable_dsml_fallback ? 'KILLED' : 'ON'}</span>
          </button>

          <button
            onClick={() => void handleSave()}
            disabled={saving || !writable}
            className="px-4 py-1.5 bg-accent hover:bg-lit text-on-accent text-label font-semibold rounded-row flex items-center space-x-2 shadow-sm active:scale-95 disabled:opacity-50 transition-[color,background-color,border-color,box-shadow,opacity,transform,filter]"
          >
            {saving ? <RefreshCw className="w-3.5 h-3.5 animate-spin" /> : <Database className="w-3.5 h-3.5" />}
            <span>Save Settings</span>
          </button>
        </div>
      </div>

      {saveStatus && (
        <div role={saveSectionError ? 'alert' : undefined} data-testid="llm-save-status" className="p-3 bg-tile border border-border text-label font-medium rounded-row text-label-secondary">
          {saveStatus}
        </div>
      )}
      {pendingEvalAck && (
        <button
          type="button"
          onClick={() => void handleSave(true)}
          disabled={saving}
          data-testid="llm-eval-ack"
          className="px-3 py-1.5 rounded-row border border-warning-edge bg-warning-wash text-warning-ink text-label font-semibold hover:bg-warning-edge/20 disabled:opacity-50"
        >
          Acknowledge unevaluated copilot model and save
        </button>
      )}
      {writeSettlementLabel(settlement.write) && (
        <p role="status" className="text-[12px] font-mono text-muted">{writeSettlementLabel(settlement.write)}</p>
      )}

      {/* Server-Sealed Spend Telemetry */}
      <BudgetSummaryStrip autoFetch />

      {/* Bounded decision-eval bootstrap: explicit operator confirmation only. */}
      <div className="p-4 rounded-card bg-surface border border-border space-y-3" data-testid="llm-eval-bootstrap-panel">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <h3 className="text-label font-semibold text-label-secondary uppercase tracking-wider font-mono">Bounded decision evaluation</h3>
            <p className="text-caption text-muted">
              Runs the pinned scored fixtures for an explicit role/provider/model. Requires confirmation and operator authority; resumed from a saved checkpoint if interrupted; spend is recorded through ledger events.
            </p>
          </div>
        </div>
        <div className="grid grid-cols-2 gap-2 lg:grid-cols-5">
          <Field label="Eval role" value={evalRole} onChange={(e) => setEvalRole(e.target.value)} />
          <Select
            label="Eval provider"
            value={effectiveEvalProvider}
            onChange={(e) => { setEvalProvider(e.target.value); setEvalModel(''); }}
            options={Object.entries(settings.providers).map(([pt, pc]) => ({
              value: pt, label: `${pt}${pc.enabled ? '' : ' (off)'}`,
            }))}
          />
          <Field label="Eval model" value={effectiveEvalModel} onChange={(e) => setEvalModel(e.target.value)} />
          <Field label="Eval max tokens" value={evalMaxTokens} onChange={(e) => setEvalMaxTokens(e.target.value)} />
          <Field label="Eval timeout (s)" value={evalTimeoutSec} onChange={(e) => setEvalTimeoutSec(e.target.value)} />
          <Field label="Eval budget (USD)" value={evalBudgetUsd} onChange={(e) => setEvalBudgetUsd(e.target.value)} />
          <Select
            label="Reasoning effort"
            value={evalReasoningEffort}
            onChange={(e) => setEvalReasoningEffort(e.target.value)}
            options={[
              { value: '', label: 'default' },
              { value: 'none', label: 'none' },
              { value: 'low', label: 'low' },
              { value: 'medium', label: 'medium' },
              { value: 'high', label: 'high' },
            ]}
          />
          <Checkbox
            label="Structured JSON output"
            checked={evalStructuredOutput}
            onChange={(e) => setEvalStructuredOutput(e.target.checked)}
          />
        </div>
        <Checkbox
          label="I confirm this bounded evaluation may call the selected LLM provider and incur metered API spend up to the budget above."
          aria-label="Confirm bounded decision evaluation"
          checked={evalConfirm}
          onChange={(e) => setEvalConfirm(e.target.checked)}
        />
        <div className="flex flex-wrap gap-2">
          <Button
            size="compact"
            variant="secondary"
            pending={evalBootstrapBusy}
            disabled={!writable || !evalConfirm || evalBootstrapBusy}
            onClick={() => void handleEvalBootstrapStart()}
          >
            Start bounded eval
          </Button>
          {evalRun && (evalRun.status === 'running' || evalRun.status === 'cancelling') && (
            <Button size="compact" variant="secondary" disabled={evalBootstrapBusy} onClick={() => void handleEvalBootstrapCancel()}>
              Cancel eval
            </Button>
          )}
        </div>
        {!writable && <p className="text-caption text-muted">Operator authority is required to start or control an evaluation.</p>}
        {evalBootstrapError && <p role="alert" data-testid="llm-eval-bootstrap-error" className="text-caption text-danger-ink">{evalBootstrapError}</p>}
        {evalRun && (
          <div role="status" data-testid="llm-eval-bootstrap-status" className="rounded-row border border-info-edge bg-info-wash px-2.5 py-1.5 text-caption text-info-ink space-y-1">
            <div>status {evalRun.status} · completed {evalRun.completed}/{evalRun.total} · calls {evalRun.calls} · spent ${formatDecimal(evalRun.spent_usd || 0, 6)}</div>
            {evalRun.current_fixture && <div>current fixture {evalRun.current_fixture}</div>}
            {evalRun.error && <div className="text-danger-ink">{evalRun.error}</div>}
            {evalRun.report && <div>Brier {formatDecimal(evalRun.report.brier, 4)} · ECE {formatDecimal(evalRun.report.ece, 4)} · fixtures {String(evalRun.report.fixtures_sha256).slice(0, 12)}</div>}
            {evalRun.resumable && <div>Checkpoint retained — rerun with the same role/provider/model to resume.</div>}
          </div>
        )}
      </div>

      {/* Unified capability-to-provider/adapter dependency readiness graph. */}
      <div className="p-4 rounded-card bg-surface border border-border space-y-2" data-testid="dependency-readiness-panel">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <h3 className="text-label font-semibold text-label-secondary uppercase tracking-wider font-mono">Dependency readiness</h3>
            <p className="text-caption text-muted">Read-only server-local graph linking capabilities to providers/adapters and required dependencies; never probes external networks or exposes secrets.</p>
          </div>
          <Button size="compact" variant="secondary" pending={dependencyBusy} onClick={() => void handleCheckDependencies()}>
            Check dependency readiness
          </Button>
        </div>
        {dependencyError && <p role="alert" data-testid="dependency-readiness-error" className="text-caption text-danger-ink">{dependencyError}</p>}
        {dependencyGraph && (
          <div data-testid="dependency-readiness-graph" className="space-y-2 text-caption">
            <div className="text-muted">schema {dependencyGraph.schema} · generated {dependencyGraph.generated_at}</div>
            <ul className="space-y-1">
              {dependencyGraph.capabilities.map((cap) => (
                <li key={cap.id} className={`rounded-row border px-2 py-1 ${cap.available ? 'border-success-edge bg-success-wash text-success-ink' : 'border-warning-edge bg-warning-wash text-warning-ink'}`}>
                  <span className="font-semibold">{cap.available ? 'available' : 'unavailable'} · {cap.label}</span>
                  {!cap.available && cap.missing.length > 0 && <span> · missing {cap.missing.join(', ')}</span>}
                  {!cap.available && cap.remediation.length > 0 && <span> — {cap.remediation.join('; ')}</span>}
                </li>
              ))}
            </ul>
            <details>
              <summary className="cursor-pointer">Dependency nodes ({dependencyGraph.nodes.length})</summary>
              <ul className="mt-1 space-y-0.5">
                {dependencyGraph.nodes.map((node) => (
                  <li key={node.id}>
                    <span className="font-mono">{node.id}</span> · {node.status} · {node.detail}
                    {node.remediation ? ` — remediation: ${node.remediation}` : ''}
                  </li>
                ))}
              </ul>
            </details>
          </div>
        )}
      </div>

      {/* Local Runtime Discovery Strip */}
      <div className="p-4 rounded-card bg-surface border border-border space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center space-x-2">
            <Radar className="w-4 h-4 text-info-ink" />
            <h3 className="text-label font-semibold text-label-secondary uppercase tracking-wider font-mono">
              Detected Local Servers
            </h3>
            {discoveredPorts.length > 0 && (
              <span className="text-caption font-mono text-muted">
                (ports {discoveredPorts.join(', ')})
              </span>
            )}
          </div>
          <button
            type="button"
            disabled={discovering}
            onClick={() => void handleDiscoverLocal()}
            className="inline-flex items-center gap-1.5 rounded-row border border-info-edge bg-info-wash px-3 py-1 text-[12px] font-mono text-info-ink hover:opacity-90 disabled:opacity-50"
          >
            <RefreshCw className={`w-3 h-3 ${discovering ? 'animate-spin' : ''}`} />
            <span>{discovering ? 'Scanning local ports…' : 'Scan local servers'}</span>
          </button>
        </div>

        {discoverError && (
          <div className="p-2 rounded-row bg-danger-wash border border-danger-edge text-danger-ink text-label">
            Discovery error: {discoverError}
          </div>
        )}

        {discoveredServers !== null && discoveredServers.length === 0 && !discoverError && (
          <div className="space-y-1 text-label font-mono text-muted">
            <p>No local servers answered on ports {discoveredPorts.join(', ')}.</p>
            {discoveredProbes.filter((probe) => probe.reason).length > 0 && (
              <ul data-testid="discovered-probe-diagnostics" className="space-y-0.5 text-caption text-danger-ink">
                {discoveredProbes.filter((probe) => probe.reason).slice(0, 4).map((probe) => (
                  <li key={`${probe.host}:${probe.port}:${probe.source}`}>
                    {probe.host}:{probe.port} — {probe.reason}
                  </li>
                ))}
              </ul>
            )}
          </div>
        )}

        {discoveredServers && discoveredServers.length > 0 && (
          <div className="grid grid-cols-1 md:grid-cols-2 gap-3">
            {discoveredServers.map((srv) => (
              <div
                key={`${srv.provider}-${srv.base_url}`}
                data-testid={`discovered-server-${srv.provider}`}
                className="p-3 rounded-row bg-tile border border-border space-y-2"
              >
                <div className="flex items-center justify-between gap-2">
                  <div className="min-w-0">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="h-2 w-2 rounded-capsule bg-success" />
                      <span className="font-mono text-label font-semibold text-text">{srv.name || srv.provider}</span>
                      <span className="font-mono text-caption text-muted">:{srv.port} · {srv.wire}</span>
                      {srv.context_window ? (
                        <span className="font-mono text-caption text-info-ink">
                          {Math.round(srv.context_window / 1000)}K ctx
                        </span>
                      ) : null}
                    </div>
                    <div className="font-mono text-caption text-label-secondary truncate">{srv.base_url}</div>
                  </div>
                  <button
                    type="button"
                    onClick={() => handleAttachDiscovered(srv)}
                    className="shrink-0 rounded-control-compact border border-accent-edge bg-accent-soft px-2.5 py-1 font-mono text-caption text-accent-ink hover:bg-accent hover:text-on-accent"
                  >
                    Attach
                  </button>
                </div>
                {srv.models.length > 0 && (
                  <div className="flex flex-wrap gap-1">
                    {srv.models.slice(0, 4).map((modelId) => (
                      <span
                        key={modelId}
                        className="rounded-chip border border-border bg-surface px-1.5 py-0.5 font-mono text-caption text-label-secondary"
                      >
                        {modelId}
                      </span>
                    ))}
                  </div>
                )}
                {srv.context_warning && (
                  <div
                    role="status"
                    className="flex items-start gap-1.5 rounded-control-compact border border-warning-edge bg-warning-wash px-2 py-1.5 text-caption text-warning-ink"
                  >
                    <AlertTriangle className="h-3.5 w-3.5 shrink-0 mt-0.5" />
                    <span>{srv.context_warning}</span>
                  </div>
                )}
              </div>
            ))}
          </div>
        )}
      </div>

      {/* Main Grid: Providers vs Routing */}
      <div className="grid grid-cols-1 lg:grid-cols-2 gap-6">
        {/* Left Column: Providers */}
        <div className="space-y-4">
          <div className="flex items-center justify-between">
            <h3 className="text-label font-semibold text-label-secondary uppercase tracking-wider font-mono flex items-center space-x-2">
              <Cpu className="w-4 h-4 text-info-ink" />
              <span>Providers</span>
            </h3>
            <button
              onClick={loadModels}
              className="text-[12px] text-muted hover:text-info-ink flex items-center space-x-1 transition-colors"
            >
              <RefreshCw className="w-3 h-3" />
              <span>Refresh Models</span>
            </button>
          </div>

          {(() => {
            const entries = Object.entries(settings.providers);
            const isPrimary = ([pt, pc]: [string, ProviderConfig]) =>
              entries.length <= 4 ||
              pc.is_local ||
              pc.enabled ||
              pc.has_key === true ||
              pt === settings.active_provider ||
              Boolean(verifyResults[pt] || verifyErrors[pt] || modelErrors[pt] || saveSectionError?.provider === pt);
            const primaryEntries = entries.filter(isPrimary);
            const secondaryEntries = entries.filter((e) => !isPrimary(e));

            const renderProviderCard = ([pt, pc]: [string, ProviderConfig]) => {
            const standing = providerStandingBadge(pc);
            const vres = verifyResults[pt];
            const verr = verifyErrors[pt];
            const defaultURL = DEFAULT_PROVIDER_URLS[pt];
            const urlChangedFromDefault = Boolean(defaultURL && pc.base_url !== defaultURL);

            return (
              <div key={pt} className="p-5 rounded-card bg-surface border border-border space-y-3.5">
                <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border pb-3">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className={`w-2 h-2 rounded-capsule ${pc.enabled ? 'bg-success' : 'bg-faint'}`} />
                    <span className="font-semibold text-label text-text">{pc.name}</span>
                    {pc.is_local ? (
                      <span className="text-[12px] font-mono text-success-ink bg-success-wash px-1.5 py-0.5 rounded-capsule border border-success-edge">LOCAL</span>
                    ) : (
                      <span className="text-[12px] font-mono text-accent-ink bg-soft-indigo-wash px-1.5 py-0.5 rounded-capsule border border-soft-indigo-edge">CLOUD</span>
                    )}
                    {standing && (
                      <span className={`text-caption font-mono px-1.5 py-0.5 rounded-capsule border ${standing.toneClass}`}>
                        {standing.label}
                      </span>
                    )}
                  </div>
                  <div className="flex items-center gap-2">
                    <button
                      type="button"
                      disabled={verifyingFor === pt}
                      title={!hasOperatorBearer() ? 'Requires operator bearer token in multi-lab mode (global control-plane probe).' : undefined}
                      aria-label={`${verifyingFor === pt ? 'Checking…' : pc.is_local ? 'Test Server' : 'Test Key'} — verify ${pc.name}`}
                      onClick={() => void handleVerifyProvider(pt)}
                      className="text-caption font-mono px-2 py-0.5 rounded-capsule border border-info-edge bg-info-wash text-info-ink hover:opacity-90 disabled:opacity-50"
                    >
                      {verifyingFor === pt ? 'Checking…' : pc.is_local ? 'Test Server' : 'Test Key'}
                    </button>
                    <button
                      onClick={() => setProvider(pt, { enabled: !pc.enabled })}
                      aria-label={`${pc.enabled ? (pt === 'omlx' ? 'ACTIVE :8787' : 'ENABLED') : 'OFF'} — toggle ${pc.name}`}
                      className={`text-[12px] font-mono px-2 py-0.5 rounded-capsule border transition-[color,background-color,border-color,box-shadow,opacity,transform,filter] ${
                        pc.enabled
                          ? 'text-success-ink bg-success-wash border-success-edge'
                          : 'text-muted bg-tile border-border hover:text-label-secondary'
                      }`}
                    >
                      {pc.enabled ? (pt === 'omlx' ? 'ACTIVE :8787' : 'ENABLED') : 'OFF'}
                    </button>
                  </div>
                </div>

                <div className="space-y-2.5 text-label">
                  <div className="flex justify-between items-center gap-2 text-muted font-mono text-[12px]">
                    <span className="shrink-0">Base URL:</span>
                    <div className="flex flex-1 min-w-0 items-center gap-1.5">
                      <Field
                        label={`${pc.name} base URL`}
                        hideLabel
                        value={pc.base_url || ''}
                        onChange={(e) => setProvider(pt, { base_url: e.target.value })}
                        placeholder={defaultURL || 'https://...'}
                        className="flex-1 min-w-0"
                      />
                      {urlChangedFromDefault && (
                        <button
                          type="button"
                          onClick={() => setProvider(pt, { base_url: defaultURL })}
                          className="shrink-0 text-caption font-mono text-muted hover:text-text underline"
                        >
                          Reset
                        </button>
                      )}
                    </div>
                  </div>

                  <div className="flex justify-between items-center gap-2 text-muted font-mono text-[12px]">
                    <label htmlFor={`llm-wire-${pt}`} className="shrink-0">Wire:</label>
                    <select
                      id={`llm-wire-${pt}`}
                      aria-label={`${pc.name} wire protocol`}
                      value={pc.wire || ''}
                      onChange={(e) => setProvider(pt, { wire: e.target.value })}
                      className="flex-1 min-w-0 bg-field border border-border rounded-control-compact px-2 py-1 text-[12px] text-text font-mono focus:border-info-edge focus:outline-none"
                    >
                      {WIRE_OPTIONS.map((w) => (
                        <option key={w.value} value={w.value}>
                          {w.label}
                        </option>
                      ))}
                    </select>
                  </div>

                  <div className="flex justify-between items-center gap-2 text-muted font-mono text-[12px]">
                    <label htmlFor={`llm-default-model-${pt}`} className="shrink-0" title="Empty clears the default — calls then fail naming the variable to set">Default model:</label>
                    <input
                      id={`llm-default-model-${pt}`}
                      value={pc.default_model || ''}
                      onChange={(e) => setProvider(pt, { default_model: e.target.value.trim() })}
                      placeholder="(unset — configure per .env or here)"
                      aria-label={`${pc.name} default model`}
                      className="flex-1 min-w-0 bg-field border border-border rounded-control-compact px-2 py-1 text-[12px] text-text font-mono focus:border-info-edge focus:outline-none"
                    />
                  </div>
                  {(() => {
                    const liveModels = omlxModels.filter((m) => m.provider === pt);
                    if (!pc.default_model || liveModels.length === 0 || modelErrors[pt]) return null;
                    if (liveModels.some((m) => m.id === pc.default_model)) return null;
                    return (
                      <p role="status" className="text-caption text-warning-ink">
                        “{pc.default_model}” is not in this provider’s live model catalogue. Check the exact id from GET /v1/models.
                      </p>
                    );
                  })()}
                  <div className="flex justify-between items-center text-muted font-mono text-[12px]">
                    <span>Last success:</span>
                    <span className="text-label-secondary" title="Process-lifetime signal: last completed call via this provider. Unknown until the next success after a restart.">
                      {pc.last_success_at ? new Date(pc.last_success_at).toLocaleString() : 'never here'}
                    </span>
                  </div>
                  {!pc.is_local && (() => {
                    const keyPresent = typeof pc.has_key === 'boolean' ? pc.has_key : undefined;
                    const src = pc.secret_source;
                    return (
                      <div className="space-y-1.5">
                        <div className="flex items-center justify-between gap-2">
                          <label htmlFor={`llm-api-key-${pt}`} className="block text-muted text-[12px]">
                            API key{' '}
                            {keyPresent === true ? (
                              src === 'plaintext_db' ? (
                                <span className="text-warning-ink font-mono">(unsealed DB ●●●)</span>
                              ) : src === 'env' ? (
                                <span className="text-success-ink font-mono">(env ●●●)</span>
                              ) : (
                                <span className="text-success-ink font-mono">(sealed ●●●)</span>
                              )
                            ) : keyPresent === false ? (
                              <span className="text-warning-ink font-mono">(not set)</span>
                            ) : (
                              <span className="text-muted font-mono">(status unknown)</span>
                            )}
                          </label>
                          {keyPresent === true && src !== 'env' && (
                            <button
                              type="button"
                              disabled={clearingKeyFor === pt}
                              onClick={() => void handleClearKey(pt)}
                              className="text-caption font-mono text-danger-ink hover:underline disabled:opacity-50"
                            >
                              {clearingKeyFor === pt ? 'Removing…' : 'Remove key'}
                            </button>
                          )}
                        </div>
                        <span className="block text-caption text-muted">
                          {src === 'plaintext_db'
                            ? 'Warning: stored unsealed in SQLite — set KUBONA_SECRET_KEY on daemon to encrypt at rest.'
                            : src === 'env'
                              ? 'Managed via daemon environment variable; type below only to override in local ledger.'
                              : 'Prefer daemon env or KUBONA_SECRET_KEY sealed vault in production; empty input keeps stored key.'}
                        </span>
                        <input
                          id={`llm-api-key-${pt}`}
                          type="password"
                          value={keyEdits[pt] ?? ''}
                          placeholder={keyPresent ? 'Stored — type to rotate' : 'Paste key…'}
                          onChange={(e) => setKeyEdits((prev) => ({ ...prev, [pt]: e.target.value }))}
                          className="w-full bg-field border border-border rounded-row p-2.5 text-label text-text font-mono focus:border-accent-edge focus:outline-none"
                        />
                      </div>
                    );
                  })()}

                  {vres && (
                    <div
                      data-testid={`llm-verify-result-${pt}`}
                      role="status"
                      className={`p-2 rounded-control-compact border text-[12px] font-mono ${
                        vres.ok
                          ? 'bg-success-wash border-success-edge text-success-ink'
                          : 'bg-danger-wash border-danger-edge text-danger-ink'
                      }`}
                    >
                      {vres.ok
                        ? `Verified (${vres.wire}, ${vres.latency_ms ?? 0} ms, ${vres.models?.length ?? 0} models)`
                        : `Verification failed [${vres.fault || 'error'}]: ${vres.error || 'refused'}`}
                    </div>
                  )}
                  {verr && (
                    <div role="alert" className="p-2 rounded-control-compact bg-danger-wash border border-danger-edge text-danger-ink text-[12px]">
                      Verify request error ({pt}): {verr}
                    </div>
                  )}
                  {modelErrors[pt] && (
                    <div role="status" data-testid={`llm-model-error-${pt}`} className="p-2 rounded-control-compact bg-warning-wash border border-warning-edge text-warning-ink text-[12px]">
                      Model discovery failed ({pt}): {modelErrors[pt]}
                    </div>
                  )}
                  {saveSectionError?.provider === pt && (
                    <div role="alert" data-testid={`llm-save-error-${pt}`} className="p-2 rounded-control-compact bg-danger-wash border border-danger-edge text-danger-ink text-[12px]">
                      Save refused (provider {pc.name}): {saveSectionError.message} — nothing changed.
                    </div>
                  )}
                </div>
              </div>
            );
          };

            return (
              <>
                {primaryEntries.map(renderProviderCard)}
                {secondaryEntries.length > 0 && (
                  <details
                    data-testid="unconfigured-cloud-providers"
                    className="rounded-card border border-border bg-surface/60 p-3 space-y-3"
                  >
                    <summary className="cursor-pointer text-label font-semibold text-label-secondary">
                      Additional cloud providers ({secondaryEntries.length} unconfigured)
                    </summary>
                    <div className="space-y-4 pt-2">
                      {secondaryEntries.map(renderProviderCard)}
                    </div>
                  </details>
                )}
              </>
            );
          })()}

          <div className="p-5 rounded-card bg-surface border border-border space-y-3.5">
            <div className="text-label font-semibold text-text">Generation defaults</div>
            <div className="grid grid-cols-2 gap-3">
              <div>
                <label htmlFor="llm-temperature" className="block text-muted text-[12px] mb-1">Temperature:</label>
                <input
                  id="llm-temperature"
                  type="number"
                  step="0.05"
                  min="0"
                  max="1"
                  value={settings.temperature}
                  onChange={(e) => {
                    const v = parseFloat(e.target.value);
                    if (!Number.isFinite(v)) {
                      setTokenError('Temperature must be a finite number — change rejected.');
                      return;
                    }
                    setTokenError(null);
                    setSettings({ ...settings, temperature: v });
                  }}
                  className="w-full bg-field border border-border rounded-row p-2 text-label text-text font-mono focus:border-info-edge focus:outline-none"
                />
              </div>
              <div>
                <label htmlFor="llm-max-tokens" className="block text-muted text-[12px] mb-1">Max tokens (0 = uncapped):</label>
                <input
                  id="llm-max-tokens"
                  type="number"
                  step="128"
                  min="0"
                  value={settings.max_tokens}
                  onChange={(e) => {
                    const raw = e.target.value.trim();
                    if (raw === '') {
                      setTokenError('Token cap empty — enter 0 for uncapped or a finite token count.');
                      return;
                    }
                    const v = parseInt(raw, 10);
                    if (!Number.isFinite(v)) {
                      setTokenError(`Token cap rejected: "${raw}" is not a number — nothing changed.`);
                      return;
                    }
                    setTokenError(null);
                    setSettings({ ...settings, max_tokens: Math.max(0, v) });
                  }}
                  className="w-full bg-field border border-border rounded-row p-2 text-label text-text font-mono focus:border-info-edge focus:outline-none"
                />
              </div>
            </div>
            {tokenError && (
              <div className="p-2 rounded-control-compact bg-danger-wash border border-danger-edge text-danger-ink text-[12px]">
                {tokenError}
              </div>
            )}
            {(() => {
              const activeProv = settings.active_provider;
              const activeModelId = settings.active_model || settings.providers[activeProv]?.default_model || '';
              const modelInfo = omlxModels.find((m) => m.id === activeModelId && (!m.provider || m.provider === activeProv));
              const maxOut = typeof modelInfo?.max_output_tokens === 'number' && modelInfo.max_output_tokens > 0
                ? modelInfo.max_output_tokens : null;
              return (
                <div className="rounded-row border border-border bg-surface px-2.5 py-2 text-caption text-label-secondary space-y-1.5" data-testid="llm-max-tokens-guidance">
                  <div>
                    Provider max output: {maxOut ? `${maxOut} tokens` : 'unknown (refresh models to discover)'}
                    {' · '}active max_tokens cap: {settings.max_tokens === 0 ? 'uncapped' : `${settings.max_tokens} tokens`}
                    {maxOut && settings.max_tokens > maxOut ? ' · cap exceeds provider output ceiling' : ''}
                  </div>
                  {maxOut && settings.max_tokens !== maxOut && (
                    <Button
                      size="compact"
                      variant="secondary"
                      onClick={() => setSettings({ ...settings, max_tokens: maxOut })}
                    >
                      Use provider max ({maxOut})
                    </Button>
                  )}
                </div>
              );
            })()}
            <div className="grid grid-cols-2 gap-2">
              <div>
                <label htmlFor="llm-active-provider" className="block text-muted mb-1 text-[12px]">Active provider:</label>
                <select
                  id="llm-active-provider"
                  value={settings.active_provider}
                  onChange={(e) =>
                    setSettings({ ...settings, active_provider: e.target.value })
                  }
                  aria-label="Active provider"
                  className="w-full bg-field border border-border rounded-row p-2.5 text-label text-text font-mono focus:border-info-edge focus:outline-none"
                >
                  {Object.entries(settings.providers).map(([pt, pc]) => (
                    <option key={pt} value={pt}>
                      {pt}{pc.enabled ? '' : ' (off)'}
                    </option>
                  ))}
                </select>
              </div>
              <div>
                <label htmlFor="llm-active-model" className="block text-muted mb-1 text-[12px]">Active model (used when a role has no assignment):</label>
                <input
                  id="llm-active-model"
                  value={settings.active_model}
                  onChange={(e) =>
                    setSettings({ ...settings, active_model: e.target.value.trim() })
                  }
                  list="kubona-model-options"
                  placeholder="(unset — resolve fails naming the variable)"
                  aria-label="Active model"
                  className="w-full bg-field border border-border rounded-row p-2.5 text-label text-text font-mono focus:border-info-edge focus:outline-none"
                />
                {modelDrift(settings.active_provider, settings.active_model, omlxModels, modelErrors) && (
                  <p role="status" className="mt-1 text-caption text-warning-ink">
                    “{settings.active_model}” is not in {settings.active_provider}’s live model catalogue. Check the exact id from GET /v1/models.
                  </p>
                )}
              </div>
            </div>
            <datalist id="kubona-model-options">
              {modelOptions(settings.active_model).map((m) => (
                <option key={m} value={m} />
              ))}
            </datalist>
          </div>
        </div>

        {/* Right Column: Agent Routing & Profiles */}
        <div className="space-y-4">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h3 className="text-label font-semibold text-label-secondary uppercase tracking-wider font-mono flex items-center space-x-2">
              <Globe className="w-4 h-4 text-accent-ink" />
              <span>Agent Routing {settings.air_gapped ? '(air-gapped: local only)' : ''}</span>
              {(() => {
                const drifted = Object.values(settings.role_assignments).filter((a) =>
                  modelDrift(a.provider, a.model, omlxModels, modelErrors),
                ).length;
                if (drifted === 0) return null;
                return (
                  <span role="status" className="rounded-chip border border-warning-edge bg-warning-wash px-2 py-0.5 text-caption normal-case text-warning-ink">
                    {drifted} role model{drifted === 1 ? '' : 's'} not in the live catalogue
                  </span>
                );
              })()}
            </h3>
            <div className="flex flex-wrap gap-1.5">
              <button
                type="button"
                onClick={fillUnassignedRoles}
                className="rounded-control-compact border border-border bg-tile px-2 py-1 text-caption font-mono text-label-secondary hover:bg-fill-hover"
              >
                Fill unassigned roles
              </button>
              <button
                type="button"
                onClick={() => applyRoutingProfile('sovereign')}
                className="rounded-control-compact border border-success-edge bg-success-wash px-2 py-1 text-caption font-mono text-success-ink hover:opacity-90"
              >
                Sovereign Local
              </button>
              <button
                type="button"
                onClick={() => applyRoutingProfile('hybrid')}
                className="rounded-control-compact border border-info-edge bg-info-wash px-2 py-1 text-caption font-mono text-info-ink hover:opacity-90"
              >
                Cost-Aware Hybrid
              </button>
              <button
                type="button"
                onClick={() => applyRoutingProfile('frontier')}
                className="rounded-control-compact border border-accent-edge bg-accent-soft px-2 py-1 text-caption font-mono text-accent-ink hover:opacity-90"
              >
                High-Rigor Frontier
              </button>
            </div>
          </div>

          {profileStatus && (
            <div role="status" className="text-[12px] font-mono text-info-ink bg-info-wash border border-info-edge p-2.5 rounded-row">
              {profileStatus}
            </div>
          )}

          {settings.air_gapped && (
            <div className="text-[12px] text-warning-ink bg-warning-wash border border-warning-edge p-2.5 rounded-row flex items-center space-x-2">
              <AlertCircle className="w-3.5 h-3.5 shrink-0 text-warning-ink" />
              <span>Cloud egress blocked while Sovereign Air-Gap is engaged. Roles on cloud providers will refuse.</span>
            </div>
          )}
          {!settings.air_gapped && settings.production_mode && settings.cloud_llm_opt_in === false && (
            <div role="alert" className="text-[12px] text-warning-ink bg-warning-wash border border-warning-edge p-2.5 rounded-row flex items-center space-x-2">
              <AlertTriangle className="w-3.5 h-3.5 shrink-0 text-warning-ink" />
              <span>
                Production cloud egress is currently blocked: set <span className="font-mono text-text">KUBONA_LLM_CLOUD=1</span> in <span className="font-mono text-text">.env</span> and restart <span className="font-mono text-text">kubonad</span> before using cloud providers (NVIDIA, OpenAI, Anthropic, etc.).
              </span>
            </div>
          )}
          {!settings.air_gapped && !(settings.production_mode && settings.cloud_llm_opt_in === false) && (
            <div className="text-[12px] text-muted bg-tile border border-border p-2.5 rounded-row">
              Local providers (Strata, oMLX, Ollama, LM Studio) work without a cloud opt-in. In production,
              cloud providers additionally require the deployment flag <span className="font-mono text-text">KUBONA_LLM_CLOUD=1</span>.
            </div>
          )}
          {(() => {
            const divergent = Object.values(settings.role_assignments || {}).filter(
              (a) => a.provider && a.provider !== settings.active_provider,
            );
            if (divergent.length === 0 || !settings.active_provider) return null;
            return (
              <div role="status" className="text-[12px] text-info-ink bg-info-wash border border-info-edge p-2.5 rounded-row flex items-center justify-between gap-3">
                <span>
                  {divergent.length} role(s) are pinned to a different provider than active provider{' '}
                  <span className="font-mono text-text">{settings.active_provider}</span> and will override it.
                </span>
                <Button
                  variant="secondary"
                  size="compact"
                  onClick={() => {
                    const catalog = settings.role_catalog && settings.role_catalog.length > 0
                      ? settings.role_catalog
                      : DEFAULT_ROLE_META;
                    const synced: Record<string, RoleModelAssignment> = { ...settings.role_assignments };
                    for (const meta of catalog) {
                      synced[meta.role] = {
                        ...(synced[meta.role] || { role: meta.role }),
                        role: meta.role,
                        provider: settings.active_provider,
                        model: settings.active_model,
                      };
                    }
                    setSettings({ ...settings, role_assignments: synced });
                    setProfileStatus(`Synced all ${catalog.length} roles to ${settings.active_provider} (${settings.active_model || 'default'}). Click Save to apply.`);
                  }}
                  className="shrink-0 font-mono text-caption"
                >
                  Sync all roles to {settings.active_provider}
                </Button>
              </div>
            );
          })()}

          {monoModelWarning && (
            <div
              data-testid="mono-model-tribunal-warning"
              role="status"
              className="text-[12px] text-warning-ink bg-warning-wash border border-warning-edge p-2.5 rounded-row flex items-start gap-2"
            >
              <AlertTriangle className="w-4 h-4 shrink-0 mt-0.5 text-warning-ink" />
              <span>{monoModelWarning}</span>
            </div>
          )}

          {/* Role Routing Matrix */}
          <div className="p-5 rounded-card bg-surface border border-border space-y-4">
            <h4 className="text-label font-bold text-label-secondary uppercase tracking-wide font-mono">
              Agent → Provider : Model (Fallbacks &amp; Sampling)
            </h4>
            {(() => {
              const catalog = settings.role_catalog && settings.role_catalog.length > 0
                ? settings.role_catalog
                : DEFAULT_ROLE_META;
              const metaByRole = new Map(catalog.map((m) => [m.role, m]));
              const assignedKeys = Object.keys(settings.role_assignments);
              const grouped = [
                ...ROLE_GROUP_HEADERS.map((g) => ({
                  ...g,
                  roles: catalog.filter((m) => m.group === g.key && assignedKeys.includes(m.role)).map((m) => m.role),
                })),
                {
                  key: 'other',
                  title: 'Additional Roles',
                  roles: assignedKeys.filter((r) => !metaByRole.has(r)),
                },
              ].filter((g) => g.roles.length > 0);

              return (
                <div className="space-y-4 text-label">
                  {grouped.map((group) => (
                    <div key={group.key} className="space-y-2">
                      <div className="text-caption font-mono uppercase tracking-wider text-muted">
                        {group.title}
                      </div>
                      {group.roles.map((role) => {
                        const assign = settings.role_assignments[role];
                        const meta = metaByRole.get(role);
                        const isOpen = Boolean(expandedRoles[role]);
                        const resolvedProv = assign.provider || settings.active_provider;
                        const resolvedModel = assign.model || settings.active_model;
                        const provCfg = settings.providers[resolvedProv];
                        const knownModel = modelLookup.get(`${resolvedProv}:${resolvedModel}`);
                        const unpricedNonLocal = Boolean(
                          resolvedModel && provCfg && !provCfg.is_local && knownModel?.priced === false,
                        );
                        const fallbackCount = assign.fallback?.length ?? 0;

                        return (
                          <div key={role} className="p-2.5 bg-tile rounded-row border border-border space-y-2">
                            <div className="flex flex-wrap items-center justify-between gap-2">
                              <div className="flex flex-wrap items-center gap-2 min-w-0">
                                <span className="font-mono text-info-ink font-semibold">{role}</span>
                                {meta && (
                                  <span className="text-caption text-muted truncate" title={meta.description}>
                                    {meta.label}
                                  </span>
                                )}
                                {unpricedNonLocal && (
                                  <span className="inline-flex items-center gap-1 rounded-capsule border border-warning-edge bg-warning-wash px-1.5 py-0.5 font-mono text-caption text-warning-ink">
                                    <AlertTriangle className="h-3 w-3" />
                                    <span>Unpriced · loops blocked</span>
                                  </span>
                                )}
                              </div>
                              <button
                                type="button"
                                aria-expanded={isOpen}
                                aria-label={`Configure ${role} sampling and fallbacks`}
                                onClick={() => setExpandedRoles((prev) => ({ ...prev, [role]: !prev[role] }))}
                                className="rounded-control-compact border border-border bg-surface px-2 py-0.5 font-mono text-caption text-label-secondary hover:bg-fill-hover"
                              >
                                {isOpen ? 'Hide options' : `Options${fallbackCount > 0 ? ` (${fallbackCount} fallback)` : ''}`}
                              </button>
                            </div>
                            <div className="grid grid-cols-2 gap-2">
                              <div>
                                <label htmlFor={`llm-role-provider-${role}`} className="sr-only">{role} provider</label>
                                <select
                                  id={`llm-role-provider-${role}`}
                                  aria-label={`${role} provider`}
                                  value={assign.provider}
                                  onChange={(e) => setRole(role, { provider: e.target.value })}
                                  className="w-full bg-field border border-border rounded-control-compact p-1.5 text-[12px] text-text font-mono focus:border-info-edge focus:outline-none"
                                >
                                  {Object.entries(settings.providers).map(([pt, pc]) => (
                                    <option key={pt} value={pt}>
                                      {pt} · {pc.is_local ? 'local' : 'cloud'}{pc.enabled ? '' : ' (off)'}
                                    </option>
                                  ))}
                                </select>
                              </div>
                              <div>
                                <label htmlFor={`llm-role-model-${role}`} className="sr-only">{role} model</label>
                                <input
                                  id={`llm-role-model-${role}`}
                                  aria-label={`${role} model`}
                                  value={assign.model}
                                  list={`kubona-role-models-${role}`}
                                  onChange={(e) => setRole(role, { model: e.target.value.trim() })}
                                  placeholder="(unset — resolve fails naming the variable)"
                                  className="w-full bg-field border border-border rounded-control-compact p-1.5 text-[12px] text-text font-mono focus:border-info-edge focus:outline-none"
                                />
                              </div>
                              <datalist id={`kubona-role-models-${role}`}>
                                {modelOptions(assign.model).map((m) => (
                                  <option key={m} value={m} />
                                ))}
                              </datalist>
                            </div>

                            {isOpen && (
                              <div className="pt-2 border-t border-border space-y-2.5">
                                <div className="grid grid-cols-2 sm:grid-cols-5 gap-2">
                                  <div>
                                    <label htmlFor={`llm-role-temp-${role}`} className="block font-mono text-caption text-muted mb-1">
                                      Temp (0–2)
                                    </label>
                                    <input
                                      id={`llm-role-temp-${role}`}
                                      aria-label={`${role} temperature`}
                                      type="number"
                                      min="0"
                                      max="2"
                                      step="0.05"
                                      placeholder="global"
                                      value={typeof assign.temperature === 'number' ? assign.temperature : ''}
                                      onChange={(e) => {
                                        const raw = e.target.value.trim();
                                        if (!raw) {
                                          setRole(role, { temperature: undefined });
                                          return;
                                        }
                                        const v = Number(raw);
                                        if (Number.isFinite(v)) setRole(role, { temperature: v });
                                      }}
                                      className="w-full bg-field border border-border rounded-control-compact px-2 py-1 text-caption text-text font-mono"
                                    />
                                  </div>
                                  <div>
                                    <label htmlFor={`llm-role-topp-${role}`} className="block font-mono text-caption text-muted mb-1">
                                      Top P
                                    </label>
                                    <input
                                      id={`llm-role-topp-${role}`}
                                      aria-label={`${role} top_p`}
                                      type="number"
                                      min="0.05"
                                      max="1"
                                      step="0.05"
                                      placeholder="unset"
                                      value={typeof assign.top_p === 'number' ? assign.top_p : ''}
                                      onChange={(e) => {
                                        const raw = e.target.value.trim();
                                        if (!raw) {
                                          setRole(role, { top_p: undefined });
                                          return;
                                        }
                                        const v = Number(raw);
                                        if (Number.isFinite(v)) setRole(role, { top_p: v });
                                      }}
                                      className="w-full bg-field border border-border rounded-control-compact px-2 py-1 text-caption text-text font-mono"
                                    />
                                  </div>
                                  <div>
                                    <label htmlFor={`llm-role-seed-${role}`} className="block font-mono text-caption text-muted mb-1">
                                      Seed
                                    </label>
                                    <input
                                      id={`llm-role-seed-${role}`}
                                      aria-label={`${role} seed`}
                                      type="number"
                                      step="1"
                                      placeholder="unset"
                                      value={typeof assign.seed === 'number' ? assign.seed : ''}
                                      onChange={(e) => {
                                        const raw = e.target.value.trim();
                                        if (!raw) {
                                          setRole(role, { seed: undefined });
                                          return;
                                        }
                                        const v = Number.parseInt(raw, 10);
                                        if (Number.isFinite(v)) setRole(role, { seed: v });
                                      }}
                                      className="w-full bg-field border border-border rounded-control-compact px-2 py-1 text-caption text-text font-mono"
                                    />
                                  </div>
                                  <div>
                                    <label htmlFor={`llm-role-maxtok-${role}`} className="block font-mono text-caption text-muted mb-1">
                                      Max tokens
                                    </label>
                                    <input
                                      id={`llm-role-maxtok-${role}`}
                                      aria-label={`${role} max tokens`}
                                      type="number"
                                      min="0"
                                      step="128"
                                      placeholder="global"
                                      value={typeof assign.max_tokens === 'number' ? assign.max_tokens : ''}
                                      onChange={(e) => {
                                        const raw = e.target.value.trim();
                                        if (!raw) {
                                          setRole(role, { max_tokens: undefined });
                                          return;
                                        }
                                        const v = Number.parseInt(raw, 10);
                                        if (Number.isFinite(v) && v >= 0) setRole(role, { max_tokens: v });
                                      }}
                                      className="w-full bg-field border border-border rounded-control-compact px-2 py-1 text-caption text-text font-mono"
                                    />
                                  </div>
                                  <div>
                                    <label htmlFor={`llm-role-effort-${role}`} className="block font-mono text-caption text-muted mb-1">
                                      Reasoning
                                    </label>
                                    <select
                                      id={`llm-role-effort-${role}`}
                                      aria-label={`${role} reasoning effort`}
                                      value={assign.reasoning_effort || ''}
                                      onChange={(e) => setRole(role, { reasoning_effort: e.target.value || undefined })}
                                      className="w-full bg-field border border-border rounded-control-compact px-2 py-1 text-caption text-text font-mono"
                                    >
                                      <option value="">default</option>
                                      <option value="none">none</option>
                                      <option value="low">low</option>
                                      <option value="medium">medium</option>
                                      <option value="high">high</option>
                                    </select>
                                  </div>
                                </div>

                                <div className="space-y-1.5">
                                  <div className="flex items-center justify-between">
                                    <span className="font-mono text-caption text-muted">
                                      Ordered Failover Chain
                                    </span>
                                    <button
                                      type="button"
                                      onClick={() => addFallbackHop(role)}
                                      className="inline-flex items-center gap-1 rounded-control-compact border border-border bg-surface px-2 py-0.5 font-mono text-caption text-accent-ink hover:bg-fill-hover"
                                    >
                                      <Plus className="h-3 w-3" />
                                      <span>Add fallback</span>
                                    </button>
                                  </div>

                                  {(assign.fallback ?? []).map((hop, idx) => (
                                    <div key={`${role}-fb-${idx}`} className="grid grid-cols-[1fr_1fr_auto] items-center gap-1.5">
                                      <div>
                                        <label htmlFor={`llm-fb-provider-${role}-${idx}`} className="sr-only">
                                          {role} fallback {idx + 1} provider
                                        </label>
                                        <select
                                          id={`llm-fb-provider-${role}-${idx}`}
                                          aria-label={`${role} fallback ${idx + 1} provider`}
                                          value={hop.provider}
                                          onChange={(e) => {
                                            const copy = [...(assign.fallback ?? [])];
                                            copy[idx] = { ...copy[idx], provider: e.target.value };
                                            setRole(role, { fallback: copy });
                                          }}
                                          className="w-full bg-field border border-border rounded-control-compact p-1 text-caption text-text font-mono"
                                        >
                                          {Object.entries(settings.providers).map(([pt, pc]) => (
                                            <option key={pt} value={pt}>
                                              {pt}{pc.enabled ? '' : ' (off)'}
                                            </option>
                                          ))}
                                        </select>
                                      </div>
                                      <div>
                                        <label htmlFor={`llm-fb-model-${role}-${idx}`} className="sr-only">
                                          {role} fallback {idx + 1} model
                                        </label>
                                        <input
                                          id={`llm-fb-model-${role}-${idx}`}
                                          aria-label={`${role} fallback ${idx + 1} model`}
                                          value={hop.model}
                                          list={`kubona-role-models-${role}`}
                                          placeholder="fallback model id"
                                          onChange={(e) => {
                                            const copy = [...(assign.fallback ?? [])];
                                            copy[idx] = { ...copy[idx], model: e.target.value.trim() };
                                            setRole(role, { fallback: copy });
                                          }}
                                          className="w-full bg-field border border-border rounded-control-compact p-1 text-caption text-text font-mono"
                                        />
                                      </div>
                                      <div className="flex items-center gap-1">
                                        <button
                                          type="button"
                                          disabled={idx === 0}
                                          aria-label={`Move ${role} fallback ${idx + 1} up`}
                                          onClick={() => moveFallbackHop(role, idx, -1)}
                                          className="rounded-chip border border-border p-1 text-muted hover:text-text disabled:opacity-30"
                                        >
                                          <ArrowUp className="h-3 w-3" />
                                        </button>
                                        <button
                                          type="button"
                                          disabled={idx === (assign.fallback?.length ?? 1) - 1}
                                          aria-label={`Move ${role} fallback ${idx + 1} down`}
                                          onClick={() => moveFallbackHop(role, idx, 1)}
                                          className="rounded-chip border border-border p-1 text-muted hover:text-text disabled:opacity-30"
                                        >
                                          <ArrowDown className="h-3 w-3" />
                                        </button>
                                        <button
                                          type="button"
                                          aria-label={`Remove ${role} fallback ${idx + 1}`}
                                          onClick={() => removeFallbackHop(role, idx)}
                                          className="rounded-chip border border-border p-1 text-danger-ink hover:bg-danger-wash"
                                        >
                                          <Trash2 className="h-3 w-3" />
                                        </button>
                                      </div>
                                    </div>
                                  ))}
                                </div>
                              </div>
                            )}
                          </div>
                        );
                      })}
                    </div>
                  ))}
                </div>
              );
            })()}
          </div>
        </div>
      </div>

      {/* Live Inference & Latency Benchmark */}
      <div className="p-5 rounded-card bg-surface border border-border space-y-4">
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border pb-3">
          <div className="flex items-center space-x-2">
            <Zap className="w-4 h-4 text-info-ink" />
            <h3 className="text-label font-bold text-text uppercase tracking-wider font-mono">
              Live Model Verification &amp; Latency Benchmark
            </h3>
          </div>
          <span className="text-[12px] font-mono text-info-ink">
            Target: {benchProvider ? `${benchProvider}:${effectiveBenchTarget}` : effectiveBenchTarget} · spends provider tokens
          </span>
        </div>

        <div className="space-y-3">
          <div className="grid grid-cols-1 sm:grid-cols-[170px_170px_200px_1fr_auto] gap-2 items-center">
            <div>
              <label htmlFor="llm-benchmark-role" className="sr-only">Benchmark role</label>
              <select
                id="llm-benchmark-role"
                aria-label="Benchmark role"
                value={benchRole}
                onChange={(e) => setBenchRole(e.target.value)}
                className="w-full bg-field border border-border rounded-row px-3 py-2 text-label text-text font-mono focus:outline-none focus:border-info-edge"
              >
                {DEFAULT_ROLE_META.map((r) => (
                  <option key={r.role} value={r.role}>{r.label}</option>
                ))}
              </select>
            </div>
            <div>
              <label htmlFor="llm-benchmark-provider" className="sr-only">Benchmark provider override</label>
              <select
                id="llm-benchmark-provider"
                aria-label="Benchmark provider override"
                value={benchProvider}
                onChange={(e) => setBenchProvider(e.target.value)}
                className="w-full bg-field border border-border rounded-row px-3 py-2 text-label text-text font-mono focus:outline-none focus:border-info-edge"
              >
                <option value="">Use copilot role default</option>
                {Object.entries(settings.providers).map(([pt, pc]) => (
                  <option key={pt} value={pt}>
                    {pt}{pc.enabled ? '' : ' (off)'}
                  </option>
                ))}
              </select>
            </div>
            <div>
              <label htmlFor="llm-benchmark-model" className="sr-only">Benchmark model override</label>
              <input
                id="llm-benchmark-model"
                type="text"
                aria-label="Benchmark model override"
                value={benchModel}
                onChange={(e) => setBenchModel(e.target.value)}
                list="kubona-model-options"
                placeholder="Model override (optional)"
                className="w-full bg-field border border-border rounded-row px-3 py-2 text-label text-text font-mono focus:outline-none focus:border-info-edge"
              />
            </div>
            <div>
              <label htmlFor="llm-benchmark-prompt" className="sr-only">Benchmark prompt</label>
              <input
                id="llm-benchmark-prompt"
                type="text"
                value={testPrompt}
                aria-label="Benchmark prompt"
                onChange={(e) => setTestPrompt(e.target.value)}
                className="w-full bg-field border border-border rounded-row px-3.5 py-2 text-label text-text focus:outline-none focus:border-info-edge font-mono"
                placeholder="Enter benchmark prompt..."
              />
            </div>
            <button
              onClick={handleRunTest}
              disabled={testing || !testPrompt.trim()}
              className="px-4 py-2 bg-accent hover:bg-lit text-on-accent text-label font-semibold rounded-row flex items-center justify-center space-x-2 disabled:opacity-50 shadow-sm active:scale-95 transition-[color,background-color,border-color,box-shadow,opacity,transform,filter]"
            >
              {testing ? <RefreshCw className="w-3.5 h-3.5 animate-spin" /> : <Send className="w-3.5 h-3.5" />}
              <span>{testing ? 'Benchmarking...' : 'Test Model'}</span>
            </button>
          </div>

          {testResult && (
            <div className="p-4 rounded-row bg-tile border border-border space-y-3 animate-fadeIn">
              <div className="flex flex-wrap items-center justify-between gap-2 text-label font-mono border-b border-border pb-2">
                <span className={testResult.success ? 'text-success-ink flex items-center space-x-1' : 'text-danger-ink flex items-center space-x-1'}>
                  <CheckCircle2 className="w-3.5 h-3.5 mr-1" />
                  <span>{testResult.success ? 'VERIFICATION PASSED' : 'BENCHMARK FAILED'}</span>
                </span>
                <div className="flex flex-wrap items-center gap-3 text-muted">
                  <span>Latency: <strong className="text-text">{typeof testResult.duration_ms === 'number' && Number.isFinite(testResult.duration_ms) ? `${testResult.duration_ms} ms` : 'UNVERIFIED (no duration measured)'}</strong></span>
                  {typeof testResult.gen_tok_per_sec === 'number' && Number.isFinite(testResult.gen_tok_per_sec) && (
                    <span>Speed: <strong className="text-success-ink">{testResult.gen_tok_per_sec.toFixed(1)} tok/s</strong></span>
                  )}
                  {testResult.provider && (
                    <span>Provider: <strong className="text-text">{testResult.provider}</strong></span>
                  )}
                  {testResult.wire && (
                    <span>Wire: <strong className="text-text">{testResult.wire}</strong></span>
                  )}
                  {typeof testResult.attempt_count === 'number' && (
                    <span>Attempts: <strong className="text-text">{testResult.attempt_count}</strong></span>
                  )}
                  {(() => {
                    const caps = (testResult as unknown as { capabilities?: Record<string, unknown> }).capabilities;
                    if (!caps || typeof caps !== 'object') return null;
                    const active = Object.entries(caps).filter(([, value]) => value === true).map(([key]) => key);
                    if (active.length === 0) return null;
                    return (
                      <span className="flex flex-wrap gap-1" aria-label="Model capability pills">
                        {active.map((cap) => (
                          <span key={cap} className="rounded-chip border border-success-edge bg-success-wash px-1.5 py-0.5 text-caption text-success-ink">{cap}</span>
                        ))}
                      </span>
                    );
                  })()}
                  {typeof testResult.cost_usd === 'number' && (
                    <span>Est: <strong className="text-text">{`$${testResult.cost_usd.toFixed(5)}`}</strong></span>
                  )}
                  <span>Model: <strong className="text-info-ink">{testResult.model}</strong></span>
                </div>
              </div>

              {testResult.reply && (
                <div className="text-label text-label-secondary whitespace-pre-wrap leading-relaxed max-h-48 overflow-y-auto font-sans">
                  {testResult.reply}
                </div>
              )}

              {testResult.error && (
                <div className="text-label text-danger-ink font-mono">
                  {testResult.error}
                </div>
              )}
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
