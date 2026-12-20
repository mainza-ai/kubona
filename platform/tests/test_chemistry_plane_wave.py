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
    assert res["converged"] is True
    n_uniform = 1.0 / float(res["volume_bohr3"])
    v_up, v_dn = _lsda_potential(np.asarray([n_uniform]), np.asarray([0.0]))
    # Uniform one-electron density limit: alpha HOMO and beta LUMO are the
    # respective LSDA effective potentials plus the local pseudopotential
    # constant V(G=0) (Gaussian wells have a finite mean potential).
    volume = float(res["volume_bohr3"])
    depth = 1e-8
    sigma = 1.0
    v0_ps = -depth * (2.0 * math.pi) ** 1.5 * sigma ** 3 / volume
    assert res["homo_hartree"] == pytest.approx(float(v_up[0]) + v0_ps, abs=1e-5)
    assert res["lumo_hartree"] == pytest.approx(float(v_dn[0]) + v0_ps, abs=1e-5)
    assert res["band_gap_hartree"] == pytest.approx(float(v_dn[0] - v_up[0]), abs=1e-5)
    assert res["direct_band_gap_hartree"] == pytest.approx(
        0.5 * (2.0 * math.pi / (4.0 / 0.529177210903)) ** 2, abs=1e-5)
    assert res["gap_type"] == "spin_channel_minimum"
    rows = res["kpoint_bands"][0]["spin_channels"]
    assert [r["channel"] for r in rows] == ["alpha", "beta"]
    assert rows[0]["n_occupied_bands"] == 1 and rows[1]["n_occupied_bands"] == 0
    assert rows[0]["homo_hartree"] == pytest.approx(res["homo_hartree"])
    assert rows[1]["lumo_hartree"] == pytest.approx(res["lumo_hartree"])
    # Neutral one-electron cell: total energy is evaluated exactly in the
    # uniform-density limit (no kinetic or Hartree G!=0 terms, LSDA XC at
    # n_alpha=1/V, n_beta=0, plus Ewald ion-ion/background and local V0).
    from kubona.chemistry.plane_wave import _ewald_ion_energy
    cell_bohr = [[4.0 / 0.529177210903, 0.0, 0.0], [0.0, 4.0 / 0.529177210903, 0.0], [0.0, 0.0, 4.0 / 0.529177210903]]
    xc_analytic = float(_lsda_xc_energy_density(np.asarray([n_uniform]), np.asarray([0.0]))[0]) * volume
    ewald_analytic = float(_ewald_ion_energy(cell_bohr, [[0.0, 0.0, 0.0]], [1.0])["total_hartree"])
    total_analytic = xc_analytic + ewald_analytic + v0_ps
    assert res["total_energy_hartree"] == pytest.approx(total_analytic, abs=1e-6)
    assert res["free_energy_hartree"] == pytest.approx(res["total_energy_hartree"], abs=1e-12)
    assert res["total_energy_refusal"] is None
    terms = res["energy_terms_hartree"]
    assert terms["kinetic_hartree"] == pytest.approx(0.0, abs=1e-10)
    assert terms["hartree_hartree"] == pytest.approx(0.0, abs=1e-10)
    assert terms["xc_hartree"] == pytest.approx(xc_analytic, abs=1e-8)
    assert terms["local_external_hartree"] == pytest.approx(v0_ps, abs=1e-9)
    assert terms["ion_ion_ewald_hartree"] == pytest.approx(ewald_analytic, abs=1e-9)
    assert sum(terms[k] for k in (
        "kinetic_hartree", "hartree_hartree", "xc_hartree",
        "local_external_hartree", "ion_ion_ewald_hartree",
    )) == pytest.approx(terms["total_hartree"], abs=1e-12)
    assert res["ewald"]["total_ion_charge"] == 1.0
    from kubona.chemistry.artifacts import ArtifactStore
    summary_entry = next(e for e in res["artifact_manifest"] if e["kind"] == "payload_plane_wave_summary")
    summary = ArtifactStore().get_json(summary_entry["sha256"])
    assert summary["total_energy_hartree"] == pytest.approx(res["total_energy_hartree"], abs=1e-12)
    assert summary["energy_terms_hartree"] == res["energy_terms_hartree"]
    assert summary["ewald"] == res["ewald"]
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


def test_plane_wave_ewald_matches_madelung_alpha_independence_and_translation():
    pytest.importorskip("numpy")
    from kubona.chemistry.plane_wave import _ewald_ion_energy

    cell = [[1.0, 0.0, 0.0], [0.0, 1.0, 0.0], [0.0, 0.0, 1.0]]
    # Point charge +1 in a simple-cubic cell with uniform neutralizing background:
    # E = -1/2 * 2.837297479... / L (Madelung constant for sc Wigner crystal).
    single = [_ewald_ion_energy(cell, [[0.0, 0.0, 0.0]], [1.0], alpha=a)["total_hartree"]
              for a in (1.5, 2.0, 2.5, 3.0)]
    for value in single:
        assert value == pytest.approx(-0.5 * 2.837297479, abs=1e-8)
    # CsCl (+/- pair at cube corner and body center) has Madelung constant
    # 1.762674773... with nearest-neighbour distance sqrt(3)/2.
    cscl = [_ewald_ion_energy(cell, [[0.0, 0.0, 0.0], [0.5, 0.5, 0.5]], [1.0, -1.0], alpha=a)["total_hartree"]
            for a in (1.5, 2.0, 2.5)]
    expected_cscl = -1.762674773 / (math.sqrt(3.0) / 2.0)
    for value in cscl:
        assert value == pytest.approx(expected_cscl, abs=1e-7)
    # Lattice-vector translation and atom ordering leave the energy unchanged.
    shifted = _ewald_ion_energy(cell, [[1.0, 0.0, 0.0], [1.5, 0.5, 0.5]], [1.0, -1.0])
    swapped = _ewald_ion_energy(cell, [[0.5, 0.5, 0.5], [0.0, 0.0, 0.0]], [-1.0, 1.0])
    assert shifted["total_hartree"] == pytest.approx(expected_cscl, abs=1e-7)
    assert swapped["total_hartree"] == pytest.approx(expected_cscl, abs=1e-7)
    assert _ewald_ion_energy(cell, [[0.0, 0.0, 0.0]], [0.0])["total_hartree"] == pytest.approx(0.0, abs=1e-14)
    # Gradient-scaled cubic cell: energy scales inversely with lattice length.
    cell2 = [[2.0, 0.0, 0.0], [0.0, 2.0, 0.0], [0.0, 0.0, 2.0]]
    assert _ewald_ion_energy(cell2, [[0.0, 0.0, 0.0]], [1.0])["total_hartree"] == pytest.approx(
        -0.5 * 2.837297479 / 2.0, abs=1e-8)


def test_plane_wave_neutral_total_energy_and_mermin_free_energy(tmp_path, monkeypatch):
    pytest.importorskip("numpy")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    # Neutral H2 with short-range Gaussian local pseudopotential (2 ions charge 1, 2 electrons).
    gauss = {
        "cell_angstrom": _cell(4.0),
        "atoms": [
            {"charge": 1, "symbol": "H", "fractional": [0.0, 0.0, 0.0]},
            {"charge": 1, "symbol": "H", "fractional": [0.0, 0.0, 0.25]},
        ],
        "kpoints_mesh": [1, 1, 1], "cutoff_hartree": 4.0, "n_electrons": 2,
        "pseudopotential": {"model": "gaussian", "depth_hartree": 0.5, "sigma_bohr": 0.8},
        "max_iterations": 40, "mixing": 0.35, "tolerance": 1e-6,
    }
    gas = run_plane_wave_dft(gauss)
    assert gas["success"] is True, gas
    assert gas["total_energy_hartree"] is not None
    assert gas["free_energy_hartree"] == pytest.approx(gas["total_energy_hartree"], abs=1e-5)
    assert gas["total_energy_refusal"] is None
    terms = gas["energy_terms_hartree"]
    assert terms["kinetic_hartree"] > 0.0
    assert terms["hartree_hartree"] > 0.0
    assert terms["xc_hartree"] < 0.0
    assert terms["local_external_hartree"] < 0.0
    assert terms["ion_ion_ewald_hartree"] < 0.0
    assert sum(terms[k] for k in (
        "kinetic_hartree", "hartree_hartree", "xc_hartree",
        "local_external_hartree", "ion_ion_ewald_hartree",
    )) == pytest.approx(terms["total_hartree"], abs=1e-12)
    assert gas["ewald"]["total_ion_charge"] == 2.0
    from kubona.chemistry.artifacts import ArtifactStore
    summary_entry = next(e for e in gas["artifact_manifest"] if e["kind"] == "payload_plane_wave_summary")
    summary = ArtifactStore().get_json(summary_entry["sha256"])
    assert summary["total_energy_hartree"] == pytest.approx(gas["total_energy_hartree"], abs=1e-12)
    assert summary["free_energy_hartree"] == pytest.approx(gas["free_energy_hartree"], abs=1e-12)
    assert summary["total_energy_refusal"] is None
    # Atom-order permutation is a symmetry of the total energy.
    swapped = run_plane_wave_dft({**gauss, "atoms": list(reversed(gauss["atoms"]))})
    assert swapped["success"] is True
    assert swapped["total_energy_hartree"] == pytest.approx(gas["total_energy_hartree"], abs=1e-8)
    # Empty-core neutral cell also evaluates finite total energy and Ewald ions.
    empty = {
        **gauss,
        "pseudopotential": {"model": "empty_core", "core_radius_bohr_default": 1.0},
    }
    ec = run_plane_wave_dft(empty)
    assert ec["success"] is True, ec
    assert math.isfinite(ec["total_energy_hartree"])
    assert ec["energy_terms_hartree"]["ion_ion_ewald_hartree"] == pytest.approx(
        gas["energy_terms_hartree"]["ion_ion_ewald_hartree"], abs=1e-8)
    assert ec["total_energy_hartree"] != pytest.approx(gas["total_energy_hartree"], abs=1e-5)
    # Fermi-Dirac smearing: free energy is Mermin F = E - kBT*S and remains finite on a metal.
    hot = run_plane_wave_dft({**gauss, "smearing_hartree": 0.1})
    assert hot["success"] is True, hot
    assert hot["smearing_method"] == "fermi_dirac"
    assert hot["electronic_entropy_kb"] > 0.0
    assert hot["total_energy_hartree"] is not None and hot["free_energy_hartree"] is not None
    assert hot["free_energy_hartree"] == pytest.approx(
        hot["total_energy_hartree"] - 0.1 * hot["electronic_entropy_kb"], abs=1e-10)
    assert hot["free_energy_hartree"] < hot["total_energy_hartree"]
    assert hot["energy_terms_hartree"]["entropy_kb"] == pytest.approx(hot["electronic_entropy_kb"], abs=1e-12)
    # Non-neutral cells explicitly refuse total/free energy instead of inventing a background.
    charged = {**gauss, "n_electrons": 1, "spin": 1}
    refused = run_plane_wave_dft(charged)
    assert refused["success"] is True
    assert refused["total_energy_hartree"] is None and refused["free_energy_hartree"] is None
    assert refused["energy_terms_hartree"] is None and refused["ewald"] is None
    assert "neutral cell" in refused["total_energy_refusal"]


def test_plane_wave_nonlocal_s_wave_gaussian_projectors_and_refusals(tmp_path, monkeypatch):
    pytest.importorskip("numpy")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    base = {
        "cell_angstrom": _cell(4.0),
        "atoms": [
            {"charge": 1, "symbol": "H", "fractional": [0.0, 0.0, 0.0]},
            {"charge": 1, "symbol": "H", "fractional": [0.0, 0.0, 0.25]},
        ],
        "kpoints_mesh": [1, 1, 1], "cutoff_hartree": 3.0, "n_electrons": 2,
        "pseudopotential": {"model": "gaussian", "depth_hartree": 0.5, "sigma_bohr": 0.8},
        "max_iterations": 40, "mixing": 0.35, "tolerance": 1e-6,
    }

    def proj(depth, atoms=None):
        out = {"projectors": [{"coefficient_hartree": depth, "width_bohr": 0.8}]}
        if atoms is not None:
            out["atom_indices"] = atoms
        return out

    baseline = run_plane_wave_dft(base)
    assert baseline["success"] is True, baseline
    assert baseline["nonlocal_pseudopotential"] is None
    assert baseline["nonlocal_projector_count"] == 0
    assert baseline["energy_terms_hartree"]["nonlocal_hartree"] == 0.0

    res = run_plane_wave_dft({**base, "nonlocal_pseudopotential": proj(0.01, [0])})
    assert res["success"] is True, res
    assert res["nonlocal_projector_count"] == 1
    spec = res["nonlocal_pseudopotential"]
    assert spec["form"] == "normalized_s_wave_gaussian_separable"
    assert spec["atom_indices"] == [0] and spec["total_projectors"] == 1
    terms = res["energy_terms_hartree"]
    assert terms["nonlocal_hartree"] > 0.0
    summed = sum(terms[k] for k in (
        "kinetic_hartree", "hartree_hartree", "xc_hartree",
        "local_external_hartree", "ion_ion_ewald_hartree", "nonlocal_hartree",
    ))
    assert summed == pytest.approx(terms["total_hartree"], abs=1e-12)
    assert terms["total_hartree"] == pytest.approx(res["total_energy_hartree"], abs=1e-12)
    assert "1 nonlocal s-wave projector" in res["method"]
    # Envelope theorem: dE/dD = <sum |beta><beta|> = E_nonlocal / D at converged orbitals.
    h = 1e-4
    plus = run_plane_wave_dft({**base, "nonlocal_pseudopotential": proj(0.01 + h, [0])})
    minus = run_plane_wave_dft({**base, "nonlocal_pseudopotential": proj(0.01 - h, [0])})
    assert plus["success"] and minus["success"]
    deriv = (plus["total_energy_hartree"] - minus["total_energy_hartree"]) / (2.0 * h)
    expectation = terms["nonlocal_hartree"] / 0.01
    assert expectation > 0.0
    assert deriv == pytest.approx(expectation, abs=5e-6)
    # Attractive (negative) projectors lower the total energy.
    neg = run_plane_wave_dft({**base, "nonlocal_pseudopotential": proj(-0.02, [0])})
    assert neg["success"] is True, neg
    assert neg["energy_terms_hartree"]["nonlocal_hartree"] < 0.0
    assert neg["total_energy_hartree"] < baseline["total_energy_hartree"]
    # Translating the projected atom by a lattice vector leaves the periodic result invariant.
    shifted = run_plane_wave_dft({
        **base,
        "atoms": [{"charge": 1, "symbol": "H", "fractional": [1.0, 0.0, 0.0]},
                  {"charge": 1, "symbol": "H", "fractional": [0.0, 0.0, 0.25]}],
        "nonlocal_pseudopotential": proj(0.01, [0]),
    })
    assert shifted["success"] is True, shifted
    assert shifted["total_energy_hartree"] == pytest.approx(res["total_energy_hartree"], abs=1e-8)
    assert shifted["homo_hartree"] == pytest.approx(res["homo_hartree"], abs=1e-8)
    # Multiple explicit projectors are bounded and accepted.
    multi = run_plane_wave_dft({
        **base,
        "nonlocal_pseudopotential": {
            "projectors": [
                {"coefficient_hartree": 0.01, "width_bohr": 0.8},
                {"coefficient_hartree": -0.004, "width_bohr": 0.4},
            ],
            "atom_indices": [0],
        },
    })
    assert multi["success"] is True and multi["nonlocal_projector_count"] == 2
    # Deterministic repeat.
    repeat = run_plane_wave_dft({**base, "nonlocal_pseudopotential": proj(0.01, [0])})
    assert repeat["success"] is True
    assert repeat["total_energy_hartree"] == pytest.approx(res["total_energy_hartree"], abs=1e-10)
    # Refusals fail closed on malformed/unsupported projector inputs.
    bad_specs = [
        {}, {"projectors": []}, {"projectors": [{"coefficient_hartree": 60.0, "width_bohr": 0.8}]},
        {"projectors": [{"coefficient_hartree": 0.01, "width_bohr": 0.01}]},
        {"projectors": [{"coefficient_hartree": 0.01, "width_bohr": 0.8, "extra": 1}]},
        {"projectors": [{"coefficient_hartree": 0.01, "width_bohr": 0.8}], "atom_indices": [2]},
        {"projectors": [{"coefficient_hartree": 0.01, "width_bohr": 0.8}], "atom_indices": [0, 0]},
        {"projectors": [{"coefficient_hartree": 0.01, "width_bohr": 0.8}] * 5},
        {"projectors": [{"coefficient_hartree": 0.01, "width_bohr": 0.8}], "unknown": True},
    ]
    for bad in bad_specs:
        out = run_plane_wave_dft({**base, "nonlocal_pseudopotential": bad})
        assert out["success"] is False, (bad, out)
        assert out["error_code"] in ("invalid_problem", "unsupported_input", "resource_constraint")

def test_plane_wave_nonlocal_higher_l_solid_harmonic_projectors(tmp_path, monkeypatch):
    pytest.importorskip("numpy")
    from kubona.chemistry.plane_wave import (
        _NONLOCAL_HARMONICS,
        _gaussian_moment_integral,
        _normalized_solid_harmonic,
    )

    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    # Real solid-harmonic bases are complete orthonormal sets under the Gaussian metric.
    sigma = 0.8
    for l_val in range(4):
        assert len(_NONLOCAL_HARMONICS[l_val]) == 2 * l_val + 1
        normalized = [_normalized_solid_harmonic(l_val, idx, sigma)[1] for idx in range(2 * l_val + 1)]
        for i, pi in enumerate(normalized):
            for j, pj in enumerate(normalized):
                overlap = 0.0
                for e1, c1 in pi:
                    for e2, c2 in pj:
                        overlap += c1 * c2 * _gaussian_moment_integral(
                            (e1[0] + e2[0], e1[1] + e2[1], e1[2] + e2[2]), sigma)
                expected = 1.0 if i == j else 0.0
                assert overlap == pytest.approx(expected, abs=1e-12)

    base = {
        "cell_angstrom": _cell(4.0),
        "atoms": [
            {"charge": 1, "symbol": "H", "fractional": [0.0, 0.0, 0.0]},
            {"charge": 1, "symbol": "H", "fractional": [0.0, 0.0, 0.25]},
        ],
        "kpoints_mesh": [1, 1, 1], "cutoff_hartree": 3.0, "n_electrons": 2,
        "pseudopotential": {"model": "gaussian", "depth_hartree": 0.5, "sigma_bohr": 0.8},
        "max_iterations": 40, "mixing": 0.35, "tolerance": 1e-6,
    }

    def nl(l_val, depth=0.01, atoms=(0,)):
        return {"projectors": [
            {"coefficient_hartree": depth, "width_bohr": 0.8, "angular_momentum": l_val}
        ], "atom_indices": list(atoms)}

    baseline = run_plane_wave_dft(base)
    assert baseline["success"] is True, baseline
    for l_val, name_list in (
        (1, ["px", "py", "pz"]),
        (2, ["dxy", "dyz", "dxz", "dx2-y2", "d3z2-r2"]),
        (3, ["fx3", "fy3", "fz3", "fxyz", "fx(y2-z2)", "fy(z2-x2)", "fz(x2-y2)"]),
    ):
        spec = {**base, "nonlocal_pseudopotential": nl(l_val)}
        res = run_plane_wave_dft(spec)
        assert res["success"] is True, res
        assert res["nonlocal_projector_count"] == 2 * l_val + 1
        spec_out = res["nonlocal_pseudopotential"]
        assert spec_out["form"] == "normalized_solid_harmonic_gaussian_separable"
        assert spec_out["angular_momenta"] == [l_val]
        assert spec_out["total_projectors"] == 2 * l_val + 1
        assert [p["harmonic"] for p in spec_out["components"]] == name_list
        terms = res["energy_terms_hartree"]
        # Positive semidefinite separable projector coefficient -> non-negative energy.
        assert terms["nonlocal_hartree"] >= 0.0
        summed_terms = sum(terms[k] for k in (
            "kinetic_hartree", "hartree_hartree", "xc_hartree",
            "local_external_hartree", "ion_ion_ewald_hartree", "nonlocal_hartree",
        ))
        assert summed_terms == pytest.approx(terms["total_hartree"], abs=1e-10)
        # Envelope theorem holds for the whole l-subspace projector: dE/dD = E_nl / D.
        h = 1e-4
        plus = run_plane_wave_dft({**base, "nonlocal_pseudopotential": nl(l_val, 0.01 + h)})
        minus = run_plane_wave_dft({**base, "nonlocal_pseudopotential": nl(l_val, 0.01 - h)})
        assert plus["success"] and minus["success"]
        deriv = (plus["total_energy_hartree"] - minus["total_energy_hartree"]) / (2.0 * h)
        assert deriv == pytest.approx(terms["nonlocal_hartree"] / 0.01, abs=5e-6)
        # Attractive channel lowers the energy; periodic lattice translation invariant.
        neg = run_plane_wave_dft({**base, "nonlocal_pseudopotential": nl(l_val, -0.01)})
        assert neg["success"] is True, neg
        assert neg["energy_terms_hartree"]["nonlocal_hartree"] <= 0.0
        assert neg["total_energy_hartree"] <= baseline["total_energy_hartree"]
        shifted = run_plane_wave_dft({
            **base,
            "atoms": [
                {"charge": 1, "symbol": "H", "fractional": [1.0, 0.0, 0.0]},
                {"charge": 1, "symbol": "H", "fractional": [0.0, 0.0, 0.25]},
            ],
            "nonlocal_pseudopotential": nl(l_val, 0.01, [0]),
        })
        assert shifted["success"] is True, shifted
        assert shifted["total_energy_hartree"] == pytest.approx(res["total_energy_hartree"], abs=1e-7)
        assert shifted["homo_hartree"] == pytest.approx(res["homo_hartree"], abs=1e-7)
        repeat = run_plane_wave_dft(spec)
        assert repeat["total_energy_hartree"] == pytest.approx(res["total_energy_hartree"], abs=1e-10)

    # Combined s+p+d+f saturates the 16-atomic-projector cap for one atom.
    combined = run_plane_wave_dft({
        **base,
        "nonlocal_pseudopotential": {"projectors": [
            {"coefficient_hartree": 0.01, "width_bohr": 0.8, "angular_momentum": l_val}
            for l_val in range(4)
        ], "atom_indices": [0]},
    })
    assert combined["success"] is True, combined
    assert combined["nonlocal_projector_count"] == 16
    assert combined["nonlocal_pseudopotential"]["angular_momenta"] == [0, 1, 2, 3]
    assert combined["nonlocal_pseudopotential"]["total_projectors"] == 16
    assert "16 nonlocal solid-harmonic projector" in combined["method"]
    two_atoms = run_plane_wave_dft({
        **base,
        "nonlocal_pseudopotential": {"projectors": [
            {"coefficient_hartree": 0.01, "width_bohr": 0.8, "angular_momentum": l_val}
            for l_val in range(4)
        ], "atom_indices": [0, 1]},
    })
    assert two_atoms["success"] is False and two_atoms["error_code"] == "resource_constraint"

    # Fail closed: unsupported l>=4 and malformed angular-momentum values.
    high_l = run_plane_wave_dft({**base, "nonlocal_pseudopotential": nl(4)})
    assert high_l["success"] is False and high_l["error_code"] == "unsupported_method"
    for bad_l in (True, "1", 1.0, -1, None):
        bad = run_plane_wave_dft({**base, "nonlocal_pseudopotential": {
            "projectors": [{"coefficient_hartree": 0.01, "width_bohr": 0.8, "angular_momentum": bad_l}],
        }})
        assert bad["success"] is False and bad["error_code"] == "invalid_problem", (bad_l, bad)
