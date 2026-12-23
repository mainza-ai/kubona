# BioAlign CC0 worked-example fixtures

Source: `anthropics/via-align` at commit `429759f549cd9c59c501ae5212abb82da886b916`
(`example/1mbo.cif` and `example/1ash.cif`). Both are wwPDB entries (sperm whale
myoglobin 1MBO chain A, 153 residues; *Ascaris* haemoglobin 1ASH chain A, 147
residues) released under CC0 1.0, as documented in that repository and in
`dev-docs/bio-align/02-via-align-deep-dive.md`.

- `1mbo.cif`: SHA-256 `74e4c55124cda768796f3f448a442365c2a111ddfa90dd052b3516b30898d496`
- `1ash.cif`: SHA-256 `cf4370653c997832eb0aab7365511d7d0f113de1b9f6b7f32698a58a0a74b6d6`

Used only by `platform/tests/test_bioalign.py` as a real multi-structure
benchmark fixture. Kubona's alignment is a clean-room NumPy implementation;
no via-align code or weights are copied.
