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


def test_plane_wave_spin_polarized_lsda_matches_analytic_hydrogen_limit(tmp_path, monkeypatch):
    pytest.importorskip("numpy")
    import numpy as np
    from kubona.chemistry.plane_wave import _lsda_potential, _lsda_xc_energy_density, _xc_potential

    # LSDA reduces exactly to the unpolarized functional at n_up == n_dn.
    n = np.asarray([1e-5, 1e-2, 0.5, 5.0])
    vu, vd = _lsda_potential(n / 2.0, n / 2.0)
    ref = _xc_potential(n)
    assert np.max(np.abs(vu - ref)) <= 1e-8
    assert np.max(np.abs(vd - ref)) <= 1e-8
    # Potentials are derivatives of the LSDA energy density wrt spin densities.
    nu = np.asarray([0.02, 0.2, 0.8, 1.5])
    nd = np.asarray([0.01, 0.1, 0.3, 0.7])
    vu2, vd2 = _lsda_potential(nu, nd)
    h = 1e-6
    dvu = (_lsda_xc_energy_density(nu + h, nd) - _lsda_xc_energy_density(nu - h, nd)) / (2.0 * h)
    dvd = (_lsda_xc_energy_density(nu, nd + h) - _lsda_xc_energy_density(nu, nd - h)) / (2.0 * h)
    assert np.max(np.abs(dvu - vu2)) <= 1e-5
    assert np.max(np.abs(dvd - vd2)) <= 1e-5

    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    spec = {
        "cell_angstrom": _cell(), "atoms": [{"charge": 1, "symbol": "H", "fractional": [0.0, 0.0, 0.0]}],
        "kpoints_mesh": [1, 1, 1], "cutoff_hartree": 3.0, "n_electrons": 1, "spin": 1,
        "pseudopotential": {"model": "gaussian", "depth_hartree": 1e-8, "sigma_bohr": 1.0},
        "max_iterations": 20, "mixing": 0.4, "tolerance": 1e-6,
    }
    res = run_plane_wave_dft(spec)
    assert res["success"] is True, res
    assert res["spin"] == 1 and res["n_alpha_electrons"] == 1 and res["n_beta_electrons"] == 0
    assert res["magnetization_electrons"] == 1
    assert res["n_occupied_bands_alpha"] == 1 and res["n_occupied_bands_beta"] == 0
    assert "LSDA" in res["xc_functional"] and "spin-polarized" in res["method"]
    assert res["converged"] is True and res["total_energy_hartree"] is None
    n_uniform = 1.0 / float(res["volume_bohr3"])
    v_up, v_dn = _lsda_potential(np.asarray([n_uniform]), np.asarray([0.0]))
    # Uniform one-electron density limit: alpha HOMO and beta LUMO are the
    # respective LSDA effective potentials plus zero kinetic energy (G=0).
    assert res["homo_hartree"] == pytest.approx(float(v_up[0]), abs=1e-5)
    assert res["lumo_hartree"] == pytest.approx(float(v_dn[0]), abs=1e-5)
    assert res["band_gap_hartree"] == pytest.approx(float(v_dn[0] - v_up[0]), abs=1e-5)
    assert res["direct_band_gap_hartree"] == pytest.approx(
        0.5 * (2.0 * math.pi / (4.0 / 0.529177210903)) ** 2, abs=1e-5)
    assert res["gap_type"] == "spin_channel_minimum"
    rows = res["kpoint_bands"][0]["spin_channels"]
    assert [r["channel"] for r in rows] == ["alpha", "beta"]
    assert rows[0]["n_occupied_bands"] == 1 and rows[1]["n_occupied_bands"] == 0
    assert rows[0]["homo_hartree"] == pytest.approx(res["homo_hartree"])
    assert rows[1]["lumo_hartree"] == pytest.approx(res["lumo_hartree"])
    # Refusals: bad spin / parity / gaussian missing explicit electrons.
    assert run_plane_wave_dft({**spec, "spin": True})["success"] is False
    assert run_plane_wave_dft({**spec, "spin": 5})["success"] is False
    assert run_plane_wave_dft({**spec, "n_electrons": 2, "spin": 1})["error_code"] == "unsupported_input"
    no_ne = {k: v for k, v in spec.items() if k != "n_electrons"}
    assert run_plane_wave_dft(no_ne)["success"] is False


def test_plane_wave_fermi_dirac_smearing_metal_and_gapped_limits(tmp_path, monkeypatch):
    pytest.importorskip("numpy")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    base = {
        "cell_angstrom": _cell(), "atoms": [{"charge": 1, "symbol": "H", "fractional": [0.0, 0.0, 1.0]}],
        "kpoints_mesh": [1, 1, 1], "cutoff_hartree": 3.0, "n_electrons": 2,
        "pseudopotential": {"model": "gaussian", "depth_hartree": 1e-8, "sigma_bohr": 1.0},
        "max_iterations": 30, "mixing": 0.4, "tolerance": 1e-6,
    }
    # Tiny smearing on a gapped system leaves occupations integer and gap intact.
    no_smear = run_plane_wave_dft(base)
    tiny = run_plane_wave_dft({**base, "smearing_hartree": 1e-4})
    assert no_smear["success"] is True and tiny["success"] is True
    assert tiny["smearing_method"] == "fermi_dirac" and tiny["smearing_hartree"] == 1e-4
    assert tiny["metallic"] is False
    assert tiny["band_gap_hartree"] == pytest.approx(no_smear["band_gap_hartree"], abs=1e-6)
    assert tiny["gap_type"] == "direct"
    assert tiny["electronic_entropy_kb"] == pytest.approx(0.0, abs=1e-12)
    assert set(tiny["fermi_levels_hartree"]) == {"paired"}
    assert tiny["kpoint_bands"][0]["occupations"][0] == pytest.approx(1.0, abs=1e-8)
    assert tiny["kpoint_bands"][0]["occupations"][1] == pytest.approx(0.0, abs=1e-8)

    # Strong smearing produces fractional occupations and a metallic (null-gap) report.
    hot = run_plane_wave_dft({**base, "smearing_hartree": 0.1})
    assert hot["success"] is True
    assert hot["metallic"] is True and hot["gap_type"] == "smeared_metal"
    assert hot["band_gap_hartree"] is None and hot["band_gap_ev"] is None
    assert hot["direct_band_gap_hartree"] is None and hot["homo_hartree"] is None and hot["lumo_hartree"] is None
    assert hot["electronic_entropy_kb"] > 0.0
    occ_hot = hot["kpoint_bands"][0]["occupations"]
    assert 0.0 < occ_hot[0] < 1.0 and any(0.0 < o < 1.0 for o in occ_hot[1:])
    assert hot["total_energy_hartree"] is None and hot["free_energy_hartree"] is None
    assert abs(hot["fermi_levels_hartree"]["paired"]) < 10.0

    # Spin-polarized one-electron H with smearing: alpha fractional, beta empty.
    spin_hot = run_plane_wave_dft({**base, "n_electrons": 1, "spin": 1, "smearing_hartree": 0.05})
    assert spin_hot["success"] is True
    assert spin_hot["spin"] == 1 and spin_hot["metallic"] is True
    assert spin_hot["gap_type"] == "smeared_metal" and spin_hot["band_gap_hartree"] is None
    assert spin_hot["electronic_entropy_kb"] > 0.0
    assert set(spin_hot["fermi_levels_hartree"]) == {"alpha", "beta"}
    channels = spin_hot["kpoint_bands"][0]["spin_channels"]
    assert channels[0]["channel"] == "alpha" and channels[1]["channel"] == "beta"
    assert 0.5 < channels[0]["occupations"][0] < 1.0
    assert any(0.0 < o < 1.0 for o in channels[0]["occupations"])
    assert all(o == 0.0 for o in channels[1]["occupations"])
    repeat = run_plane_wave_dft({**base, "n_electrons": 1, "spin": 1, "smearing_hartree": 0.05})
    assert repeat["success"] is True and repeat["kpoint_bands"] == spin_hot["kpoint_bands"]
    assert repeat["fermi_levels_hartree"] == pytest.approx(spin_hot["fermi_levels_hartree"])

    # Smearing input validation refuses invalid values.
    for bad in (-0.01, 1.5, True, "not-a-number"):
        assert run_plane_wave_dft({**base, "smearing_hartree": bad})["success"] is False
