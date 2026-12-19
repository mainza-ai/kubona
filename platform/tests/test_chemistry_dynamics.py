"""C2.8 bounded finite-difference vibrational analysis tests."""

from __future__ import annotations

import pytest

from kubona.chemistry import run_vibrational_analysis


def _h2(**extra):
    spec = {
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": "H2", "charge": 0, "spin": 0,
                   "geometry": {"format": "atom", "data": "H 0 0 0; H 0 0 0.7414"}},
        "method": {"driver": "rhf", "basis": "sto-3g"},
    }
    spec.update(extra)
    return spec


def test_h2_harmonic_frequency_is_real_and_provenanced(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    res = run_vibrational_analysis(_h2(), displacement_angstrom=0.005)
    assert res["success"] is True, res
    assert res["kind"] == "vibrational_analysis"
    assert res["n_atoms"] == 2 and res["n_internal_modes"] == 1
    assert len(res["real_frequencies_cm1"]) == 1
    freq = res["real_frequencies_cm1"][0]
    # RHF/STO-3G harmonic H2 stretch is thousands of cm^-1 (model value, not experiment).
    assert 2500.0 < freq < 6500.0, freq
    assert res["measured"] is False and res["hardware"] is False and res["claimable"] is False
    assert res["provenance_schema"] == "kubona.chemistry.provenance/v1"
    assert res["stationary_geometry"] is False  # 0.7414 A has non-zero RHF/STO-3G gradient
    assert res["gradient_norm_hartree_per_angstrom"] >= 0.0
    # Stretched diatomics soften (lower frequency) on the repulsive side.
    stretched = run_vibrational_analysis(
        _h2(system={**_h2()["system"], "geometry": {"format": "atom", "data": "H 0 0 0; H 0 0 1.2"}}),
        displacement_angstrom=0.005,
    )
    assert stretched["success"] is True
    assert stretched["real_frequencies_cm1"][0] < freq
    # In minimal-basis RHF the curvature turns negative at strong stretch;
    # the analyzer reports it as imaginary, not a fabricated real mode.
    broken = run_vibrational_analysis(
        _h2(system={**_h2()["system"], "geometry": {"format": "atom", "data": "H 0 0 0; H 0 0 1.6"}}),
        displacement_angstrom=0.005,
    )
    assert broken["success"] is True
    assert broken["imaginary_frequencies_cm1"] and not broken["real_frequencies_cm1"]


def test_vibrational_refusals_are_explicit():
    pytest.importorskip("pyscf")
    bad_atoms = run_vibrational_analysis({
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": "H2O", "charge": 0, "spin": 0,
                   "geometry": {"format": "atom", "data": "O 0 0 0; H 0 0.757 0.586; H 0 -0.757 0.586"}},
        "method": {"driver": "rhf", "basis": "sto-3g"},
    })
    # 3 atoms is supported (3 internal modes for bent molecule).
    assert bad_atoms["success"] is True
    assert bad_atoms["n_internal_modes"] == 3
    too_many = run_vibrational_analysis({
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": "CH4", "charge": 0, "spin": 0,
                   "geometry": {"format": "atom", "data": "C 0 0 0; H 0.63 0.63 0.63; H 0.63 -0.63 -0.63; H -0.63 0.63 -0.63; H -0.63 -0.63 0.63"}},
        "method": {"driver": "rhf", "basis": "sto-3g"},
    })
    assert too_many["success"] is False and too_many["error_code"] == "unsupported_input"
    bad_solvent = run_vibrational_analysis(_h2(method={"driver": "rhf", "basis": "sto-3g", "solvent": "unobtainium"}))
    assert bad_solvent["success"] is False and bad_solvent["error_code"] == "unsupported_input"
    bad_eps = run_vibrational_analysis(_h2(
        method={"driver": "rhf", "basis": "sto-3g", "solvent": {"eps": 1.0}}))
    assert bad_eps["success"] is False and bad_eps["error_code"] == "unsupported_input"
    bad_basis = run_vibrational_analysis(_h2(method={"driver": "rhf", "basis": "made-up"}))
    assert bad_basis["success"] is False and bad_basis["error_code"] == "unsupported_basis"


def _water_spec(**extra):
    spec = {
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": "H2O", "charge": 0, "spin": 0,
                   "geometry": {"format": "atom", "data": "O 0 0 0; H 0.757 0.586 0; H -0.757 0.586 0"}},
        "method": {"driver": "rhf", "basis": "sto-3g"},
    }
    spec.update(extra)
    return spec


def test_vibrational_analysis_ief_pcm_water_and_custom_solvent():
    pytest.importorskip("pyscf")
    gas = run_vibrational_analysis(_water_spec(), displacement_angstrom=0.005)
    aqueous = run_vibrational_analysis(
        _water_spec(method={"driver": "rhf", "basis": "sto-3g", "solvent": "water"}),
        displacement_angstrom=0.005,
    )
    assert gas["success"] is True and aqueous["success"] is True, (gas, aqueous)
    assert gas["environment_model"] == "gas_phase" and gas["solvent"] is None and gas["solvent_eps"] is None
    assert aqueous["environment_model"] == "IEF-PCM"
    assert aqueous["solvent"] == "water" and aqueous["solvent_eps"] == pytest.approx(78.3553)
    assert "IEF-PCM" in aqueous["method"] and "water" in aqueous["method"]
    assert "IEF-PCM" in aqueous["limitations"]
    # Reaction-field solvation stabilizes the polar solute at the same geometry.
    assert aqueous["total_energy_hartree"] < gas["total_energy_hartree"] - 1e-4
    assert len(aqueous["frequencies_cm1"]) == 3
    assert all(w == w and abs(w) < 1e9 for w in aqueous["frequencies_cm1"])
    assert aqueous["frequencies_cm1"] != gas["frequencies_cm1"]
    assert aqueous["provenance"]["normalized_method"]["basis"] == "sto-3g"
    assert aqueous["measured"] is False and aqueous["hardware"] is False and aqueous["claimable"] is False
    # Explicit custom dielectric constant follows the same shared solvent contract.
    custom = run_vibrational_analysis(_water_spec(
        method={"driver": "rhf", "basis": "sto-3g", "solvent": {"eps": 2.0}}),
        displacement_angstrom=0.005,
    )
    assert custom["success"] is True
    assert custom["environment_model"] == "IEF-PCM"
    assert custom["solvent"] == "custom" and custom["solvent_eps"] == 2.0
    assert aqueous["total_energy_hartree"] < custom["total_energy_hartree"] < gas["total_energy_hartree"]
