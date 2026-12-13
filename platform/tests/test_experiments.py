

def test_claimability_is_a_conjunction():
    """B-02: claimable = adequate model AND real anchor AND fresh calibration."""
    import sys
    from pathlib import Path

    _bridge = Path(__file__).resolve().parents[1] / "bridge"
    if str(_bridge) not in sys.path:
        sys.path.insert(0, str(_bridge))
    from experiments import _claimability

    claimable, chemical, basis = _claimability(
        model_adequate=True, fci_exact_energy=-1.137, calibration_fresh=True, delta_mha=1.0,
    )
    assert claimable is True and chemical is True
    assert basis == {"model_adequate": True, "anchor_present": True, "calibration_fresh": True}

    for kwargs in (
        {"model_adequate": False, "fci_exact_energy": -1.137, "calibration_fresh": True, "delta_mha": 1.0},
        {"model_adequate": True, "fci_exact_energy": 0.0, "calibration_fresh": True, "delta_mha": 1.0},
        {"model_adequate": True, "fci_exact_energy": -1.137, "calibration_fresh": False, "delta_mha": 1.0},
    ):
        assert _claimability(**kwargs)[0] is False, kwargs
    # Chemical accuracy additionally needs the delta inside the limit.
    assert _claimability(model_adequate=True, fci_exact_energy=-1.137, calibration_fresh=True, delta_mha=2.0)[1] is False
