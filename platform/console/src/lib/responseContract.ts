// Response contracts for the live console boundary.
//
// These are intentionally small structural schemas, not a full OpenAPI
// generator: they pin the fields the console reads and reject a payload that
// drifts underneath a typed wrapper. Extra backend fields stay legal. Drift is
// reported once per contract name and never replaces the payload — callers
// keep their existing empty/refused fallbacks.

export type SchemaType = 'object' | 'array' | 'string' | 'number' | 'boolean' | 'union' | 'any';

export interface ResponseSchema {
  type: SchemaType;
  required?: string[];
  properties?: Record<string, ResponseSchema>;
  items?: ResponseSchema;
  nullable?: boolean;
  /** Exactly one member's validation must pass. Used for legacy wire unions. */
  anyOf?: ResponseSchema[];
}

const any: ResponseSchema = { type: 'any' };
const str: ResponseSchema = { type: 'string' };
const num: ResponseSchema = { type: 'number' };
const bool: ResponseSchema = { type: 'boolean' };
const obj = (
  properties: Record<string, ResponseSchema> = {},
  required: string[] = Object.keys(properties),
): ResponseSchema => ({ type: 'object', properties, required });
const arr = (items: ResponseSchema): ResponseSchema => ({ type: 'array', items });
// Canonical job status is a lowercase string. status_code remains an optional
// numeric compatibility field for one release window.
const jobStatus = str;

const proposalSchema = obj(
  {
    id: str,
    session_id: str,
    message_id: str,
    digest: str,
    body: any,
    basis_campaign_rev: num,
    basis_calibration_digest: str,
    status: str,
    launched_job_id: str,
    created_at: str,
  },
  ['id', 'session_id', 'digest', 'body', 'status', 'created_at'],
);

export const RESPONSE_SCHEMAS = {
  'sessions.list': obj({
    sessions: arr(obj({ id: str, title: str, status: str, created_at: str, updated_at: str })),
  }),
  session: obj({
    id: str,
    title: str,
    status: str,
    created_at: str,
    updated_at: str,
  }),
  'approval.inbox': obj({
    session_id: str,
    pending: arr(any),
    deferred: arr(any),
    counts: obj({ pending: num, deferred: num }),
  }),
  'approval.decision': obj({ decision: str, plan: any }),
  'tool_approval.inbox': obj({
    session_id: str,
    pending: arr(any),
    recent: arr(any),
    counts: obj({ pending: num, approved: num, denied: num, used: num, expired: num }),
  }),
  'tool_approval.decision': obj({ approval: any }),
  'agentic.digest': obj({
    session_id: str,
    hours: num,
    entries: arr(any),
    counts: obj({ total: num, accepted: num, notify: num }),
  }),
  'session.agentic': obj({
    session_id: str,
    agentic_enabled: bool,
    agentic_locked: bool,
    stages: obj({ hypothesize: str, plan: str, execute: str, collapse: str }),
    max_act_budget_usd: num,
  }),
  'session.agentic.update': obj({
    agentic_enabled: bool,
    agentic_locked: bool,
    paused_loops: num,
    policy: obj({
      stages: obj({ hypothesize: str, plan: str, execute: str, collapse: str }),
      max_act_budget_usd: num,
      agentic_enabled: bool,
      agentic_locked: bool,
    }),
  }),
  'loops.list': obj({
    loops: arr(obj({ id: str, session_id: str, status: str, step_count: num, max_steps: num })),
  }),
  'events.list': obj({
    events: arr(obj({ id: num, timestamp: str, session_id: str, event_type: str, payload: obj() })),
  }),
  fleet: obj({
    backends: arr(any),
  }),
  access: obj(
    {
      mode: str,
      role: str,
      single_lab: bool,
      single_lab_declared: bool,
      single_lab_mismatch: bool,
      anonymous_chat: bool,
      llm_local: bool,
      llm_active_provider: str,
      llm_active_local: bool,
      cloud_llm_enabled: bool,
      campaign_create: bool,
      auth_required: bool,
      settings_write_allowed: bool,
    },
    ['mode', 'role', 'single_lab', 'anonymous_chat', 'llm_local', 'campaign_create', 'auth_required'],
  ),
  capabilities: obj({
    catalog_digest: str,
    harnesses: arr(str),
    budget: obj(),
    flags: obj(),
    dependency_graph: obj(),
  }, ['catalog_digest', 'harnesses', 'budget', 'flags']),
  skills: obj({
    skills: arr(
      obj({
        name: str,
        description: str,
        role: str,
        tools: arr(str),
        source: str,
        enabled: bool,
      }),
    ),
    faults: arr(obj({ code: str, skill: str, detail: str })),
    limits: obj({ max_skills: num, max_skill_bytes: num, max_description: num }),
  }),
  'skills.toggle': obj({ ok: bool, name: str, enabled: bool }),
  'skills.install': obj({ ok: bool, name: str }),
  'skills.remove': obj({ ok: bool, name: str, removed: bool }),
  'skills.body': obj({ name: str, body: str, sections: arr(str) }),
  'claim.provenance': obj({
    ok: bool,
    claim: any,
    evidence: arr(
      obj(
        {
          claim_id: str,
          kind: str,
          job_id: str,
          result_sha256: str,
          receipt_entry_hash: str,
          source_ref: str,
          created_at: str,
        },
        ['claim_id', 'kind', 'created_at'],
      ),
    ),
    summary: obj({ measured: num, general_knowledge: bool, complete: bool }),
  }),
  'llm.eval.bootstrap': obj({
    ok: bool,
    active: bool,
    run: any,
  }, ['ok']),
  'llm.eval.status': obj({
    role: str,
    provider: str,
    model: str,
    status: str,
    evaluated: num,
    total: num,
    unscored: num,
    evaluated_at: { type: 'string', nullable: true },
    fixtures_sha256: str,
    brier: { type: 'number', nullable: true },
    ece: { type: 'number', nullable: true },
    labels: arr(str),
  }),
  'canvas.layout': obj(),
  'workbench.layout': obj({ session_id: str, revision: num, document: obj() }),
  'workbench.save': obj({ status: str, session_id: str, revision: num }),
  'workbench.view': obj({ session_id: str, view_revision: num, view: obj() }),
  'workbench.view.save': obj({ status: str, session_id: str, view_revision: num }),
  'obligations.open': obj({
    obligations: arr(
      obj(
        {
          id: str,
          subject_kind: str,
          subject_id: str,
          owner: str,
          disposition: str,
          close_ready: bool,
          // Blocking unknowns with their verbatim reasons; older servers omit.
          unknowns_detail: arr(obj({ id: str, description: str })),
          // Waiting facts. Null means "no readable clock", never a substitute.
          created_at: { type: 'string', nullable: true },
          updated_at: { type: 'string', nullable: true },
        },
        ['id', 'subject_kind', 'subject_id', 'owner', 'disposition', 'close_ready'],
      ),
    ),
  }),
  'llm.settings': obj(
    {
      schema_version: num,
      active_provider: str,
      active_model: str,
      air_gapped: bool,
      temperature: num,
      max_tokens: num,
      disable_dsml_fallback: bool,
      revision: num,
      providers: obj(),
      role_assignments: obj(),
      provider_health: obj(),
      model_aliases: obj(),
      role_catalog: arr(
        obj({
          role: str,
          group: str,
          label: str,
          description: str,
        }),
      ),
    },
    ['air_gapped'],
  ),
  'quantum.settings': obj(),
  'quantum.job': obj(),
  'quantum.submit': obj({
    ok: bool,
  }),
  'vault.lease': obj({
    lease_id: str,
    scope: str,
    ttl_seconds: num,
    lease_signature: str,
    issued_at: str,
    expires_at: str,
  }),
  'ledger.verify': obj({
    ok: bool,
  }),
  'lens.request': obj({
    ok: bool,
  }),
  'lens.resolve': obj({
    ok: bool,
  }),
  'lens.history': obj({
    ok: bool,
    operations: arr(any),
  }),
  'lens.status': obj(),
  'vault.latest': obj({
    ok: bool,
  }),
  'vault.calibration': obj({
    ok: bool,
  }),
  'vault.history': obj({
    ok: bool,
    predictions: arr(any),
  }),
  'chat.send': obj({
    user: any,
    assistant: any,
  }),
  'chat.stream.done': obj({
    user: any,
    assistant: any,
  }),
  'tribunal.run': obj({
    tribunal: obj({ turns: arr(any) }),
    assistant_message: any,
  }),
  'chat.launch': obj({
    job: any,
    loop: any,
  }),
  'proposal.mint': obj({ ok: bool, proposal: proposalSchema }),
  'proposals.list': obj({ proposals: arr(proposalSchema), count: num }),
  'loop.parts': obj({ ok: bool, loop_id: str, parts: arr(any), count: num }),
  'loop.steer': obj({ ok: bool, steer: obj({ id: str, loop_id: str, text: str, status: str, created_at: str }) }),
  'loop.steers': obj({ steers: arr(obj({ id: str, loop_id: str, text: str, status: str, created_at: str })) }),
  'loop.steer.update': obj({ ok: bool, steer: obj({ id: str, loop_id: str, text: str, status: str }) }),
  'loop.steer.cancel': obj({ ok: bool, steer_id: str, status: str }),
  'tasks.batch': obj({ tasks: arr(any), count: num }),
  'runAllowances.list': obj({ ok: bool, allowances: arr(any), count: num }),
  'runAllowance.mint': obj({ ok: bool, allowance: any }),
  'runAllowance.revoke': obj({ ok: bool, id: str, status: str }),
  'proposal.dismiss': obj({ ok: bool, id: str, status: str }),
  'autoresearch.harnesses': obj({
    harnesses: arr(any),
    docker_runner: any,
  }),
  'autoresearch.steer': obj({ ok: bool, steer: obj({ id: str, loop_id: str, text: str, status: str, created_at: str }) }),
  'autoresearch.loop': obj({
    id: str,
    session_id: str,
    status: str,
  }),
  'autoresearch.loops': obj({
    loops: arr(any),
  }),
  'autoresearch.step': obj({
    step: any,
    state: any,
  }),
  'metasearch.proposals': obj({
    proposals: arr(any),
  }),
  'codesign.evaluate': obj({
    ok: bool,
    spec_kind: str,
    result: obj(),
  }),
  'codesign.batch': obj({
    ok: bool,
    spec_kind: str,
    frontier: obj(),
    details: arr(any),
  }),
  'codesign.verified': obj({
    total: obj({ toffoli: num }),
  }),
  'codesign.packs': obj({
    ok: bool,
    packs: arr(any),
  }),
  'codesign.families': obj({
    ok: bool,
  }),
  'codesign.rerun': obj({
    ok: bool,
  }),
  'codesign.runs': obj({
    session_id: str,
    runs: arr(any),
  }),
  'llm.models': obj(
    {
      provider: str,
      models: arr(
        obj(
          {
            id: str,
            owned_by: str,
            max_model_len: num,
            context_window: num,
            max_output_tokens: num,
            provider: str,
            is_default: bool,
            capabilities: obj(
              {
                vision: bool,
                tools: bool,
                reasoning: bool,
                structured_output: bool,
                streaming: bool,
              },
              [],
            ),
            priced: bool,
            price_source: str,
            input_per_1k_usd: num,
            output_per_1k_usd: num,
            cached_input_per_1k_usd: num,
            cache_write_per_1k_usd: num,
          },
          ['id'],
        ),
      ),
      error: str,
    },
    ['models'],
  ),
  'hf.search': obj({
    models: arr(any),
  }),
  'hf.downloads': obj({
    downloads: arr(any),
  }),
  'hf.details': obj({
    model: any,
  }),
  'hf.download': obj({
    task: any,
  }),
  'auth.login': obj({ ok: bool, tenant_id: str, pubkey_fp: str }),
  'auth.sessions': obj({ sessions: arr(any) }),
  'agent.one': obj({ agent: any }),
  lab: obj({ id: str, display_name: str, status: str }),
  'session.create': obj({ id: str, title: str, status: str, created_at: str, updated_at: str }),
  abort: obj({ aborted_count: num, abort_receipt: str }),
  discovery: obj(),
  campaign: obj({ session_id: str, quantum_factors: obj(), classical_anchor: obj(), trajectory: arr(any), updated_at: str }),
  epistemics: obj(),
  fidelity: obj({ device_name: str, predicted_fidelity: num, measured_clifford: num, probe_run: bool, decision: str, reason: str, recommended_action: str }, ['device_name', 'decision', 'reason', 'recommended_action']),
  admet: obj({ molecular_weight: num, clogp: num, tpsa: num }),
  'ledger.append': obj({ ok: bool, record_hash: any }),
  'memory.retain': obj({ id: str, bank: str, importance: num }),
  'mandate.sign': obj({ mandate: any, public_key: str, verified: bool }),
  'mandate.verify': obj({ valid: bool }),
  'tribunal.resume': obj({ tribunal: any, assistant_message: any }),
  'mesh.route': obj({ decision: any }),
  literature: obj({ records: arr(any), cached: bool }),
  'llm.test': obj(
    {
      success: bool,
      provider: str,
      wire: str,
      reply: str,
      model: str,
      duration_ms: num,
      gen_tok_per_sec: num,
      prompt_tok_per_sec: num,
      attempt_count: num,
      cost_usd: num,
      error: str,
    },
    ['success'],
  ),
  'lens.asset': obj({ ok: bool }),
  'prediction.evaluate': obj({ ok: bool }),
  'prediction.seal': obj({ ok: bool }),
  'prediction.assert': obj({ ok: bool }),
  'messages.clear': obj({ deleted: num }),
  'chat.regenerate': obj({ assistant: any }),
  'chat.rewrite': obj({ message: any }),
  'messages.list': obj({
    messages: arr(obj({ id: str, role: str, content: str })),
  }),
  'jobs.list': obj({
    total: num,
    jobs: arr(
      obj(
        {
          id: str,
          session_id: str,
          status: jobStatus,
          status_code: num,
          job_type: str,
          params_json: any,
          result_json: any,
          created_at: str,
          completed_at: str,
          compiler_used: str,
          fallback_estimate: bool,
          need: obj({ kind: str, target: str, reason: str, past: bool }, ['kind', 'reason']),
        },
        ['id', 'session_id', 'status', 'job_type', 'params_json', 'created_at'],
      ),
    ),
  }),
  job: obj({
    job: obj(
      {
        id: str,
        session_id: str,
        status: jobStatus,
        status_code: num,
        job_type: str,
        params_json: any,
        result_json: any,
        created_at: str,
        completed_at: str,
        compiler_used: str,
        fallback_estimate: bool,
        need: obj({ kind: str, target: str, reason: str, past: bool }, ['kind', 'reason']),
      },
      ['id', 'session_id', 'status', 'job_type', 'params_json', 'created_at'],
    ),
  }),
  radar: obj({
    radar_endpoints: arr(any),
  }),
  'notebooks.list': obj({
    notebooks: arr(any),
  }),
  'agents.system': obj({
    roles: arr(obj({ role: str, description: str })),
  }),
  'agents.custom': obj({
    agents: arr(any),
  }),
  'labs.list': obj({
    tenants: arr(any),
  }),
  'obligations.close': obj({
    ok: bool,
    id: str,
    closed: bool,
    reasons: arr(str),
    already_closed: bool,
  }, ['ok']),
  'quantum.cancel': obj({
    ok: bool,
    job_id: str,
    status: str,
    provider_recall_attempted: bool,
    provider_recall_status: str,
  }, ['ok']),
  'agents.custom.delete': obj({
    ok: bool,
    agent_id: str,
  }),
  'metasearch.change': obj({
    success: bool,
    proposal: any,
    message: str,
  }, ['success']),
  'settings.update': obj({
    status: str,
    changed: bool,
    settings: any,
  }, ['status', 'settings']),
  'canvas.saved': obj({
    status: str,
    session_id: str,
  }),
  'chat.feedback': obj(
    {
      recorded: bool,
      message_id: str,
      vote: str,
      previous: str,
      cleared: bool,
    },
    ['recorded', 'message_id', 'vote'],
  ),
  'notifications.list': obj({
    session_id: str,
    notifications: arr(
      obj(
        {
          key: str,
          kind: str,
          severity: str,
          source: str,
          message: str,
          action: str,
          created_at: str,
          read_at: str,
          resolved_at: str,
        },
        ['key', 'kind', 'severity', 'source', 'message', 'created_at'],
      ),
    ),
    unread: num,
    preferences: obj({ quiet: bool, muted_kinds: arr(str), updated_at: str }),
    generated_at: str,
  }),
  'notifications.state': obj({ ok: bool, updated: num }),
  'notifications.preferences': obj({
    ok: bool,
    preferences: obj({ quiet: bool, muted_kinds: arr(str), updated_at: str }),
  }),
  'chat.feedback.list': obj({
    feedback: arr(
      obj({
        message_id: str,
        session_id: str,
        vote: str,
        reason: str,
        actor: str,
        created_at: str,
        updated_at: str,
      }),
    ),
  }),
  'loop.action': obj({
    loop_id: str,
    action: str,
    status: str,
  }),
  'hf.cancel': obj({
    ok: bool,
    task_id: str,
    status: str,
  }),
  'hf.delete': obj({
    ok: bool,
    task_id: str,
    status: str,
  }),
  'vault.lease.revoke': obj({
    lease_id: str,
    revoked: bool,
  }),
  'quantum.canary': obj({
    ok: bool,
    results: any,
    cached: bool,
    cache_ttl_seconds: num,
  }, ['ok']),
  'tenant.write': obj({
    id: str,
    display_name: str,
    autonomy_level: str,
    status: str,
    aborted_jobs_count: num,
  }, ['id']),
  'session.refund': obj({
    id: str,
    current_spend_usd: num,
  }, ['id']),
  'auth.action': obj({
    ok: bool,
  }),
  'session.delete': obj(
    {
      deleted: bool,
      session_id: str,
      // recorded: audit receipt appended; failed: rows deleted but receipt did not seal.
      receipt: str,
      receipt_error: str,
    },
    ['deleted', 'session_id'],
  ),
  'tenant.grant': obj({
    grant_id: str,
    source_tenant: str,
    target_tenant: str,
    scopes: arr(str),
    expiry: str,
    grantor_pubkey_hex: str,
    signature_hex: str,
    revoked: bool,
  }, ['grant_id']),
  'tenant.grant.revoke': obj({
    ok: bool,
    grant_id: str,
  }),
  'codesign.budget': obj({
    ok: bool,
    rows: arr(any),
    union_bound: num,
  }),
  'session.export': obj({}),
  'session.import': obj({
    session_id: str,
    manifest_version: num,
    replayed: bool,
    manifest: any,
  }, ['session_id']),
  'ledger.export.document': obj({
    ok: bool,
    session_id: str,
    events: arr(any),
    markdown: str,
  }, ['ok', 'session_id']),
  'task': obj({
    id: str,
    session_id: str,
    title: str,
    status: str,
    source_domain: str,
    source_id: str,
    created_at: str,
    updated_at: str,
  }),
  'tasks.list': obj({
    tasks: arr(obj({ id: str, session_id: str, title: str, status: str, created_at: str, updated_at: str })),
  }),
  'cost.summary': obj({
    cap_usd: num,
    spent_usd: num,
    remaining_usd: { ...num, nullable: true },
    active_provider: str,
    currency: str,
  }),
  'memory.recall': obj({
    snippets: arr(any),
    tenant: str,
  }),
  'workflow.plan': obj({
    ok: bool,
    dry_run: bool,
    workflow_id: str,
    steps: arr(any),
    unresolved_references: arr(any),
    compensations_planned: arr(any),
  }),
  'workflow.approval': obj({
    ok: bool,
    approval_token: str,
    workflow_sha256: str,
    expires_at: str,
  }),
  'workflow.run': obj({
    ok: bool,
    workflow_id: str,
    steps_completed: num,
    step_records: arr(any),
    spent_usd: num,
    last_results: obj(),
    compensations: arr(any),
  }),
  'qir.compile': obj({
    num_qubits: num,
    depth: num,
    gate_count: num,
    t_count: num,
    qir_profile: str,
  }),
  'session.context': obj({
    session_id: str,
    turns: num,
    turn_cap: num,
    history_chars: num,
    history_chars_cap: num,
    would_drop: num,
    pressure_pct: num,
    prompt_tokens: num,
    completion_tokens: num,
  }),
  'auth.challenge': obj({
    nonce: str,
    message: str,
    expires_at: str,
  }),
  'auth.whoami': obj({
    authenticated: bool,
  }),
  'experiment.submit': obj({
    job: any,
  }),
  'experiments.kinds': obj({
    schema: str,
    count: num,
    result_schema_version: str,
    result_schema_resource: str,
    result_envelope: obj({
      required: arr(str),
      recommended_common: arr(str),
      notes: str,
    }),
    units: obj({ energy: str, energy_note: str, delta: str }),
    kinds: arr(any),
  }, ['schema', 'count', 'kinds']),
  'experiment.export': obj({
    ok: bool,
    payload: obj({
      export_version: str,
      session_id: str,
      exported_at: str,
      campaign: any,
      jobs: arr(any),
    }),
    envelope: obj({
      algorithm: str,
      domain: str,
      payload_sha256: str,
      signed: bool,
      signature: str,
      signer_pubkey: str,
      note: str,
    }),
  }),
  'session.rocrate': obj({
    session_id: str,
    ro_crate_profile: str,
    ro_crate: obj(),
    prov_json: obj(),
    credit: obj(),
  }),
  'discovery.plan': obj({
    ok: bool,
    goal: str,
    planned_by: str,
    steps: arr(obj({ kind: str, spec: obj() })),
  }),
  'discovery.run': obj({
    ok: bool,
    protocol_id: str,
    goal: str,
    planned_by: str,
    steps_requested: num,
    steps_completed: num,
    steps_failed: num,
    measured_results: num,
    claimable_results: num,
    stopped_on_failure: bool,
    results: arr(any),
  }),
  'fleet.calibration': obj({
    ok: bool,
    queue: any,
    error: str,
  }, ['ok']),
  'hardware.prepare': obj({
    binding: str,
    spec: obj(),
  }),
  'hardware.launch': obj({
    job: any,
  }),
  'claims.page': obj({
    claims: arr(any),
    offset: num,
    limit: num,
    next_offset: num,
    has_more: bool,
  }),
  'claims.reviews': obj({
    reviews: arr(any),
  }),
  'claims.review': obj({
    review: any,
  }),
  'manuscripts.list': obj({
    manuscripts: arr(obj({
      id: str,
      title: str,
      state: str,
      content_hash: str,
      created_at: str,
      updated_at: str,
    })),
  }),
  'manuscripts.detail': obj({
    manuscript: obj({
      id: str,
      session_id: str,
      title: str,
      abstract: str,
      state: str,
      content_hash: str,
      sections: arr(any),
      citations: arr(any),
      artifacts: arr(any),
      review: any,
      signoff: any,
      created_at: str,
      updated_at: str,
    }),
    reviews: arr(any),
    annotations: arr(any),
    open_annotations: num,
  }),
  'manuscripts.create': obj({
    manuscript: any,
    reviews: arr(any),
  }),
  'manuscripts.build': obj({
    manuscript: any,
    reviews: arr(any),
  }),
  'manuscripts.review': obj({
    manuscript: any,
    reviews: arr(any),
  }),
  'manuscripts.signoff': obj({
    manuscript: any,
    reviews: arr(any),
  }),
  'manuscripts.deposit': obj({
    ok: bool,
    manifest: any,
  }),
  'manuscripts.depositValidate': obj(
    {
      ok: bool,
      valid: bool,
      dry_run: bool,
      schema: str,
      datacite_rules: str,
      source: str,
      manuscript_id: str,
      session_id: str,
      metadata: obj(),
      errors: arr(obj({ field: str, code: str, message: str })),
      warnings: arr(str),
      error_count: num,
      warning_count: num,
    },
    ['ok', 'valid', 'dry_run', 'schema', 'errors', 'warnings'],
  ),
  'manuscripts.depositExecute': obj(
    {
      ok: bool,
      state: str,
      replayed: bool,
      already_published: bool,
      manuscript_id: str,
      content_hash: str,
      deposit_id: str,
      doi: any,
      record_url: str,
      sandbox: bool,
      ledger_receipt: str,
      no_new_upload: bool,
      error: str,
      message: str,
    },
    ['ok'],
  ),
  'manuscripts.annotations': obj({
    annotations: arr(any),
  }),
  'manuscripts.annotation': obj({
    annotation: any,
  }),
  'quantum.backends': obj({
    backends: arr(
      obj(
        {
          provider: str,
          display_name: str,
          modality: str,
          device: str,
          credential_state: str,
          telemetry: str,
          executable_now: bool,
          dispatch_ready: bool,
          admission_ready: bool,
          calibration_fresh: bool,
          integration_status: str,
        },
        ['provider', 'display_name', 'modality', 'device', 'credential_state', 'telemetry', 'executable_now'],
      ),
    ),
  }),
  'llm.verify': obj(
    {
      verification: obj(
        {
          ok: bool,
          provider: str,
          wire: str,
          key_status: str,
          fault: str,
          error: str,
          latency_ms: num,
          models: arr(
            obj(
              {
                id: str,
                owned_by: str,
                max_model_len: num,
                context_window: num,
                max_output_tokens: num,
                provider: str,
                is_default: bool,
                capabilities: obj(
                  {
                    vision: bool,
                    tools: bool,
                    reasoning: bool,
                    structured_output: bool,
                    streaming: bool,
                  },
                  [],
                ),
                priced: bool,
                price_source: str,
                input_per_1k_usd: num,
                output_per_1k_usd: num,
                cached_input_per_1k_usd: num,
                cache_write_per_1k_usd: num,
              },
              ['id'],
            ),
          ),
          check_generation: num,
        },
        ['ok', 'provider', 'wire', 'key_status', 'latency_ms', 'models', 'check_generation'],
      ),
      settings: obj(
        {
          schema_version: num,
          active_provider: str,
          active_model: str,
          air_gapped: bool,
          providers: obj(),
          role_assignments: obj(),
        },
        ['air_gapped', 'providers', 'role_assignments'],
      ),
    },
    ['verification'],
  ),
  'llm.discover': obj(
    {
      servers: arr(
        obj(
          {
            provider: str,
            name: str,
            wire: str,
            base_url: str,
            port: num,
            models: arr(str),
            context_window: num,
            context_warning: str,
            source: str,
          },
          ['provider', 'name', 'wire', 'base_url', 'port', 'models', 'source'],
        ),
      ),
      ports_scanned: arr(num),
      probes: arr(
        obj(
          {
            host: str,
            port: num,
            source: str,
            reachable: bool,
            http_status: num,
            reason: str,
          },
          ['host', 'port', 'source', 'reachable'],
        ),
      ),
      checked_at: str,
    },
    ['servers', 'ports_scanned', 'checked_at'],
  ),
  'llm.key.delete': obj(
    {
      status: str,
      provider: str,
      ok: bool,
      settings: obj(
        {
          schema_version: num,
          active_provider: str,
          active_model: str,
          air_gapped: bool,
          providers: obj(),
          role_assignments: obj(),
        },
        ['air_gapped', 'providers', 'role_assignments'],
      ),
    },
    ['settings'],
  ),
  'manuscripts.detachedSignature': obj({
    schema: str,
    manuscript_id: str,
    session_id: str,
    manifest: obj(),
    manifest_sha256: str,
    signature_algorithm: str,
    signature_domain: str,
    signature: obj(),
    signer_ed25519_pubkey_hex: str,
    signer_mldsa65_pubkey_hex: str,
    kid: str,
    signed: bool,
    trusted_signer: bool,
  }, ['schema', 'manifest_sha256', 'signed']),
  'manuscripts.signatureVerification': obj({
    ok: bool,
    verified: bool,
    signature_verified: bool,
    files_verified: bool,
    manifest_sha256: str,
    signature_domain: str,
    kid: str,
    signer_ed25519_pubkey_hex: str,
    signer_mldsa65_pubkey_hex: str,
    trusted_signer: bool,
    errors: arr(any),
  }, ['ok', 'verified']),
  'manuscripts.verify': obj({ report: any, status: str }, ['status']),
  'manuscripts.completeness': obj({
    manuscript_id: str,
    session_id: str,
    completeness: any,
  }),
  'manuscripts.diff': obj({
    manuscript_id: str,
    against_id: str,
    title_changed: bool,
    abstract_changed: bool,
    hash_changed: bool,
    sections_changed: num,
    sections: arr(any),
  }),
  'manuscripts.delete': obj({ ok: bool, deleted: str }, ['ok']),
  'manuscripts.export': obj({
    manuscript_id: str,
    session_id: str,
    content_hash: str,
    artifact_hashes: any,
    ro_crate_profile: str,
    ro_crate: any,
    prov_json: any,
    credit: any,
  }),
  'formal.list': obj({
    session_id: str,
    verifications: arr(obj({
      id: num,
      event_id: num,
      event_type: str,
      timestamp: str,
      payload: any,
    }, [])),
  }, ['verifications']),
  'formal.record': obj({ ok: bool, proof_hash: any, event_id: num, entry_hash: str }, ['ok']),
  'hypotheses.list': obj({ hypotheses: arr(any) }),
  'hypotheses.generate': obj({ hypotheses: arr(any), llm: any }, ['hypotheses']),
  'hypotheses.tournament': obj(
    { hypotheses: arr(any), ranked: arr(any), judge: str, matches: num, rounds: num, meta_review: str },
    [],
  ),
  'hypotheses.status': obj({ ok: bool, id: str, status: str }),
  'hypotheses.collapse': obj({ ok: bool, hypothesis: any, claim: any }, ['ok']),
  'plans.list': obj({ plans: arr(any) }),
  'plans.create': obj({ plan: any }),
  'plans.status': obj({ ok: bool, id: str, status: str }),
  'plans.execute': obj({ ok: bool, plan: any, job_id: str, status: str }, []),
  'research_graph.detail': obj({ session_id: str, nodes: arr(any), edges: arr(any) }, ['session_id']),
  'lab_knowledge.list': obj({ tenant_id: str, entries: arr(any) }),
  'lab_knowledge.create': obj({ ok: bool, entry: any }),
  'lab_knowledge.retract': obj({ ok: bool, entry: any }),
  'autonomy.policy': obj({ policy: any, source: str }, ['policy']),
  'autonomy.halt': obj({ policy: any, cancelled_jobs: num, paused_loops: num }, ['policy']),
  'autonomy.history': obj({ session_id: str, entries: arr(any) }),
  'autonomy.rollback': obj({ policy: any, source_event_id: num }, ['policy']),
  'receipts.list': obj({ session_id: str, receipts: arr(any) }),
  'receipts.undo': obj({ ok: bool, target_id: any, action: str }, ['ok', 'action']),
  'sessions.update': obj({ id: str, title: str, tenant_id: str, status: str, spend_limit_usd: num }, ['id', 'title']),
  'grants.list': obj({ grants: arr(any) }),
  'vault.leases.list': obj({ leases: arr(any) }),
  'ops.science': obj({}, []),
  'tenants.agentic_default': obj({ tenant_id: str, enabled: any, source: str }, ['tenant_id', 'source']),
  'memory.retract': obj({ ok: bool, id: str, retracted: bool }),
  'loops.settle': obj({ settled: arr(str), session_id: str }),
  // M1: Authoritative QEC runs, have-we-tried, campaign notebook & report linter
  'qec.runs.list': obj({ ok: bool, count: num, runs: arr(any) }),
  'qec.run.record': obj({ ok: bool, run: any }),
  'qec.proof_tools': obj({
    ok: bool, schema: str, solver_available: bool, checker_available: bool,
    proof_verification_available: bool, solver: any, checker: any,
    status: str, required: arr(str), missing: arr(str), remediation: str, error: str,
  }, ['ok', 'solver_available', 'checker_available', 'proof_verification_available']),
  'qec.run.card': obj({ ok: bool, card: any }, ['ok', 'card']),
  'qec.run.verify_proof': obj({ ok: bool, run_id: str, proof_verified: bool, status: str, proof_sha256: any, audit_record_id: str, audit_record_hash: str, audit_event_id: num }, ['ok', 'run_id', 'proof_verified', 'status']),
  'qec.have_we_tried': obj({ ok: bool, result: any }),
  'qec.notebook.list': obj({ ok: bool, campaign_id: str, entries: arr(any) }),
  'qec.notebook.append': obj({ ok: bool, entry: any }),
  'qec.report_lint': obj({ ok: bool, claims_checked: num, violation_count: num, violations: any, warnings: arr(str), ignored_numeric_lines: num, parsed_claims: arr(any), suggestions: arr(any) }, ['ok', 'claims_checked', 'violation_count']),
  // M2: Live context compaction & restart drill
  'context.restart_drill': obj({ ok: bool, report: any }),
  // M3: Bitemporal lab claims, scientific disputes & lesson lifecycle
  'qec.claims.list': obj({ ok: bool, count: num, claims: arr(any) }),
  'qec.claims.record': obj({ ok: bool, result: any }),
  'qec.disputes.list': obj({ ok: bool, count: num, disputes: arr(any) }),
  'qec.disputes.resolve': obj({ ok: bool, dispute_id: str, status: str }),
  'memory.lessons_reconcile': obj({ ok: bool, tenant: str, retired: any, promoted: any }, ['ok', 'tenant']),
  // M4: Typed Blackboard, durable leased task queue & blinded coordinator cycle
  'lab.board.list': obj({ ok: bool, count: num, messages: arr(any) }),
  'lab.board.post': obj({ ok: bool, message: any }),
  'lab.tasks.list': obj({ ok: bool, count: num, tasks: arr(any) }),
  'lab.tasks.enqueue': obj({ ok: bool, task: any }),
  'lab.tasks.lease': obj({ ok: bool, task: any }, ['ok']),
  'lab.cycle': obj({ ok: bool, report: any }),
  // Q4 / Two-Speed Gate-7 Discovery Claims
  'discovery_claims.list': obj({ claims: arr(any) }, ['claims']),
  'discovery_claims.create': obj({ claim: any }, ['claim']),
  'discovery_claims.sign': obj({ claim: any }, ['claim']),
  'discovery_claims.reverify': obj({ results: arr(any) }, ['results']),
  // Wave 4 contracts: QEC spool ingest, Missions, Research Evidence & Lacuna
  'qec.spool.ingest': obj({ ok: bool, receipt: any }, ['ok']),
  'missions.list': obj({ session_id: str, missions: arr(any) }, ['missions']),
  'missions.save': obj({ ok: bool, mission_id: str }, ['ok', 'mission_id']),
  'missions.action': obj({ ok: bool, mission_id: str, status: str }, ['ok']),
  'missions.report': obj({ mission_id: str, status: str, report: any, steps: arr(any), checkpoints: arr(any) }, ['report']),
  'research.capabilities': obj({ go: arr(any), python: arr(any) }, ['go']),
  'research.run': obj({
    pra_receipt: obj({
      schema: str,
      receipt_id: str,
      session_id: str,
      request_id: str,
      kind: str,
      input_sha256: str,
      result_sha256: str,
      replay_sha256: str,
      replay_verified: bool,
      ledger_event_id: num,
      ledger_entry_hash: str,
      receipt_url: str,
      authority: str,
      limitations: str,
    }),
  }, []),
  'research.lacuna': obj({ query: str, source: str, results: arr(any) }, ['results']),
  // PC-8: Persisted session bibliography
  'bibliography.list': obj({ ok: bool, session_id: str, count: num, entries: arr(any) }, ['ok', 'entries']),
  'bibliography.save': obj({
    ok: bool,
    entry: any,
    imported: num,
    count: num,
    entries: arr(any),
    total: num,
  }, ['ok']),
  'bibliography.delete': obj({ ok: bool, entry_id: str, deleted: bool }, ['ok', 'deleted']),
  // E-12 / K-07: Job annotations & background lab worker health
  'jobs.annotations.list': obj({ annotations: arr(any) }, ['annotations']),
  'jobs.annotations.create': obj({ annotation: any }, ['annotation']),
  'ops.lab_worker': obj({
    ok: bool,
    worker_id: str,
    executors: arr(str),
    counts: any,
    queued_by_type: any,
    unsupported_queued: num,
    oldest_queued_age_s: num,
  }, ['ok']),
  // Hardware status & zero-spend preflight, lab member CRUD, HF activation,
  // tool observations, lab-claim status transitions, and BibTeX bulk import.
  'quantum.ibm.status': obj({
    ok: bool,
    configured: bool,
    plan: str,
    credential_state: str,
    error: str,
    account: any,
    usage: any,
    backends: arr(any),
  }, ['ok']),
  'experiments.hardware.preflight': obj({
    success: bool,
    dry_run: bool,
    backend: str,
    num_circuits: num,
    shots: num,
    isa_two_qubit_gates: num,
    isa_depth: num,
    physical_layout: arr(num),
    estimated_seconds: num,
    estimated_usd: num,
  }, []),
  'hf.downloads.activate': obj({
    ok: bool,
    task_id: str,
    activated: bool,
    runtime: str,
  }, []),
  'lab_members.list': obj({
    ok: bool,
    tenant_id: str,
    members: arr(any),
  }, []),
  'lab_members.add': obj({
    ok: bool,
    member: any,
  }, []),
  'lab_members.revoke': obj({
    ok: bool,
    member: any,
  }, []),
  'qec.claims.status': obj({
    ok: bool,
    claim: any,
  }, ['claim']),
  'observations.detail': obj({
    ok: bool,
    session_id: str,
    observation_id: str,
    tool: str,
    data: any,
  }, []),
  // Chemistry HTTP operations (2026-12-20 audit L-07): schemas for every route
  // in platform/contracts/chemistry-openapi-operations-v1.json.
  'chemistry.anchor': obj({
    ok: bool,
    anchor_computed: bool,
    molecule: str,
    basis: str,
    bond_distance_angstrom: num,
    method: str,
    rhf_hartree: { ...num, nullable: true },
    fci_hartree: { ...num, nullable: true },
    fci_exact_energy: { ...num, nullable: true },
    rhf_energy_hartree: { ...num, nullable: true },
    fci_exact_energy_hartree: { ...num, nullable: true },
    limitations: str,
  }, ['ok']),
  'chemistry.export': obj({
    success: bool,
    kind: str,
    format: str,
    format_version: str,
    content: str,
    content_sha256: str,
    size_bytes: num,
    artifact: any,
    parsed: any,
    export: any,
    method: str,
    measured: bool,
    hardware: bool,
    claimable: bool,
    evidence_class: str,
    limitations: str,
    error: str,
    error_code: str,
  }, ['success']),
  'chemistry.artifact': obj({
    success: bool,
    kind: str,
    sha256: str,
    size_bytes: num,
    content_b64: str,
    error: str,
    error_code: str,
  }, ['success']),
  'chemistry.bundle': obj({
    success: bool,
    kind: str,
    manifest_hash: str,
    entry_count: num,
    total_bytes: num,
    artifacts: arr(any),
    verified: bool,
    error: str,
    error_code: str,
  }, ['success']),
  'chemistry.cost': obj({
    success: bool,
    kind: str,
    estimated: any,
    cheaper_estimate: str,
    break_even_qpu_usd_per_second: { ...num, nullable: true },
    classical: any,
    quantum: any,
    assumptions: arr(any),
    limitations: str,
    error: str,
    error_code: str,
  }, ['success']),
  'chemistry.protocolCheck': obj({
    success: bool,
    kind: str,
    ok: bool,
    consistent: bool,
    allowed: bool,
    error_code: { ...str, nullable: true },
    error: str,
    expected_policy_hash: str,
    policy_hashes: arr(any),
    protocol_diff: any,
  }, ['success', 'ok', 'consistent', 'allowed']),
  'chemistry.mlip': obj({
    success: bool,
    ok: bool,
    kind: str,
    model: str,
    model_hash: str,
    training_count: num,
    predictions: arr(any),
    quantum_kernel: any,
    advisory_only: bool,
    anchored: bool,
    measured: bool,
    hardware: bool,
    claimable: bool,
    limitations: str,
    error: str,
    error_code: str,
  }, ['success', 'ok']),
  'chemistry.workerBatch': obj({
    success: bool,
    ok: bool,
    kind: str,
    batch_status: str,
    worker_mode: str,
    distributed: bool,
    count: num,
    ok_count: num,
    failed_count: num,
    results: arr(any),
    operation: str,
    energy_hartree: num,
    dim: num,
    iterations: num,
    exact_full_spectrum: bool,
    residual_norm: num,
    error: str,
    error_code: str,
  }, ['success']),
  'chemistry.publicationBuild': obj({
    success: bool,
    kind: str,
    bundle: any,
    bundle_sha256: str,
    signed: bool,
    verified: bool,
    self_verified: bool,
    signature_verified: bool,
    verification_note: str,
    error: str,
    error_code: str,
  }, ['success']),
  'chemistry.publicationVerify': obj({
    success: bool,
    kind: str,
    ok: bool,
    verified: bool,
    self_verified: bool,
    signature_verified: bool,
    bundle_verified: bool,
    errors: arr(any),
    schema: str,
    signed: bool,
    bundle_sha256: str,
    error_code: { ...str, nullable: true },
    error: str,
  }, ['success']),
  'chemistry.publicationSign': obj({
    success: bool,
    kind: str,
    signed: bool,
    bundle: any,
    signed_bundle: any,
    bundle_sha256: str,
    verified: bool,
    self_verified: bool,
    signature_domain: str,
    signature: any,
    signer_ed25519_pubkey_hex: str,
    signer_mldsa65_pubkey_hex: str,
    kid: str,
    ledger_event_id: num,
    signature_verified: bool,
    measured: bool,
    hardware: bool,
    claimable: bool,
    evidence_class: str,
    limitations: str,
    error: str,
    error_code: str,
  }, ['success']),
  'chemistry.solver': obj({
    success: bool,
    kind: str,
    ok: bool,
    schema_version: str,
    evidence_class: str,
    measured: bool,
    simulated: bool,
    hardware: bool,
    claimable: bool,
    provenance_schema: str,
    deterministic_result_sha256: str,
    problem_hash: str,
    environment_hash: str,
    active_space_policy_hash: str,
    artifact_manifest_hash: str,
    artifact_manifest: arr(any),
    limitations: str,
    error: str,
    error_code: str,
    allowed: bool,
    verdict: str,
    blockers: arr(any),
    checks: any,
    circuit: any,
  }, ['success']),
  // Server-only HTTP routes documented in
  // platform/contracts/server-openapi-operations-v1.json (2026-12-20 audit
  // L-07 route coverage gate). Console does not call these directly, but
  // OpenAPI must document every registered route.
  'provenance.records': obj({
    ok: bool,
    record_id: str,
    record_hash: str,
    content_hash: str,
    chain_ok: bool,
    label: str,
    kind: str,
    count: num,
    returned: num,
    offset: num,
    limit: num,
    truncated: bool,
    records: arr(any),
    authoritative_plane: str,
  }, ['ok']),
  'system.health': obj({
    status: str,
    service: str,
    version: str,
    timestamp: str,
    commit: str,
    built_at: str,
    disk_level: str,
    disk_avail_bytes: str,
    disk_reason: str,
  }, ['status']),
  'system.ready': obj({
    ready: bool,
    degraded_capabilities: arr(any),
  }, ['ready']),
  'literature.map.status': obj({
    lacuna_enabled: bool,
    lacuna_available: bool,
    lacuna_env_opt_in: bool,
    air_gapped: bool,
    disabled_reason: str,
    enablement_steps: arr(str),
    offline_mode: bool,
    offline_cache_enabled: bool,
    fixture_configured: bool,
    cache_available: bool,
    cache_path: str,
    sidecar_discovery: obj(),
    default_posture: str,
    lacuna_default_posture: str,
    redaction_active: bool,
    grounding_redaction_active: bool,
    grounding_air_gap_enforced: bool,
    cache_ttl_hours: num,
    cache_strategy: str,
    quantum_rerank: bool,
    bridge_connected: bool,
    grounding_sources: arr(str),
    alien_sampler_ready: bool,
    mcp_literature_tools: num,
    mcp_literature_tools_source: str,
  }, ['lacuna_enabled', 'air_gapped']),
  'sampler.propose': obj({
    tenant_id: str,
    atom_count: num,
    document_count: num,
    beta: num,
    atoms: arr(any),
    proposals: arr(any),
    vendi_diversity: num,
    corpus_vendi_diversity: num,
    unique_document_ratio: num,
    mean_cognitive_availability: num,
    mode_collapse_warning: bool,
    mode_collapse_reasons: arr(str),
  }, ['tenant_id', 'atoms', 'proposals']),
  'campaign.flight_recorder': obj({
    ok: bool,
    session_id: str,
    tenant_id: str,
    terminal_verdict: str,
    spent_usd: num,
    spend_limit_usd: num,
    duration_seconds: num,
    step_count: num,
    total_events: num,
    limit: num,
    offset: num,
    event_type: str,
    has_more: bool,
    stop_reason: str,
    last_claims: arr(any),
    recent_events: arr(any),
    campaign_state: any,
    domain_best: any,
  }, ['ok', 'session_id', 'terminal_verdict']),
  'proposal.detail': obj({
    ok: bool,
    proposal: any,
  }, ['ok', 'proposal']),
  'job.direct': obj({
    id: str,
    session_id: str,
    status: str,
    status_code: num,
    job_type: str,
    params_json: any,
    result_json: any,
    created_at: str,
    completed_at: str,
    compiler_used: str,
    fallback_estimate: bool,
    mandate_ref: str,
    request_id: str,
    need: any,
    error: str,
  }, ['id', 'session_id', 'status']),
  'job.cancel': obj({
    job_id: str,
    cancelled: bool,
    already_terminal: bool,
    job: any,
  }, ['job_id', 'cancelled']),
  'job.resolve': obj({
    status: str,
    job: any,
  }, ['status', 'job']),
  'loop.register': obj({
    id: str,
    session_id: str,
    status: str,
    step_count: num,
    max_steps: num,
  }, ['id', 'session_id', 'status']),
  'memory.consolidate': obj({
    moved: any,
    count: num,
  }, ['count']),
  'crypto.audit.create': obj({
    ok: bool,
    dedup: bool,
    report: any,
    ledger_event: num,
  }, ['ok']),
  'harnesses.list': obj({
    harnesses: arr(any),
  }, ['harnesses']),
  'missions.schemas': obj({
    schemas: obj(),
    domains: arr(str),
    lifecycle: obj({
      schema: str,
      initial_state: str,
      states: arr(str),
      terminal_states: arr(str),
      actions: arr(str),
      transitions: obj(),
      transition_matrix: obj(),
      endpoints: obj(),
      lease: obj({
        owner_field: str,
        expiry_field: str,
        checkpoint_field: str,
        ttl_seconds: num,
        renewal: str,
        stale_lease_reclaim: str,
        terminal_release: str,
      }),
      autonomy: obj({ execute_stage: arr(str), note: str }),
    }),
    lab_task_lifecycle: obj({
      schema: str,
      states: arr(str),
      initial_state: str,
      terminal_states: arr(str),
      endpoints: obj(),
      lease: obj(),
    }),
    qec_external_import: obj({
      schema: str,
      default_posture: str,
      env_escape_hatch: str,
      quarantine_field: str,
      quarantine_value: str,
      provenance_tier: str,
      normal_path: str,
      remediation: str,
      response_fields: arr(str),
    }),
  }, ['schemas', 'domains', 'lifecycle']),
  'llm.route': obj({
    role: str,
    model: str,
    provider: str,
    score: num,
    reason: str,
    candidates: arr(any),
  }, ['role', 'model', 'provider']),
  'a2a.rpc': obj({
    jsonrpc: str,
    id: any,
    result: any,
    error: any,
  }, ['jsonrpc']),
  'a2a.challenge': obj({
    scheme: str,
    network: str,
    token: str,
    amount: str,
    recipient: str,
    nonce: str,
    expires_at: str,
  }, []),
  'agent.card': obj({
    name: str,
    description: str,
    version: str,
    protocols: any,
    invariants: arr(str),
  }, ['name', 'protocols']),
  'openapi.document': obj({
    openapi: str,
    info: any,
    paths: any,
    components: any,
  }, ['openapi', 'paths']),
  'observatory.webhook': obj({
    ok: bool,
    duplicate: bool,
    attributed: bool,
    resolved: bool,
    error: str,
    session_id: str,
    operation_id: str,
    state: str,
  }, ['ok']),
  'operations.status': obj({
    request_id: str,
    status: str,
    status_code: num,
    rail: str,
    updated_at: str,
    disposition: str,
    reason: str,
    receipt: any,
  }, ['request_id', 'status']),
  'mandates.pqc_key': obj({
    fingerprint: str,
    kid: str,
    alg: arr(str),
    x25519_pk: str,
    mlkem768_pk: str,
    recipient: any,
    encapsulation_key_hex: str,
    legacy_fingerprint: str,
    algorithm: str,
    standard: str,
  }, ['fingerprint', 'kid', 'algorithm']),
  'mandates.pqc_verify': obj({
    valid: bool,
    tenant_id: str,
    job_hash: str,
    pqc_verified: bool,
    replayed: bool,
    dual_verified: bool,
    receipt: any,
    recipient_fingerprint: str,
    recipient_kid: str,
    algorithm: str,
    error: str,
  }, ['valid']),
  'codesign.tq': obj({
    toffoli: num,
    qubits: num,
    kappa: num,
    tq: num,
    golden_check: bool,
  }, ['toffoli', 'qubits', 'kappa', 'tq']),
  'codesign.frontier': obj({
    kappa: num,
    cells: num,
    best: any,
    entries: arr(any),
  }, ['kappa', 'entries']),
  'codesign.run': obj({
    run: any,
  }, ['run']),
  'codesign.pack_promote': obj({
    ok: bool,
    name: str,
    status: str,
    ledger_event_recorded: bool,
    resolved_refs: obj(),
    error: str,
  }, ['ok']),
  'codesign.qec_joint': obj({
    ok: bool,
    error: str,
  }, ['ok']),
  'krylov.solve': obj({
    ok: bool,
    energy: num,
    job_id: str,
    error: str,
  }, ['job_id']),
  'mitigation.apply': obj({
    ok: bool,
    energy: num,
    mitigated_energy: num,
    job_id: str,
    error: str,
  }, ['job_id']),
  'cost.settle': obj({
    settled: bool,
    simulated: bool,
    reference: str,
    network: str,
    error: str,
  }, ['settled']),
  'hf.download.detail': obj({
    ok: bool,
    task: any,
  }, ['ok', 'task']),
  'ucan.grants.list': obj({
    grants: arr(any),
    count: num,
  }, ['grants', 'count']),
  'grants.register': obj({
    ok: bool,
    root_cid: str,
    leaf_cid: str,
    granting_tenant: str,
    target_tenant: str,
    max_budget_usd: num,
    scopes: arr(str),
    ledger_receipt: str,
    error: str,
  }, ['ok']),
  'grants.revoke': obj({
    ok: bool,
    root_cid: str,
    leaf_cid: str,
    ledger_receipt: str,
    error: str,
  }, ['ok']),
  'bio.structures.list': obj({
    count: num,
    structures: arr(any),
  }, ['count', 'structures']),
  'bio.structures.create': obj({
    structure: any,
    deduplicated: bool,
  }, ['structure', 'deduplicated']),
  'bio.structures.get': obj({
    structure: any,
    data: str,
  }, ['structure', 'data']),
  'bio.fetch': obj({
    structure: any,
    deduplicated: bool,
    resolved_url: str,
    data: str,
    pae_json: str,
  }, ['structure', 'data']),
  'bio.conjectures.list': obj({
    count: num,
    conjectures: arr(any),
  }, ['count', 'conjectures']),
  'bio.conjectures.item': obj({
    conjecture: any,
  }, ['conjecture']),
} satisfies Record<string, ResponseSchema>;

export type ContractName = keyof typeof RESPONSE_SCHEMAS;

export interface ContractIssue {
  path: string;
  message: string;
}

function validate(value: unknown, schema: ResponseSchema, path: string): ContractIssue[] {
  if (schema.type === 'any') return [];
  if (value === null || value === undefined) {
    return schema.nullable ? [] : [{ path, message: `expected ${schema.type}, got ${value === null ? 'null' : 'undefined'}` }];
  }
  switch (schema.type) {
    case 'union': {
      const members = schema.anyOf ?? [];
      if (members.some((member) => validate(value, member, path).length === 0)) return [];
      return [{ path, message: `expected one of ${members.map((member) => member.type).join(', ')}` }];
    }
    case 'string':
      return typeof value === 'string' ? [] : [{ path, message: `expected string, got ${typeof value}` }];
    case 'number':
      return typeof value === 'number' && Number.isFinite(value)
        ? []
        : [{ path, message: `expected finite number, got ${String(value)}` }];
    case 'boolean':
      return typeof value === 'boolean' ? [] : [{ path, message: `expected boolean, got ${typeof value}` }];
    case 'array': {
      if (!Array.isArray(value)) return [{ path, message: `expected array, got ${typeof value}` }];
      if (!schema.items) return [];
      return value.flatMap((entry, index) => validate(entry, schema.items as ResponseSchema, `${path}[${index}]`));
    }
    case 'object': {
      if (typeof value !== 'object' || value === null || Array.isArray(value)) {
        return [{ path, message: `expected object, got ${Array.isArray(value) ? 'array' : typeof value}` }];
      }
      const record = value as Record<string, unknown>;
      const issues: ContractIssue[] = [];
      for (const key of schema.required ?? []) {
        if (!(key in record)) issues.push({ path: `${path}.${key}`, message: 'missing required field' });
      }
      for (const [key, child] of Object.entries(schema.properties ?? {})) {
        if (key in record) issues.push(...validate(record[key], child, `${path}.${key}`));
      }
      return issues;
    }
  }
}

export function validateResponse(name: ContractName, value: unknown): ContractIssue[] {
  return validate(value, RESPONSE_SCHEMAS[name], name);
}

const reported = new Set<string>();
let driftHandler: ((name: string, issues: ContractIssue[]) => void) | null = null;

export function setContractDriftHandler(
  handler: ((name: string, issues: ContractIssue[]) => void) | null,
): void {
  driftHandler = handler;
}

export function strictResponseContracts(): boolean {
  return process.env.NEXT_PUBLIC_KUBONA_STRICT_CONTRACTS === '1';
}

function reportIssues(name: string, issues: ContractIssue[]): void {
  if (issues.length > 0 && !reported.has(name)) {
    reported.add(name);
    const detail = issues.map((i) => `${i.path}: ${i.message}`).join('; ');
    console.error(`[response-contract] ${name} drifted: ${detail}`);
    driftHandler?.(name, issues);
  }
}

export function reportResponseContract(name: ContractName, value: unknown): ContractIssue[] {
  const issues = validateResponse(name, value);
  reportIssues(name, issues);
  return issues;
}

export function resetResponseContractReports(): void {
  reported.clear();
}

export function contract<T>(name: ContractName, value: T): T {
  const issues = reportResponseContract(name, value);
  if (issues.length > 0 && strictResponseContracts()) {
    throw new Error(`[response-contract] ${name} drifted: ${issues.map((i) => `${i.path}: ${i.message}`).join('; ')}`);
  }
  return value;
}

/** Contract validation for lazily loaded feature schemas outside RESPONSE_SCHEMAS. */
export function contractWithSchema<T>(name: string, schema: ResponseSchema, value: T): T {
  const issues = validate(value, schema, name);
  reportIssues(name, issues);
  if (issues.length > 0 && strictResponseContracts()) {
    throw new Error(`[response-contract] ${name} drifted: ${issues.map((i) => `${i.path}: ${i.message}`).join('; ')}`);
  }
  return value;
}
