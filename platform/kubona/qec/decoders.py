"""QEC decoders with sparse CSC DEM matrices, BP-LSD, native sinter.Decoder plugins,
latency instrumentation, and EBP+OSD weight tuning (Phase 2 / Q2).

Supports:
- PyMatching (MWPM) for graphlike codes (rotated surface codes)
- Sparse CSC ldpc BP-OSD and BP-LSD for general qLDPC / Bivariate Bicycle / PBB codes
- Native ``sinter.Decoder`` plugins (``SinterBpOsdDecoder``, ``SinterBpLsdDecoder``)
  unlocking multi-core crash-safe CSV-resumable ``sinter.collect`` sweeps on qLDPC codes
- Evolutionary BP+OSD (EBP+OSD): differential-evolution tuning of degree-indexed
  BP channel weights for low-iteration decoding (Kwak et al., S3).
"""

from __future__ import annotations

import time
from typing import Any, Tuple

import numpy as np
import pymatching
import sinter
import stim
from ldpc import BpLsdDecoder, BpOsdDecoder
from scipy.optimize import differential_evolution
from scipy.sparse import csc_matrix


def dem_to_sparse_matrices(
    dem: stim.DetectorErrorModel,
) -> Tuple[csc_matrix, csc_matrix, np.ndarray]:
    """Convert a Stim DetectorErrorModel into sparse CSC ``(H_dem, obs_mat, priors)``.

    Avoids dense O(num_det * n_err) RAM blowup on n >= 288 multi-round qLDPC DEMs.
    """
    flat = dem.flattened()
    num_det = flat.num_detectors
    num_obs = flat.num_observables

    mech_probs: dict[Tuple[Tuple[int, ...], Tuple[int, ...]], float] = {}
    for inst in flat:
        if inst.type != "error":
            continue
        p = float(inst.args_copy()[0])
        if p <= 0.0:
            continue
        dets = sorted({t.val for t in inst.targets_copy() if t.is_relative_detector_id()})
        obs = sorted({t.val for t in inst.targets_copy() if t.is_logical_observable_id()})
        if not dets:
            continue
        key = (tuple(dets), tuple(obs))
        if key in mech_probs:
            p0 = mech_probs[key]
            mech_probs[key] = p0 * (1.0 - p) + (1.0 - p0) * p
        else:
            mech_probs[key] = p

    n_err = len(mech_probs)
    h_rows: list[int] = []
    h_cols: list[int] = []
    o_rows: list[int] = []
    o_cols: list[int] = []
    priors = np.zeros(n_err, dtype=np.float64)
    for col, ((dets, obs), p) in enumerate(mech_probs.items()):
        for d in dets:
            h_rows.append(d)
            h_cols.append(col)
        for o in obs:
            o_rows.append(o)
            o_cols.append(col)
        priors[col] = min(0.499, max(1e-9, p))

    H = csc_matrix(
        (np.ones(len(h_rows), dtype=np.uint8), (h_rows, h_cols)),
        shape=(num_det, n_err),
        dtype=np.uint8,
    )
    obs_mat = csc_matrix(
        (np.ones(len(o_rows), dtype=np.uint8), (o_rows, o_cols)),
        shape=(num_obs, n_err),
        dtype=np.uint8,
    )
    return H, obs_mat, priors


def dem_to_matrices(dem: stim.DetectorErrorModel) -> Tuple[np.ndarray, np.ndarray, np.ndarray]:
    """Dense compatibility wrapper over ``dem_to_sparse_matrices``."""
    H_sp, obs_sp, priors = dem_to_sparse_matrices(dem)
    return H_sp.toarray().astype(np.uint8), obs_sp.toarray().astype(np.uint8), priors


def decode_pymatching(
    dem: stim.DetectorErrorModel,
    dets: np.ndarray,
) -> Tuple[np.ndarray, float]:
    """Decode detection events using PyMatching. Returns (pred_obs, latency_us_per_shot)."""
    matcher = pymatching.Matching.from_detector_error_model(dem)
    t0 = time.perf_counter()
    preds = matcher.decode_batch(dets)
    dt_us = ((time.perf_counter() - t0) * 1e6) / max(1, dets.shape[0])
    return np.asarray(preds, dtype=np.uint8), round(dt_us, 3)


def _apply_degree_weights_sparse(H: csc_matrix, priors: np.ndarray, degree_weights: dict[int, float] | None) -> np.ndarray:
    eff = priors.copy()
    if not degree_weights:
        return eff
    col_degs = np.asarray(H.sum(axis=0)).ravel()
    for col in range(H.shape[1]):
        deg = int(col_degs[col])
        w = float(degree_weights.get(deg, 1.0))
        eff[col] = min(0.499, max(1e-9, priors[col] * w))
    return eff


def decode_bposd(
    dem: stim.DetectorErrorModel,
    dets: np.ndarray,
    *,
    max_iter: int = 32,
    osd_order: int = 4,
    degree_weights: dict[int, float] | None = None,
) -> Tuple[np.ndarray, float]:
    """Decode detection events via sparse ldpc BP-OSD (optionally with EBP+OSD degree weights)."""
    H, obs_mat, priors = dem_to_sparse_matrices(dem)
    if H.shape[1] == 0:
        return np.zeros((dets.shape[0], obs_mat.shape[0]), dtype=np.uint8), 0.0

    eff_priors = _apply_degree_weights_sparse(H, priors, degree_weights)
    dec = BpOsdDecoder(
        H,
        error_channel=eff_priors.tolist(),
        max_iter=int(max_iter),
        bp_method="minimum_sum",
        osd_method="osd_cs",
        osd_order=int(osd_order),
    )
    preds = np.zeros((dets.shape[0], obs_mat.shape[0]), dtype=np.uint8)
    t0 = time.perf_counter()
    for i in range(dets.shape[0]):
        syn = np.asarray(dets[i], dtype=np.uint8)
        if not np.any(syn):
            continue
        corr = np.asarray(dec.decode(syn), dtype=np.uint8) & 1
        preds[i] = np.asarray(obs_mat.dot(corr), dtype=np.uint8) % 2
    dt_us = ((time.perf_counter() - t0) * 1e6) / max(1, dets.shape[0])
    return preds, round(dt_us, 3)


def decode_bplsd(
    dem: stim.DetectorErrorModel,
    dets: np.ndarray,
    *,
    max_iter: int = 32,
    lsd_order: int = 4,
    degree_weights: dict[int, float] | None = None,
) -> Tuple[np.ndarray, float]:
    """Decode detection events via sparse ldpc BP-LSD (localized statistics decoding)."""
    H, obs_mat, priors = dem_to_sparse_matrices(dem)
    if H.shape[1] == 0:
        return np.zeros((dets.shape[0], obs_mat.shape[0]), dtype=np.uint8), 0.0

    eff_priors = _apply_degree_weights_sparse(H, priors, degree_weights)
    dec = BpLsdDecoder(
        H,
        error_channel=eff_priors.tolist(),
        max_iter=int(max_iter),
        bp_method="minimum_sum",
        lsd_method="lsd_cs",
        lsd_order=int(lsd_order),
    )
    preds = np.zeros((dets.shape[0], obs_mat.shape[0]), dtype=np.uint8)
    t0 = time.perf_counter()
    for i in range(dets.shape[0]):
        syn = np.asarray(dets[i], dtype=np.uint8)
        if not np.any(syn):
            continue
        corr = np.asarray(dec.decode(syn), dtype=np.uint8) & 1
        preds[i] = np.asarray(obs_mat.dot(corr), dtype=np.uint8) % 2
    dt_us = ((time.perf_counter() - t0) * 1e6) / max(1, dets.shape[0])
    return preds, round(dt_us, 3)


class _CompiledLdpcSinterDecoder(sinter.CompiledDecoder):
    """Compiled sparse ldpc decoder (BP-OSD or BP-LSD) for sinter bit-packed batches."""

    def __init__(self, decoder: Any, obs_mat: csc_matrix, num_det: int, num_obs: int):
        self._dec = decoder
        self._obs_mat = obs_mat
        self._num_det = int(num_det)
        self._num_obs = int(num_obs)

    def decode_shots_bit_packed(self, *, bit_packed_detection_event_data: np.ndarray) -> np.ndarray:
        shots = int(bit_packed_detection_event_data.shape[0])
        unpacked = np.unpackbits(
            bit_packed_detection_event_data, axis=1, bitorder="little"
        )[:, : self._num_det]
        preds = np.zeros((shots, self._num_obs), dtype=np.uint8)
        if self._dec is not None:
            for i in range(shots):
                syn = unpacked[i]
                if not np.any(syn):
                    continue
                corr = np.asarray(self._dec.decode(syn), dtype=np.uint8) & 1
                preds[i] = np.asarray(self._obs_mat.dot(corr), dtype=np.uint8) % 2
        return np.packbits(preds, axis=1, bitorder="little")


class SinterBpOsdDecoder(sinter.Decoder):
    """Native sinter.Decoder plugin backed by sparse CSC ldpc.BpOsdDecoder."""

    def __init__(self, *, max_iter: int = 32, osd_order: int = 4, bp_method: str = "minimum_sum", osd_method: str = "osd_cs"):
        self.max_iter = int(max_iter)
        self.osd_order = int(osd_order)
        self.bp_method = bp_method
        self.osd_method = osd_method

    def compile_decoder_for_dem(self, *, dem: stim.DetectorErrorModel) -> sinter.CompiledDecoder:
        H, obs_mat, priors = dem_to_sparse_matrices(dem)
        if H.shape[1] == 0:
            return _CompiledLdpcSinterDecoder(None, obs_mat, H.shape[0], obs_mat.shape[0])
        dec = BpOsdDecoder(
            H,
            error_channel=priors.tolist(),
            max_iter=self.max_iter,
            bp_method=self.bp_method,
            osd_method=self.osd_method,
            osd_order=self.osd_order,
        )
        return _CompiledLdpcSinterDecoder(dec, obs_mat, H.shape[0], obs_mat.shape[0])

    def decode_via_files(self, *, num_shots: int, num_dets: int, num_obs: int, dem_path: Any, dets_b8_in_path: Any, obs_predictions_b8_out_path: Any, tmp_dir: Any) -> None:
        dem = stim.DetectorErrorModel.from_file(str(dem_path))
        compiled = self.compile_decoder_for_dem(dem=dem)
        dets = stim.read_shot_data_file(path=str(dets_b8_in_path), format="b8", num_detectors=num_dets, bit_packed=True)
        preds = compiled.decode_shots_bit_packed(bit_packed_detection_event_data=dets)
        stim.write_shot_data_file(data=preds, path=str(obs_predictions_b8_out_path), format="b8", num_observables=num_obs)


class SinterBpLsdDecoder(sinter.Decoder):
    """Native sinter.Decoder plugin backed by sparse CSC ldpc.BpLsdDecoder."""

    def __init__(self, *, max_iter: int = 32, lsd_order: int = 4, bp_method: str = "minimum_sum", lsd_method: str = "lsd_cs"):
        self.max_iter = int(max_iter)
        self.lsd_order = int(lsd_order)
        self.bp_method = bp_method
        self.lsd_method = lsd_method

    def compile_decoder_for_dem(self, *, dem: stim.DetectorErrorModel) -> sinter.CompiledDecoder:
        H, obs_mat, priors = dem_to_sparse_matrices(dem)
        if H.shape[1] == 0:
            return _CompiledLdpcSinterDecoder(None, obs_mat, H.shape[0], obs_mat.shape[0])
        dec = BpLsdDecoder(
            H,
            error_channel=priors.tolist(),
            max_iter=self.max_iter,
            bp_method=self.bp_method,
            lsd_method=self.lsd_method,
            lsd_order=self.lsd_order,
        )
        return _CompiledLdpcSinterDecoder(dec, obs_mat, H.shape[0], obs_mat.shape[0])

    def decode_via_files(self, *, num_shots: int, num_dets: int, num_obs: int, dem_path: Any, dets_b8_in_path: Any, obs_predictions_b8_out_path: Any, tmp_dir: Any) -> None:
        dem = stim.DetectorErrorModel.from_file(str(dem_path))
        compiled = self.compile_decoder_for_dem(dem=dem)
        dets = stim.read_shot_data_file(path=str(dets_b8_in_path), format="b8", num_detectors=num_dets, bit_packed=True)
        preds = compiled.decode_shots_bit_packed(bit_packed_detection_event_data=dets)
        stim.write_shot_data_file(data=preds, path=str(obs_predictions_b8_out_path), format="b8", num_observables=num_obs)


def default_custom_sinter_decoders(
    *, max_iter: int = 32, osd_order: int = 4, lsd_order: int = 4
) -> dict[str, sinter.Decoder]:
    """Return custom sinter decoder registry for qLDPC / BB codes."""
    return {
        "bposd": SinterBpOsdDecoder(max_iter=max_iter, osd_order=osd_order),
        "bplsd": SinterBpLsdDecoder(max_iter=max_iter, lsd_order=lsd_order),
    }


def tune_ebposd_weights(
    dem: stim.DetectorErrorModel,
    train_dets: np.ndarray,
    train_obs: np.ndarray,
    *,
    max_iter: int = 5,
    osd_order: int = 2,
    de_maxiter: int = 4,
    de_popsize: int = 4,
    seed: int = 7,
) -> dict[str, Any]:
    """Tune edge-degree-indexed BP weights via differential evolution (EBP+OSD, S3)."""
    H, _, _ = dem_to_sparse_matrices(dem)
    unique_degs = sorted({int(d) for d in np.asarray(H.sum(axis=0)).ravel() if d > 0})
    if not unique_degs or train_dets.shape[0] == 0:
        return {"degree_weights": {}, "train_ler": 0.0, "max_iter": max_iter}

    bounds = [(0.25, 4.0) for _ in unique_degs]

    def _objective(vec: np.ndarray) -> float:
        weights = {deg: float(w) for deg, w in zip(unique_degs, vec)}
        preds, _ = decode_bposd(
            dem,
            train_dets,
            max_iter=max_iter,
            osd_order=osd_order,
            degree_weights=weights,
        )
        mismatches = np.any(preds != train_obs, axis=1)
        return float(np.mean(mismatches))

    res = differential_evolution(
        _objective,
        bounds=bounds,
        maxiter=de_maxiter,
        popsize=de_popsize,
        seed=seed,
        polish=False,
    )
    best_weights = {deg: round(float(w), 4) for deg, w in zip(unique_degs, res.x)}
    preds, lat_us = decode_bposd(
        dem,
        train_dets,
        max_iter=max_iter,
        osd_order=osd_order,
        degree_weights=best_weights,
    )
    ler = float(np.mean(np.any(preds != train_obs, axis=1)))
    return {
        "degree_weights": best_weights,
        "train_ler": ler,
        "decoder_latency_us": lat_us,
        "max_iter": max_iter,
        "osd_order": osd_order,
    }
