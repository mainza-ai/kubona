"""Bounded plane-wave Kohn-Sham DFT band-structure tests (C2.7 extension)."""

from __future__ import annotations

import math

import pytest

from kubona.chemistry import run_plane_wave_dft


def _cell(a=4.0):
    return [[a, 0.0, 0.0], [0.0, a, 0.0], [0.0, 0.0, a]]


def test_plane_wave_free_electron_limit_matches_kinetic_gap(tmp_path, monkeypatch):
    pytest.importorskip("numpy")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    spec = {
        "cell_angstrom": _cell(), "atoms": [{"charge": 1, "fractional": [0.0, 0.0, 0.0]}],
        "kpoints_mesh": [1, 1, 1], "cutoff_hartree": 3.0, "n_electrons": 2,
        "pseudopotential": {"model": "gaussian", "depth_hartree": 1e-8, "sigma_bohr": 1.0},
        "max_iterations": 20, "mixing": 0.4, "tolerance": 1e-6,
    }
    res = run_plane_wave_dft(spec)
    assert res["success"] is True, res
    assert res["kind"] == "plane_wave_dft"
    assert res["schema_version"] == "kubona.chemistry.plane_wave_dft/v1"
    assert res["total_energy_hartree"] is None
    assert res["converged"] is True and res["iterations"] >= 1
    assert res["potential_residual"] <= 1e-6
    assert res["n_electrons"] == 2 and res["n_occupied_bands"] == 1
    assert res["fft_grid"][0] * res["fft_grid"][1] * res["fft_grid"][2] <= 4096
    assert 0 < res["plane_wave_basis_max"] <= 192
    # Free-electron limit: LUMO-HOMO gap = 0.5 * |G_min|^2 = 0.5*(2pi/L_bohr)^2.
    l_bohr = 4.0 / 0.529177210903
    expected_gap = 0.5 * (2.0 * math.pi / l_bohr) ** 2
    assert res["band_gap_hartree"] == pytest.approx(expected_gap, abs=1e-6)
    assert res["band_gap_ev"] == pytest.approx(expected_gap * 27.211386245988)
    assert res["gap_type"] == "direct"
    assert len(res["kpoint_bands"]) == 1
    assert res["provenance_schema"] == "kubona.chemistry.provenance/v1"
    # Provenance records the actual periodic cell/problem, not a synthetic molecule.
    prov = res["provenance"]
    assert prov["normalized_method"]["basis"] == "plane-wave"
    assert prov["normalized_system"]["formula"] == "Z1"
    assert prov["normalized_system"]["geometry_format"] == "atom"
    assert len(res["artifact_manifest"]) >= 2 and res["problem_hash"]
    # Deterministic repeat.
    res2 = run_plane_wave_dft(spec)
    assert res2["success"] is True
    assert res2["band_gap_hartree"] == res["band_gap_hartree"]
    assert res2["potential_residual"] == res["potential_residual"]


def test_plane_wave_empty_core_bcc_cell_scf_and_kpoints(tmp_path, monkeypatch):
    pytest.importorskip("numpy")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    spec = {
        "cell_angstrom": _cell(4.23),
        "atoms": [
            {"charge": 1, "symbol": "Na", "fractional": [0.0, 0.0, 0.0]},
            {"charge": 1, "symbol": "Na", "fractional": [0.5, 0.5, 0.5]},
        ],
        "kpoints_mesh": [2, 1, 1], "cutoff_hartree": 3.0,
        "pseudopotential": {"model": "empty_core", "core_radius_bohr_default": 1.2},
        "n_electrons": 2, "max_iterations": 40, "mixing": 0.4, "tolerance": 1e-5,
    }
    res = run_plane_wave_dft(spec)
    assert res["success"] is True, res
    assert res["converged"] is True and res["iterations"] <= 40
    assert res["potential_residual"] <= 1e-5
    assert res["n_kpoints"] == 2 and len(res["kpoint_bands"]) == 2
    assert res["pseudopotential"]["model"] == "empty_core"
    assert res["band_gap_hartree"] >= 0.0
    assert res["direct_band_gap_hartree"] >= res["band_gap_hartree"] - 1e-12
    assert res["band_gap_ev"] == pytest.approx(res["band_gap_hartree"] * 27.211386245988)
    assert all(len(row["fractional_kpoint"]) == 3 for row in res["kpoint_bands"])
    assert all(row["eigenvalues_ev"] for row in res["kpoint_bands"])
    assert "total energy" in res["limitations"].lower()


def test_plane_wave_refusals_fail_closed():
    good = {
        "cell_angstrom": _cell(), "atoms": [{"charge": 1, "fractional": [0, 0, 0]}],
        "kpoints_mesh": [1, 1, 1], "cutoff_hartree": 3.0, "n_electrons": 2,
        "pseudopotential": {"model": "empty_core"},
    }
    assert run_plane_wave_dft({**good, "cell_angstrom": [[1, 0, 0], [2, 0, 0], [0, 0, 1]]})["success"] is False
    assert run_plane_wave_dft({**good, "atoms": []})["success"] is False
    assert run_plane_wave_dft({**good, "atoms": [{"charge": 1, "fractional": [0, 0, 0]}] * 5})["success"] is False
    assert run_plane_wave_dft({**good, "n_electrons": 3})["error_code"] == "unsupported_input"
    assert run_plane_wave_dft({**good, "kpoints_mesh": [3, 3, 3]})["success"] is False
    assert run_plane_wave_dft({**good, "cutoff_hartree": 100.0})["success"] is False
    assert run_plane_wave_dft({**good, "cutoff_hartree": 0.2})["success"] is False
    assert run_plane_wave_dft({**good, "pseudopotential": {"model": "made-up"}})["success"] is False
    assert run_plane_wave_dft({**good, "pseudopotential": {"model": "gaussian", "depth_hartree": 1.0, "sigma_bohr": 1.0}, "n_electrons": None})["success"] is False
    # Basis too small for occupied bands refuses explicitly.
    small = {**good, "cutoff_hartree": 0.5, "n_electrons": 40}
    out = run_plane_wave_dft(small)
    assert out["success"] is False
