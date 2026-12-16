export interface Session {
  id: string;
  title: string;
  tenant_id?: string;
  created_at: string;
  updated_at: string;
  status: string;
  // Spend caps are backend-omitted when the session has no priced policy;
  // consumers must treat absence as unknown, never as zero.
  spend_limit_usd?: number;
  current_spend_usd?: number;
}

// Canvas run-state: what the swarm is doing right now (Phase 1 awareness).
// Every phase has a canvas manifestation; idle is the only silent state.
export type RunPhase = 'idle' | 'thinking' | 'tribunal';

export type ProbeId = 'theorist' | 'formalist' | 'compiler' | 'critic';

export interface Lab {
  id: string;
  display_name: string;
  autonomy_level: string;
  // Backend may omit spend figures for unmetered labs; absence means
  // unknown/unbounded, never zero.
  spend_ceiling_usd?: number;
  spent_usd?: number;
  status: string;
  // Registered tenant-admin Ed25519 pubkey (hex). Empty/absent means no
  // admin is registered — the first SetAdminKey bootstraps it.
  admin_pubkey_hex?: string;
}

export interface LiteratureRecord {
  id: string;
  title: string;
  authors: string;
  abstract: string;
  url: string;
  publication_year: number;
  citation_count: number;
}

export interface Proposal {
  target: string;
  molecule?: string;
  bond_distance?: number;
  recommended_tier: string;
  classical_anchor: string;
  spend_estimate: string;
  job_type?: string;
  qasm?: string;
  launch_params?: Record<string, unknown>;
  designed_by?: string;
}

export interface TribunalTurn {
  turn_index: number;
  role: 'ansatz_scout' | 'disconfirmation_officer' | 'device_auditor' | 'epistemic_scribe' | string;
  name: string;
  content: string;
  verdict: string;
  timestamp?: string;
  /** Debate round; absent on legacy transcripts, inferred from turn_index. */
  round?: number;
  /** Optional LLM provenance metadata recorded on server-sealed turns. */
  llm?: { provider?: string; model?: string };
}

export interface TribunalResult {
  target: string;
  molecule: string;
  turns: TribunalTurn[];
  proposal_json?: Proposal | null;
  consensus_passed: boolean;
  synthesis: string;
}

export type CitationStatus = 'verified' | 'uncited' | 'unknown_observation' | 'not_in_observation';

export interface CitationClaim {
  number: string;
  citation?: string;
  status: CitationStatus | string;
}

/** B4: typed evidence links behind a claim, with a completeness summary. */
export interface ClaimEvidence {
  claim_id: string;
  kind: 'job_result' | 'classical_anchor' | 'literature' | 'tribunal_turn' | 'general_knowledge' | string;
  job_id?: string;
  result_sha256?: string;
  receipt_entry_hash?: string;
  source_ref?: string;
  created_at: string;
}

export interface ClaimProvenance {
  claim: {
    id: string;
    session_id: string;
    turn_kind: string;
    statement: string;
    verdict: string;
  };
  evidence: ClaimEvidence[];
  summary: { measured: number; general_knowledge: boolean; complete: boolean };
}

/** B5: deterministic numeric-claim citation report persisted with the turn. */
export interface CitationReport {
  observations: Array<{ id: string; tool: string }>;
  claims: CitationClaim[];
  verified: number;
  unverified: number;
}

/** D6: canvas view unions live in the leaf types module, not in components. */
export type ArenaView = 'workbench' | 'orbital' | 'proof-dag' | 'hardware-qpu';
export type CanvasWidgetKind = 'circuit' | 'shadows' | 'molecule' | 'mandate' | 'job';

/** D6: approval packet shape moved out of the component boundary. */
export interface ApprovalPacketView {
  packetId: string;
  agentId: string;
  backend: string;
  programHash: string;
  qubits: number;
  shots: number;
  costMaxUsd: number;
  budgetRemainingUsd: number;
  costBasis: string;
  blastRadius: string;
  reversibility: string;
  evidence: {
    dryRun?: string;
    classicalAnchor?: string;
    quoteUrl?: string;
    notebookUrl?: string;
  };
  alternatives: {
    simFirstSavings?: string;
    fewerShotsSavings?: string;
  };
  expiresAtIso: string;
  noncePreview: string;
  // Fail-closed overspend flag: true when ceiling - spent < 0 at build time.
  // Renderers must surface this as a breach, never clamp silently.
  budgetBreached?: boolean;
}

export interface ToolCallTrace {
  id: string;
  tool: string;
  status: 'running' | 'ok' | 'error';
  observation_id?: string;
  round?: number;
  error?: string;
  preview?: string;
}

export interface ChatMessage {
  id: string;
  session_id: string;
  role: 'user' | 'assistant' | 'system' | string;
  content: string;
  tool_calls?: ToolCallTrace[];
  proposal_json?: Proposal;
  // B1: the server-minted launch identity. Launch sends these, never the
  // plan itself. proposal_error explains why a plan is display-only.
  proposal_id?: string;
  proposal_digest?: string;
  proposal_error?: string;
  citations?: CitationReport;
  tribunal?: TribunalResult;
  created_at: string;
  // Model that served this reply (chat POST envelope). Shown under the
  // bubble so a stale selection is visible, never silent.
  model?: string;
  // Measured generation cost (envelope only; absent on history reloads).
  duration_ms?: number;
  usage?: {
    completion_tokens?: number;
    prompt_tokens?: number;
    total_tokens?: number;
  };
}

export interface Task {
  id: string;
  session_id: string;
  title: string;
  status: 'open' | 'done' | string;
  source_domain: string;
  source_id: string;
  created_at: string;
  updated_at: string;
}

/** Closed typed need (C2); mirrors platform/contracts/need-kinds.json. */
export type NeedKind =
  | 'credentials'
  | 'budget_exceeded'
  | 'backend_offline'
  | 'quota_exhausted'
  | 'approval'
  | 'anchor_missing'
  | 'retry';

export interface Need {
  kind: NeedKind;
  target?: string;
  /** Server's verbatim reason; never re-worded by the client. */
  reason: string;
  /** True when the need has since been overcome. */
  past?: boolean;
}

export interface Job {
  id: string;
  session_id: string;
  /** Canonical lowercase status; legacy numeric/string values still render. */
  status: string | number;
  /** Numeric compatibility field for one release window. */
  status_code?: number;
  job_type: string;
  // The bridge may return params/result as a JSON string (large payloads)
  // or as a decoded object; consumers must handle both via asRecord().
  params_json: Record<string, unknown> | string;
  result_json?: ExperimentResult | Record<string, unknown> | string | null;
  created_at: string;
  completed_at?: string;
  compiler_used?: string;
  fallback_estimate?: boolean;
  /** Typed missing precondition recorded with the failure (C2). */
  need?: Need;
}

export interface Loop {
  id: string;
  session_id: string;
  status: string;
  step_count: number;
  max_steps: number;
  diverged: boolean;
  created_at: string;
  updated_at: string;
}

export interface LoopSteer {
  id: string;
  loop_id: string;
  text: string;
  status: 'pending' | 'applied' | string;
  created_at: string;
  applied_at?: string;
}

export type LoopPartHelper = 'lead' | 'tool' | 'quantum_job' | 'literature' | 'prover';
export type LoopPartState = 'planned' | 'running' | 'waiting' | 'done' | 'failed' | 'stopped';

/** C1: one recorded run part, projected from `loop_part` ledger events. */
export interface LoopPart {
  part_id: string;
  loop_id: string;
  helper: LoopPartHelper | string;
  title: string;
  goal?: string;
  state: LoopPartState | string;
  now?: string;
  began_ms: number;
  ended_ms?: number;
  after?: string;
  job_id?: string;
  cited?: string[];
  need?: Need;
  job_status?: string;
}

export interface LedgerEvent {
  id: number;
  timestamp: string;
  session_id: string;
  event_type: string;
  payload: Record<string, unknown>;
}

export interface QuantumFactors {
  target_molecule: string;
  molecular_formula: string;
  bond_distance: number;
  active_electrons: number;
  active_orbitals: number;
  fermion_mapping: string;
  qubit_count: number;
  circuit_depth: number;
  two_qubit_gates: number;
  ansatz_family: string;
  meyer_wallach_q?: number;
  gradient_variance?: number;
  barren_plateau_risk?: string;
  clifford_fidelity?: number;
  recommended_backend: string;
  estimated_spend_usd: number;
  qasm: string;
  synthesized?: boolean;
  dag_nodes: Record<string, unknown>[];
  dag_edges: Record<string, unknown>[];
  wire_cuts: Record<string, unknown>[];
}

export interface ClassicalAnchor {
  method: string;
  rhf_mean_field_energy?: number;
  fci_exact_energy?: number;
  vqe_expectation_energy?: number;
  discrepancy_mha?: number;
  chemical_accuracy_passed?: boolean;
  chemical_accuracy_limit: number;
  anchor_computed?: boolean;
  anchor_source?: string;
}

export interface OptimizerPoint {
  iteration: number;
  energy: number;
}

// Shared experiment-result envelope (contracts/experiment-result-v1.schema.json).
// Variant fields are additive; result_version, success and kind are required.
export interface ExperimentResult {
  result_version: 'experiment-result-v1';
  success: boolean;
  kind: 'vqe' | 'geometry_optimization' | 'vqe_repeats' | 'pes' | 'qaoa' | 'krylov' | 'mitigate' | 'vqe_hardware' | 'qaoa_hardware' | 'vqe_hardware_loop' | 'qaoa_hardware_loop' | 'excited_state' | 'reaction' | 'spin_chain' | 'thermodynamic_limit' | 'lattice_dynamics' | 'spin_chain_hardware' | 'conjecture';
  molecule?: string | null;
  generic?: boolean;
  atom?: string;
  basis?: string;
  charge?: number;
  spin?: number;
  bond_distance?: number | null;
  model?: string;
  rows?: number;
  cols?: number;
  n_sites?: number;
  optimized_bond_distance?: number;
  finite_size?: Array<{ n_sites: number; energy: number; energy_per_site: number }>;
  thermodynamic_limit?: { available: boolean; energy_per_site: number | null; method?: string; reason?: string };
  bond_dim?: number;
  sweeps?: number;
  optimized_atom?: string;
  optimized_geometry?: Array<{ symbol: string; x: number; y: number; z: number }>;
  bond_lengths?: Array<{ symbols: string; distance_angstrom: number }>;
  geometry_relaxed?: boolean;
  relaxation?: { method?: string; iterations?: number; gradient_norm?: number; degrees_of_freedom?: number };
  repeats?: number;
  between_run_standard_error?: number;
  times?: Array<Record<string, unknown>>;
  coupling?: number;
  field?: number;
  periodic?: boolean;
  gap?: number | null;
  gap_exact?: number | null;
  below_exact?: boolean;
  below_fci?: boolean;
  ground_state_reached?: boolean;
  claimability_scope?: string;
  reaction_energy_exact_full?: number | null;
  reactant_energy_exact_full?: number | null;
  delta_full?: number | null;
  layers?: number;
  pauli_coefficients?: Record<string, number>;
  pauli_label_convention?: string;
  state_mode?: 'vqe' | 'exact';
  observable_state?: string;
  candidates?: Record<string, unknown>[];
  candidate_count?: number;
  method?: string;
  ansatz?: string;
  backend?: string;
  provider?: string;
  hardware?: boolean;
  measured?: boolean;
  simulated_optimizer?: boolean;
  energy?: number | null;
  energy_measured?: number | null;
  energy_exact?: number | null;
  fci_exact_energy?: number | null;
  active_space_fci_energy?: number | null;
  uncertainty?: number | null;
  ci95_mha?: number | null;
  delta_mha?: number | null;
  exact_delta_mha?: number | null;
  shots?: number;
  seed?: number;
  theta?: number[];
  constant_energy?: number;
  claimable?: boolean;
  chemical_accuracy?: boolean;
  chemical_accuracy_limit_mha?: number;
  hardware_job_id?: string;
  hardware_job_ids?: string[];
  usage_seconds?: number | null;
  actual_usd?: number | null;
  trajectory?: Record<string, unknown>[];
  measurements?: Record<string, unknown>;
  points?: Record<string, unknown>[];
  mitigation?: Record<string, unknown> | null;
  result_receipt?: {
    algorithm: 'ed25519';
    ledger_entry_hash: string;
    result_sha256: string;
    signer_pubkey?: string;
    signature?: string;
    signed: boolean;
    hash_version?: number;
    signature_domain?: string;
  };
  error_message?: string;
  [key: string]: unknown;
}

export interface MeasurementSummary {
  result_version?: string;
  job_id?: string;
  claim_id?: string;
  method: string;
  ansatz?: string;
  backend?: string;
  energy: number;
  energy_exact?: number;
  fci_exact_energy: number;
  active_space_fci_energy?: number;
  uncertainty_mha: number;
  delta_mha: number;
  active_space_delta_mha?: number;
  shots?: number;
  seed?: number;
  chemical_accuracy: boolean;
  claimable?: boolean;
  active_space_chemical_accuracy?: boolean;
  full_space_status?: string;
  converged: boolean;
  measured: boolean;
  below_fci: boolean;
  source?: string;
  optimizer_history?: OptimizerPoint[];
  provider?: string;
  hardware?: boolean;
  optimizer_backend?: string;
  measurement_backend?: string;
  ci95_mha?: number;
  usage_seconds?: number;
  actual_usd?: number;
  layout?: Record<string, unknown>;
  calibration?: Record<string, unknown>;
  calibration_age_hours?: number | null;
  calibration_fresh?: boolean | null;
  calibration_checked_at?: string | null;
  calibration_max_age_hours?: number;
  counts?: Record<string, number>;
  evidence_refs?: string[];
}

export interface CampaignResultRef {
  job_id: string;
  kind: string;
  result_version?: string;
  result_receipt?: {
    algorithm: string;
    ledger_entry_hash: string;
    result_sha256: string;
    signer_pubkey?: string;
    signature?: string;
    signed: boolean;
    hash_version?: number;
    signature_domain?: string;
  };
}

export interface CampaignExperiment {
  job_id: string;
  kind: string;
  model?: string;
  molecule?: string;
  n_sites?: number;
  energy?: number;
  energy_exact?: number;
  ground_energy?: number;
  excited_energy?: number;
  ground_energy_exact?: number;
  excited_energy_exact?: number;
  gap?: number;
  gap_exact?: number;
  reaction?: string;
  reaction_energy?: number;
  reaction_energy_exact?: number;
  reaction_energy_exact_full?: number;
  uncertainty?: number;
  delta?: number;
  claimable: boolean;
  measured: boolean;
  hardware: boolean;
  backend?: string;
  hardware_job_id?: string;
  candidate_count?: number;
  novelty_status?: string;
  novelty_note?: string;
  external_novelty?: Record<string, unknown>;
  laws?: string[];
  known_as?: string[];
  result_version?: string;
  series?: Array<Record<string, unknown>>;
  status?: string;
  error?: string;
}

export interface PesPoint {
  bond_distance: number;
  energy: number;
  energy_exact?: number;
  fci_exact_energy: number;
  active_space_fci_energy?: number;
  delta_mha: number;
  exact_delta_mha?: number;
  uncertainty_mha: number;
  ci95_mha?: number;
  chemical_accuracy: boolean;
  claimable?: boolean;
  full_space_status?: string;
  method?: string;
  hardware?: boolean;
  mitigated?: boolean;
  backend?: string;
  hardware_job_id?: string;
  result_version?: string;
}

export interface TrajectoryStep {
  step: number;
  energy: number;
  loss: number;
  theta: number[];
  grad_norm: number;
  watchdog: string;
  timestamp: string;
  source?: string;
}

export interface EpistemicState {
  alpha_corroborated: number;
  beta_contested: number;
  gamma_unverified: number;
  p_correlated: number;
  status: string;
  literature_drift_mha: number;
  statement: string;
  sources: string[];
}

export interface SystematicNotebook {
  id: string;
  title: string;
  created_at: string;
  classical_anchor: string;
  quantum_energy?: number;
  classical_energy?: number;
  delta_mha?: number;
  chemical_accuracy?: boolean;
  provenance_hash: string;
  epistemic_verdict: string;
  sections: string[];
}

export interface CampaignState {
  session_id: string;
  research_goal: string;
  target_system: string;
  hypothesis_id?: string;
  smiles?: string;
  quantum_factors: QuantumFactors;
  classical_anchor: ClassicalAnchor;
  trajectory: TrajectoryStep[];
  measurement?: MeasurementSummary;
  pes_points?: PesPoint[];
  experiments?: CampaignExperiment[];
  result_receipts?: CampaignResultRef[];
  branches: Array<{ id: string; name: string; step: number; status: string; delta: string }>;
  epistemics: EpistemicState | null;
  admet?: Record<string, unknown>;
  notebook: SystematicNotebook | null;
  updated_at: string;
}

export interface AutoresearchHarness {
  id: string;
  fixed_setup: string;
  mutable_artifact: string;
}

export interface IterationRecord {
  iteration: number;
  timestamp: string;
  decision: 'keep' | 'discard' | 'crash';
  metric: number;
  metric_delta: number;
  circuit_depth: number;
  num_qubits: number;
  two_qubit_gate_count: number;
  entanglement_score: number;
  physical_value: number;
  mutated_artifact: string;
  unified_diff: string;
  rationale: string;
  duration_ms: number;
  sandboxed: boolean;
  isolation_tag: string;
  error?: string;
}

export interface ParetoPoint {
  iteration: number;
  metric: number;
  circuit_depth: number;
  two_qubit_gate_count: number;
}

// Codesign scoring contracts (mirror Go pkg/codesign goldens + Python
// evaluate output; single source per layer, imported — never re-declared.
// Validity stays Python-owned: these are numbers served, never verdicts).
export interface CodesignTQResult {
  toffoli: number;
  qubits: number;
  kappa: number;
  tq: number;
  golden_check: boolean;
}

export interface CodesignFrontierEntry {
  toffoli: number;
  qubits: number;
  tq: number;
}

export interface CodesignFrontierResult {
  kappa: number;
  cells: number;
  best: CodesignFrontierEntry | null;
  entries: CodesignFrontierEntry[];
}

export interface CodesignBudgetEntry {
  source: string;
  per_use_rate: number;
  uses: number;
}

export interface CodesignBudgetRow extends CodesignBudgetEntry {
  contribution: number;
}

export interface CodesignBudgetResult {
  rows: CodesignBudgetRow[];
  union_bound: number;
}

export interface CodesignVerifiedComponent {
  name: string;
  toffoli: number;
  scope: string;
  pin: string;
}

export interface CodesignVerifiedResult {
  program: string;
  version: number;
  generated: string;
  generator: string;
  labels: string[];
  total: { toffoli: number; qubits: number; pin: string };
  components: CodesignVerifiedComponent[];
  proofs: string[];
}

export interface CodesignFamilyOffer {
  family: string;
  valid: boolean;
  toffoli?: number;
  qubits?: number;
  tq?: number;
  improved?: boolean;
}

export interface CodesignFamiliesResult {
  spec_kind: string;
  kappa: number;
  offers: CodesignFamilyOffer[];
  elites: Record<string, { toffoli: number; qubits: number; tq: number; artifact: unknown }>;
  stagnation: Record<string, number>;
  lineage_len: number;
  lineage: Array<Record<string, unknown>>;
  shares: Array<{ offers: number; improvements: number; details: Array<Record<string, unknown>> }>;
  widen_nudge: { family: string; offers_since_improvement: number; nudge: string };
}

export interface CodesignPack {
  name: string;
  version: string;
  anchor_required: boolean;
  evidence_reqs: string[];
  status: string;
  anchor_ref: string | null;
  proof_ref: string | null;
}

export interface CodesignPacksResult {
  order: string[];
  packs: CodesignPack[];
}

// C5b governed proposer rerun (BYOK estimate; no QPU-cap debit).
export interface CodesignRerunTrial {
  step: number;
  valid: boolean;
  toffoli: number;
  peak_qubits: number;
  tq: number;
  eps_bound_97_5?: number;
  reason: string;
  candidate: string;
}

export interface CodesignRerunResult {
  ok: true;
  run_id: string;
  session_id: string;
  spec_kind: string;
  budget_steps: number;
  seed: number;
  num_tests: number;
  max_failures: number;
  kappa: number;
  provider: string;
  model: string;
  billing: string;
  payer: string;
  estimated_usd: number;
  budget_usd: number;
  steps: number;
  trials: CodesignRerunTrial[];
  best: CodesignRerunTrial | null;
  stopped_reason?: string;
  provenance_status: string;
  ledger_ref?: unknown;
}

// Cost summary (read-only LLM spend aggregates; heuristic, never billing).
export interface CostSummary {
  rate_source?: string;
  rate_version?: number;
  effective_date?: string;
  rate_heuristic?: boolean;
  cap_usd: number;
  spent_usd: number;
  remaining_usd: number | null;
  unmetered_count: number;
  by_provider: Record<string, number>;
  active_provider: string;
  local_bypass: boolean;
  heuristic: boolean;
  currency: string;
  track_only: boolean;
}

export interface AutoresearchLoop {
  id: string;
  session_id: string;
  harness_id: string;
  status: 'idle' | 'running' | 'paused' | 'sleeping' | 'stagnant' | 'completed' | 'aborted';
  current_iteration: number;
  max_iterations: number;
  started_at: string;
  updated_at: string;
  champion_artifact: string;
  champion_metric: number;
  champion_depth: number;
  champion_2q_gates: number;
  consecutive_discards: number;
  iterations: IterationRecord[];
  pareto_frontier: ParetoPoint[];
  stagnation_reason?: string;
  need?: Need;
}

export interface MetaProposal {
  id: string;
  loop_id: string;
  harness_id: string;
  target_file: string;
  status: 'pending_approval' | 'approved' | 'rejected' | 'applied';
  current_instructions: string;
  proposed_diff: string;
  rationale: string;
  approved_by_human: boolean;
  approved_by?: string;
  created_at: string;
  resolved_at?: string;
}

// -----------------------------------------------------------------------------
// Frontier Scientific Agentic Experience (AX) & Multi-Agent Interface Types
// -----------------------------------------------------------------------------

export type AgentRoleType =
  | 'lead_theorist'
  | 'lean4_proof_engineer'
  | 'classical_anchor_solver'
  | 'quantum_circuit_compiler'
  | 'adversarial_falsification_critic'
  | 'sentinel_spend_governor'
  | 'ansatz_scout'
  | 'disconfirmation_officer'
  | 'device_auditor'
  | 'epistemic_scribe';

export interface AgentPersona {
  id: string;
  name: string;
  role: AgentRoleType;
  avatar_emoji: string;
  badge_color: string;
  description: string;
  active_subagent_task?: string;
  thinking_horizon_seconds: number;
}

export interface EpistemicTribunalVote {
  turn_index: number;
  persona_id: string;
  role: AgentRoleType;
  name: string;
  verdict: 'corroborated' | 'contested' | 'falsified' | 'abstain';
  confidence_rho: number; // 0.000 to 1.000
  rationale: string;
  formal_ast_hash?: string;
  dissenting_argument?: string;
  timestamp: string;
}

export interface FlightRecorderBranchPoint {
  branch_id: string;
  parent_id?: string;
  timestamp: string;
  step_index: number;
  event_type:
    | 'conjecture_init'
    | 'cavity_expansion'
    | 'tree_depth_shift'
    | 'backtrack_prune'
    | 'comparator_check'
    | 'qpu_dispatch'
    | 'ledger_commit';
  cognitive_label: string;
  inner_monologue_snippet: string;
  duration_seconds: number;
  fork_available: boolean;
  active_cavity_lemma?: string;
}

export type GenerativeUIWidgetType =
  | 'molecular_active_space_3d'
  | 'quantum_circuit_qir_editor'
  | 'epistemic_manifold_surface'
  | 'lean4_goal_tree_inspector'
  | 'shadow_tomography_radar'
  | 'cryptographic_mandate_card';

export interface GenerativeUIWidget {
  widget_id: string;
  widget_type: GenerativeUIWidgetType;
  title: string;
  summary: string;
  interactive: boolean;
  payload: Record<string, unknown>;
  allowed_actions: Array<{
    action_id: string;
    label: string;
    variant: 'primary' | 'secondary' | 'danger';
    requires_ed25519_signature?: boolean;
  }>;
}

export interface CryptographicMandate {
  mandate_id: string;
  signer_public_key: string;
  session_id: string;
  target_system: string;
  max_spend_usd: number;
  max_qpu_shots: number;
  allowed_backends: string[];
  axiom_whitelist: string[];
  expiration_iso: string;
  signature_hex: string;
  verified: boolean;
}

// -----------------------------------------------------------------------------
// Multimodal Mission Control & Hybrid Routing Types
// -----------------------------------------------------------------------------

export type ModalityType =
  | 'text'
  | 'image'
  | 'molecule_3d'
  | 'circuit_qir'
  | 'spectroscopy'
  | 'audio'
  | 'lean4_ast';

export interface MultimodalItem {
  modality: ModalityType;
  data: string;
  mime_type?: string;
  metadata?: Record<string, unknown>;
}

export interface MultimodalPayload {
  prompt: string;
  system_prompt?: string;
  items?: MultimodalItem[];
  role_hint?: string;
  preferred_model?: string;
  max_tokens?: number;
  temperature?: number;
  spend_budget_usd?: number;
  has_ed25519_mandate?: boolean;
}

export interface RoutingDecision {
  provider: string;
  model: string;
  is_local: boolean;
  air_gap_enforced: boolean;
  estimated_cost_usd: number;
  explanation: string;
  modalities_supported: string[];
  // False = refusal (no model, air-gap block, unfunded cloud). Absent on
  // older daemons — treat missing as routed.
  ok?: boolean;
}

export interface CustomAgentManifest {
  id: string;
  name: string;
  role: string;
  description: string;
  system_prompt: string;
  avatar_emoji: string;
  badge_color: string;
  mode?: 'prompt' | 'pipeline';
  steps?: Array<{ id: string; tool: string; args?: Record<string, unknown>; cost_usd?: number; requires_approval?: boolean }>;
  capabilities: string[];
  modalities: string[];
  preferred_model: string;
  mcp_tools: string[];
  spend_budget_usd: number;
  memory_scopes: string[];
  scopes?: string[];
  created_by?: string | null;
  is_system_agent?: boolean;
  created_at?: string;
  updated_at?: string;
}

export interface WorkflowStep {
  id: string;
  tool: string;
  args?: Record<string, unknown>;
  cost_usd?: number;
  requires_approval?: boolean;
}

export interface WorkflowDefinition {
  name: string;
  trigger?: 'manual' | 'schedule' | 'event';
  version?: number;
  budget_ceiling_usd?: number | null;
  steps: WorkflowStep[];
  on_failure?: WorkflowStep[];
  created_by_agent?: boolean;
  approved?: boolean;
}

export interface WorkflowPlanResponse {
  ok: boolean;
  dry_run: boolean;
  workflow_id: string;
  steps: WorkflowStep[];
  unresolved_references: string[];
  compensations_planned: WorkflowStep[];
  error?: string;
}

/** C8: the ephemeral draft published to the canvas after a dry-run plan. */
export interface WorkflowPlanDraft {
  workflowId: string;
  /** Session that produced the draft; a different session never adopts it. */
  sessionId?: string;
  name: string;
  steps: WorkflowStep[];
  unresolved: string[];
  createdAt: number;
  /** Task ids created from this plan (one per step, plan order). */
  taskIds?: string[];
}

export interface WorkflowRunResponse {
  ok: boolean;
  workflow_id: string;
  steps_completed: number;
  step_records: string[];
  spent_usd: number;
  last_results: Record<string, unknown>;
  compensations: Array<{ id: string; ok: boolean; result?: unknown; error?: string }>;
  error?: string;
}

// -----------------------------------------------------------------------------
// Shared fleet / radar wire types (single source of truth — FleetRadar and
// CognitiveMesh import these instead of redeclaring).
// -----------------------------------------------------------------------------

export interface RadarEndpoint {
  port: number;
  listening: boolean;
  service: string;
  sovereign: boolean;
  is_local_ip: boolean;
}

export interface BackendInfo {
  name: string;
  provider?: string;
  type: string;
  // Null/absent means the daemon did not measure it. Never render a
  // fallback number for these fields.
  qubits?: number | null;
  t1_us?: string | null;
  avg_t1_us?: number | null;
  avg_t2_us?: number | null;
  status: string;
  // Credential dimension (fleet): 'ready' (credential-free sims or token
  // present) vs 'credentialless' (device may be fine — WE lack credentials).
  // Absent on older daemons: treat as unknown, never as ready.
  credential_state?: string;
  // Telemetry provenance (fleet): 'measured' fields were read by the
  // daemon (liveness dial, env presence); 'declared' fields are
  // vendor-catalog placeholders until the live canary proxy lands.
  // Absent on older daemons: treat queue/coherence as unprovenanced.
  telemetry?: string;
  catalog_verified?: string | null;
  queue_depth?: number | null;
  local_queue_depth?: number | null;
  queue_scope?: string | null;
  queue_eta_s?: number | null;
  queue_eta_reason?: string | null;
  queue_source?: string | null;
  queue_fetched_at?: string | null;
  calibration_at?: string | null;
  calibration_age_hours?: number | null;
  calibration_fresh?: boolean | null;
  fidelity_source?: string | null;
  fidelity_version?: string | null;
  cost_per_shot?: number | null;
  jurisdiction?: string | null;
  itar_ear?: string | null;
  credential_env?: string;
  executable_now?: boolean;
  dispatch_ready?: boolean;
  admission_ready?: boolean;
}

// -----------------------------------------------------------------------------
// Hugging Face Model Hub & In-Platform Downloader Types
// -----------------------------------------------------------------------------

export interface HFModelQuantization {
  filename: string;
  size_bytes?: number;
  quant_type: string;
  download_url: string;
}

export interface HFModelSummary {
  id: string;
  author: string;
  downloads: number;
  likes: number;
  pipeline_tag: string;
  tags: string[];
  quantizations: HFModelQuantization[];
  description?: string;
}

export interface HFDownloadTask {
  task_id: string;
  repo_id: string;
  filename: string;
  status: 'pending' | 'downloading' | 'completed' | 'failed' | 'cancelled';
  bytes_downloaded: number;
  total_bytes: number;
  progress_percent: number;
  speed_mb_s: number;
  local_path: string;
  error?: string;
  sha256?: string;
  started_at: number;
  completed_at?: number;
}

