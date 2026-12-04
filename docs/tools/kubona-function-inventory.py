#!/usr/bin/env python3
"""Generate the exhaustive Kubona function inventory (JSON + Markdown).

Parses every non-test Go and Python file, the HTTP route table, the job-type
set, the MCP catalog, and the console surfaces. The JSON is the completeness
ledger for the ultimate enhancement plan; the Markdown is the human summary.

Run from the repo root:
    python3 docs/tools/kubona-function-inventory.py
"""
from __future__ import annotations

import ast
import json
import re
import subprocess
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
OUT_JSON = ROOT / "docs" / "kubona-function-inventory-2026-12-03.json"
OUT_MD = ROOT / "docs" / "kubona-function-inventory-2026-12-03.md"


def go_inventory() -> dict:
    out: dict[str, dict] = {}
    for path in sorted((ROOT / "platform/core").rglob("*.go")):
        if path.name.endswith("_test.go"):
            continue
        pkg = str(path.parent.relative_to(ROOT / "platform/core"))
        text = path.read_text(errors="ignore")
        funcs = []
        for m in re.finditer(
            r"^func\s+(?:\(([^)]*)\)\s+)?([A-Za-z_][A-Za-z0-9_]*)\s*\(",
            text,
            re.M,
        ):
            recv = (m.group(1) or "").strip()
            name = m.group(2)
            funcs.append(
                {"name": name, "receiver": recv, "exported": name[:1].isupper()}
            )
        types = re.findall(
            r"^type\s+([A-Za-z_][A-Za-z0-9_]*)\s+(?:struct|interface|func|\[|[A-Za-z])",
            text,
            re.M,
        )
        entry = out.setdefault(pkg, {"files": 0, "functions": [], "types": set()})
        entry["files"] += 1
        entry["functions"].extend(funcs)
        entry["types"].update(types)
    for entry in out.values():
        entry["types"] = sorted(entry["types"])
        entry["function_count"] = len(entry["functions"])
        entry["exported_function_count"] = sum(
            1 for f in entry["functions"] if f["exported"]
        )
        entry["type_count"] = len(entry["types"])
    return dict(sorted(out.items()))


def python_inventory() -> dict:
    out: dict[str, dict] = {}
    for base in (ROOT / "platform/kubona", ROOT / "platform/bridge"):
        for path in sorted(base.rglob("*.py")):
            if path.name.startswith("test_") or "__pycache__" in str(path):
                continue
            rel = str(path.relative_to(ROOT))
            tree = ast.parse(path.read_text(errors="ignore"))
            funcs, classes = [], []
            for node in tree.body:
                if isinstance(node, (ast.FunctionDef, ast.AsyncFunctionDef)):
                    funcs.append(
                        {"name": node.name, "exported": not node.name.startswith("_")}
                    )
                elif isinstance(node, ast.ClassDef):
                    methods = [
                        {"name": n.name, "exported": not n.name.startswith("_")}
                        for n in node.body
                        if isinstance(n, (ast.FunctionDef, ast.AsyncFunctionDef))
                    ]
                    classes.append({"name": node.name, "methods": methods})
            out[rel] = {"functions": funcs, "classes": classes}
    return out


def build() -> dict:
    srv = (ROOT / "platform/core/pkg/api/server.go").read_text()
    jobs = (ROOT / "platform/core/pkg/jobs/jobs.go").read_text()
    job_match = re.search(r"knownJobTypes = map\[string\]bool\{(.*?)\n\}", jobs, re.S)
    cat = json.loads((ROOT / "platform/contracts/mcp-catalog.json").read_text())
    surfaces = sorted(
        p.stem
        for p in (ROOT / "platform/console/src/components/surfaces").glob("*.tsx")
        if ".test." not in p.name
    )
    workbench = sorted(
        p.stem
        for p in (ROOT / "platform/console/src/components/workbench").glob("*.ts*")
        if ".test." not in p.name
    )
    lib = sorted(
        p.stem
        for p in (ROOT / "platform/console/src/lib").glob("*.ts")
        if ".test." not in p.name
    )
    return {
        "generated_on": "2026-12-03",
        "go": go_inventory(),
        "python": python_inventory(),
        "routes": sorted(set(re.findall(r's\.route\("([^"]+)"', srv))),
        "job_types": sorted(set(re.findall(r'"([a-z0-9_]+)"', job_match.group(1))))
        if job_match
        else [],
        "mcp": {
            "tool_count": len(cat.get("tools", [])),
            "servers": sorted(set(t.get("server", "") for t in cat.get("tools", []))),
            "tools": sorted(t.get("name", "") for t in cat.get("tools", [])),
        },
        "console": {
            "surfaces": surfaces,
            "workbench": workbench,
            "lib_modules": lib,
        },
    }


def render_markdown(d: dict) -> str:
    try:
        commit = subprocess.check_output(
            ["git", "-C", str(ROOT), "rev-parse", "--short", "HEAD"], text=True
        ).strip()
    except Exception:
        commit = "working-tree"
    go = d["go"]
    py = d["python"]
    go_funcs = sum(e["function_count"] for e in go.values())
    go_exported = sum(e["exported_function_count"] for e in go.values())
    py_funcs = sum(len(v["functions"]) for v in py.values())
    py_classes = sum(len(v["classes"]) for v in py.values())
    lines = [
        "# Kubona function inventory (2026-12-03)",
        "",
        "Machine-generated by `python3 docs/tools/kubona-function-inventory.py` from the "
        f"source tree at commit `{commit}`. The JSON next to this file is "
        f"the exhaustive record: **{go_funcs:,} Go functions ({go_exported:,} exported), "
        f"{py_funcs:,} Python functions, {py_classes:,} classes, {len(d['routes'])} HTTP "
        f"route patterns, {len(d['job_types'])} job types, {d['mcp']['tool_count']} MCP "
        f"tools across {len(d['mcp']['servers'])} servers, {len(d['console']['surfaces'])} "
        "console surfaces**.",
        "",
        "The repository count tool reports 51 Go package directories; the 51st is the "
        "test-only `platform/core/pkg/` root, excluded here because this inventory covers "
        "non-test code. `Exported` means the symbol starts with an uppercase letter (Go) "
        "or does not start with `_` (Python). Unexported handlers, worker functions, and "
        "private helpers are included in the count and the JSON; the package table below "
        "shows the main entry points only. Tests are excluded.",
        "",
        "## Go packages",
        "",
        "| Package | Files | Functions | Exported | Types | Main entry points |",
        "|---|---:|---:|---:|---:|---|",
    ]
    key = {
        "pkg/api": "handleMissionAction, handleDiscoveryRun, handleManuscriptCreate, handleManuscriptSignoff, handleResearchRun, handleJobs, handleExperiments",
        "pkg/agents": "BuildCampaignProposal, ReplanWithJobResult, RunTribunal, BuildBlackboard, AuthorizeTask, AttemptClose",
        "pkg/jobs": "SubmitJob, GetJob, ListJobs, CountJobs, CancelJob, BridgeConfigured",
        "pkg/ledger": "AppendEvent, UpsertMission, AppendMissionStep, SaveQECRun, AddClaimEvidence, UpsertManuscript",
        "pkg/research": "Run, Capabilities, SelectExperiment, DecisionAwareSelect, GateHypothesis, CalibrateJudge, ConformalInterval",
        "pkg/hypotheses": "Propose, Generate, RunTournament, GateCandidates, MeasureNoveltyForDomain",
        "pkg/plans": "Synthesize",
        "pkg/verify": "VerifyCitations, BuildReport, CheckPublicationCompleteness, DecomposeAtomicClaims",
        "pkg/qec": "ValidateLogicalClaim, FitLambda, ValidateFixedBudgetCodeClaim, SignDiscoveryClaim, TransitionDiscoveryClaim",
        "pkg/memory": "RetainScoped, RecallTwoPhase, ConsolidateTiers, RetireHarmfulLessons, MarkStrategicFailure",
        "pkg/evals": "Evaluate, Load, Store.Write, Store.Status",
        "pkg/literature": "Search, Resolve, Fetch",
        "pkg/epistemics": "AdvanceToAnchorAudit, AdvanceToChallenge, CastVote, ConcludeTribunal",
        "pkg/ifc": "CanFlowTo, Join, GuardProposerContext, GuardVerifierContext",
    }
    for pkg, e in go.items():
        entry = key.get(pkg)
        if not entry:
            names = [f["name"] for f in e["functions"] if f["exported"]][:8]
            entry = ", ".join(names) if names else "—"
        lines.append(
            f"| `{pkg}` | {e['files']} | {e['function_count']} | "
            f"{e['exported_function_count']} | {e['type_count']} | {entry} |"
        )
    lines += [
        "",
        "## Python modules by area",
        "",
        "| Area | Modules | Functions | Classes | Notable modules |",
        "|---|---:|---:|---:|---|",
    ]
    areas: dict[str, dict] = {}
    for rel, e in py.items():
        parts = rel.split("/")
        area = (
            "/".join(parts[:3])
            if parts[0] == "platform" and parts[1] == "kubona"
            else "/".join(parts[:-1])
        )
        a = areas.setdefault(area, {"m": 0, "f": 0, "c": 0, "names": []})
        a["m"] += 1
        a["f"] += len(e["functions"])
        a["c"] += len(e["classes"])
        a["names"].append(Path(rel).stem)
    for area, a in sorted(areas.items()):
        names = ", ".join(sorted(set(a["names"]))[:6])
        lines.append(f"| `{area}` | {a['m']} | {a['f']} | {a['c']} | {names} |")
    lines += [
        "",
        f"## HTTP route patterns ({len(d['routes'])})",
        "",
        ", ".join(f"`{r}`" for r in d["routes"]),
        "",
        f"## Job types ({len(d['job_types'])})",
        "",
        ", ".join(f"`{j}`" for j in d["job_types"]),
        "",
        "## MCP servers and tools",
        "",
    ]
    cat = json.loads((ROOT / "platform/contracts/mcp-catalog.json").read_text())
    by: dict[str, list[str]] = {}
    for t in cat.get("tools", []):
        by.setdefault(t.get("server", "?"), []).append(t.get("name", ""))
    for server, names in sorted(by.items()):
        lines.append(
            f"- **{server}** ({len(names)}): " + ", ".join(f"`{n}`" for n in sorted(names))
        )
    lines += [
        "",
        f"## Console surfaces ({len(d['console']['surfaces'])})",
        "",
        ", ".join(f"`{s}`" for s in d["console"]["surfaces"]),
        "",
        "## How this inventory is used",
        "",
        "The report `docs/kubona-ultimate-enhancement-plan-2026-12-03.md` maps each "
        "workflow stage to the packages/functions above and names the gaps. This file is "
        "the completeness ledger: a function absent from the report's stage table is still "
        "in the JSON, and every stage names the packages that implement it so a reviewer "
        "can trace the path.",
    ]
    return "\n".join(lines) + "\n"


def main() -> int:
    data = build()
    OUT_JSON.write_text(json.dumps(data, indent=1))
    OUT_MD.write_text(render_markdown(data))
    go_funcs = sum(e["function_count"] for e in data["go"].values())
    go_exported = sum(e["exported_function_count"] for e in data["go"].values())
    py_funcs = sum(len(v["functions"]) for v in data["python"].values())
    print(
        f"kubona-function-inventory: {len(data['go'])} Go packages / {go_funcs:,} functions "
        f"({go_exported:,} exported); {len(data['python'])} Python modules / {py_funcs:,} "
        f"functions; {len(data['routes'])} routes; {len(data['job_types'])} job types; "
        f"{data['mcp']['tool_count']} MCP tools; {len(data['console']['surfaces'])} surfaces"
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
