"""Content-Addressed Model Registry with Model Cards, Eval-Gated Promotion & Rollback (R2)."""

from __future__ import annotations
from kubona.crypto import hash_sha256_hex


import json
from dataclasses import asdict, dataclass
from datetime import datetime, timezone
from pathlib import Path
from typing import Any


class PromotionRefusedError(ValueError):
    """Raised fail-closed when a candidate model fails eval/calibration gates."""


@dataclass
class ModelCard:
    model_id: str
    task: str
    tenant_id: str
    dataset_id: str
    dataset_sha256: str
    artifact_sha256: str
    brier_score: float
    ece: float
    accuracy: float
    advisory_only: bool = True
    promoted: bool = False
    created_at: str = ""
    notes: str = ""

    def to_dict(self) -> dict[str, Any]:
        return asdict(self)


class ModelRegistry:
    """Local-first content-addressed registry storing weights, ModelCards, and active pointers."""

    def __init__(self, root: str | Path) -> None:
        self.root = Path(root)
        self.root.mkdir(parents=True, exist_ok=True)
        self._index_path = self.root / "registry.json"
        if not self._index_path.exists():
            self._save_index({"models": {}, "active": {}, "history": {}})

    def _load_index(self) -> dict[str, Any]:
        return json.loads(self._index_path.read_text(encoding="utf-8"))

    def _save_index(self, idx: dict[str, Any]) -> None:
        tmp = self.root / ".registry.json.tmp"
        tmp.write_text(json.dumps(idx, indent=2, sort_keys=True) + "\n", encoding="utf-8")
        tmp.replace(self._index_path)

    def register(
        self,
        *,
        task: str,
        tenant_id: str,
        dataset_id: str,
        dataset_sha256: str,
        weights: dict[str, Any],
        brier_score: float,
        ece: float,
        accuracy: float,
        advisory_only: bool = True,
        notes: str = "",
    ) -> ModelCard:
        blob = json.dumps(weights, sort_keys=True, separators=(",", ":")).encode("utf-8")
        art_sha = hash_sha256_hex(blob)
        model_id = f"mdl_{task[:8]}_{art_sha[:12]}"
        art_path = self.root / f"{model_id}.json"
        art_path.write_bytes(blob)

        card = ModelCard(
            model_id=model_id,
            task=task,
            tenant_id=tenant_id,
            dataset_id=dataset_id,
            dataset_sha256=dataset_sha256,
            artifact_sha256=art_sha,
            brier_score=round(float(brier_score), 6),
            ece=round(float(ece), 6),
            accuracy=round(float(accuracy), 6),
            advisory_only=bool(advisory_only),
            promoted=False,
            created_at=datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
            notes=notes,
        )
        idx = self._load_index()
        idx["models"][model_id] = card.to_dict()
        self._save_index(idx)
        return card

    def load_weights(self, model_id: str) -> dict[str, Any]:
        idx = self._load_index()
        meta = idx["models"].get(model_id)
        if not meta:
            raise KeyError(f"unknown model_id {model_id!r}")
        art_path = self.root / f"{model_id}.json"
        blob = art_path.read_bytes()
        if hash_sha256_hex(blob) != meta["artifact_sha256"]:
            raise ValueError(f"artifact SHA-256 tamper detected for {model_id!r}")
        return json.loads(blob.decode("utf-8"))

    def promote(
        self,
        task: str,
        model_id: str,
        *,
        max_brier: float = 0.25,
        max_ece: float = 0.20,
        allow_regression: bool = False,
    ) -> ModelCard:
        """Eval-gated promotion: refuses uncalibrated or regressing models fail-closed."""
        idx = self._load_index()
        meta = idx["models"].get(model_id)
        if not meta or meta.get("task") != task:
            raise PromotionRefusedError(f"model {model_id!r} not found for task {task!r}")
        if float(meta["brier_score"]) > max_brier:
            raise PromotionRefusedError(
                f"promotion refused: brier_score {meta['brier_score']:.4f} exceeds gate {max_brier:.4f}"
            )
        if float(meta["ece"]) > max_ece:
            raise PromotionRefusedError(
                f"promotion refused: ECE {meta['ece']:.4f} exceeds gate {max_ece:.4f}"
            )
        prev_id = idx["active"].get(task)
        if prev_id and prev_id != model_id and not allow_regression:
            prev_meta = idx["models"].get(prev_id)
            if prev_meta and float(meta["brier_score"]) > float(prev_meta["brier_score"]) + 0.01:
                raise PromotionRefusedError(
                    f"promotion refused: brier_score {meta['brier_score']:.4f} regresses active {prev_id} ({prev_meta['brier_score']:.4f})"
                )
        if prev_id and prev_id != model_id:
            idx["history"].setdefault(task, []).append(prev_id)
        idx["active"][task] = model_id
        meta["promoted"] = True
        idx["models"][model_id] = meta
        self._save_index(idx)
        return ModelCard(**meta)

    def rollback(self, task: str) -> ModelCard:
        """Restore the immediately previous promoted model for ``task``."""
        idx = self._load_index()
        hist = idx["history"].get(task) or []
        if not hist:
            raise ValueError(f"no prior promoted model to roll back to for task {task!r}")
        prev_id = hist.pop()
        idx["history"][task] = hist
        idx["active"][task] = prev_id
        self._save_index(idx)
        return ModelCard(**idx["models"][prev_id])

    def active_card(self, task: str) -> ModelCard | None:
        idx = self._load_index()
        mid = idx["active"].get(task)
        if not mid or mid not in idx["models"]:
            return None
        return ModelCard(**idx["models"][mid])
