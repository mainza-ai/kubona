"""C2.1 TrimSQD/ExtSQD bounded subspace selectors on real active-space integrals."""

from __future__ import annotations

import pytest

from kubona.chemistry import run_sqd_frontier


def _h2_integrals():
    pytest.importorskip("pyscf")
    from pyscf import ao2mo, gto, mcscf, scf
    mol = gto.M(atom="H 0 0 0; H 0 0 0.7414", basis="sto-3g", verbose=0)
    mf = scf.RHF(mol).run()
    cas = mcscf.CASCI(mf, 2, 2)
    eref = float(cas.kernel()[0])
    h1, ecore = cas.get_h1eff()
    eri = ao2mo.restore(1, cas.get_h2eff(), 2)
    return h1, eri, float(ecore), eref


def test_extsqd_expands_from_hf_to_exact_h2_ground_state():
    h1, eri, ecore, eref = _h2_integrals()
    res = run_sqd_frontier({"0101": 500}, h1, eri, ecore, 1, 1,
                           method="ext", max_subspace_dim=4, iterations=2)
    assert res["ok"] is True
    assert res["method"] == "SQD-ExtSQD"
    # Base subspace is only HF (|1a,1b>): RHF energy above FCI.
    assert res["base_energy"] > res["energy"] + 0.01
    assert res["subspace_dim"] == 2
    assert res["energy"] == pytest.approx(eref, abs=1e-8)
    assert res["improvement_over_base_hartree"] > 0.02
    assert res["history"][0]["added"] == 1
    assert res["variational_upper_bound"] is True


def test_trimsqd_keeps_dominant_determinants_and_base_mode():
    h1, eri, ecore, eref = _h2_integrals()
    trim = run_sqd_frontier({"0101": 250, "1010": 250}, h1, eri, ecore, 1, 1,
                            method="trim", max_subspace_dim=2, iterations=2)
    assert trim["method"] == "SQD-TrimSQD"
    assert trim["subspace_dim"] == 2
    assert trim["energy"] == pytest.approx(eref, abs=1e-8)
    base = run_sqd_frontier({"0101": 250, "1010": 250}, h1, eri, ecore, 1, 1,
                            method="base", max_subspace_dim=4)
    assert base["method"] == "SQD-base"
    assert base["energy"] == pytest.approx(trim["energy"], abs=1e-10)
    with pytest.raises(ValueError):
        run_sqd_frontier({"0101": 10}, h1, eri, ecore, 1, 1, method="bogus")
    with pytest.raises(ValueError):
        run_sqd_frontier({}, h1, eri, ecore, 1, 1)
    with pytest.raises(ValueError):
        run_sqd_frontier({"0101": 10}, h1, eri, ecore, 2, -1)
