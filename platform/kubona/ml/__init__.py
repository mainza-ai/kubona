"""Kubona ML Self-Reliance Spine (R2-R5): content-addressed tenant-scoped
datasets, eval-gated model registry with rollback, and calibrated advisory
tabular predictors (pure NumPy — zero PyTorch dependency in core/bridge).
"""

from .datasets import DatasetManifest, DatasetSplit, build_experiment_dataset
from .predictors import CalibratedLogisticModel, brier_score, expected_calibration_error, train_advisory_predictor
from .registry import ModelCard, ModelRegistry, PromotionRefusedError

__all__ = [
    "CalibratedLogisticModel",
    "DatasetManifest",
    "DatasetSplit",
    "ModelCard",
    "ModelRegistry",
    "PromotionRefusedError",
    "brier_score",
    "build_experiment_dataset",
    "expected_calibration_error",
    "train_advisory_predictor",
]
