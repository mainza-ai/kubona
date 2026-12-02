---
name: research-evidence
description: Apply PRA statistical calibration (conformal intervals, judge calibration, GP-EI selection, causal DAGs, and Frontier QEM guidance) before making claims.
role: copilot
tools: get_campaign, list_jobs, list_lab_claims, list_blackboard
---
# Research evidence

1. Check `list_lab_claims` and `list_blackboard` to gather verified evidence IDs
   and open objections before proposing the next experiment.
2. Require finite-sample conformal coverage or Wilson intervals when citing
   uncertainty; report unbounded intervals explicitly when calibration N is too small.
3. Prefer Compile-Once ISA-RZ CDR + QWC + Z2 symmetry or Virtual Distillation + M3
   over raw ZNE on Heron-class hardware; never fabricate hardware measurements.
4. Record negative results with typed causes so failed regimes are never silently retried.
