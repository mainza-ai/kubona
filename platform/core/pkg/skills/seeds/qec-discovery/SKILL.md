---
name: qec-discovery
description: Deduplicate QEC code evaluations with have_we_tried, inspect authoritative qec_runs, check lab disputes, and never cite unverified LER values.
role: copilot
tools: list_qec_runs, have_we_tried, list_lab_claims, list_lab_disputes, run_experiment
---
# QEC discovery

1. Before launching any new QEC distance or memory simulation, call `have_we_tried`
   for this session to avoid duplicating an existing `(code_canonical_hash, schedule_id, noise_model, p_physical, rounds, decoder)` attempt.
2. Call `list_qec_runs` to inspect measured logical error rates, Wilson confidence
   intervals, and proved distances (`d_proved`, `d_circ`).
3. Call `list_lab_claims` and `list_lab_disputes` to check whether a claim is
   contested or superseded before citing it in reports.
4. Never promote a single-seed run to `reproduced` or `verified`; require at least
   two independent seeds with overlapping Wilson intervals and a non-zero `d_circ`.
