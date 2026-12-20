// Generated from platform/contracts/chemistry-claim-policy-v1.json.
// Do not hand-edit; run python3 scripts/generate-chemistry-claim-policy.py --write.
export const CHEMISTRY_CLAIM_POLICY_VERSION = "2026-12-20";
export const CHEMISTRY_NON_CLAIMABLE_KINDS = [
  "chem_bio_lead",
  "chemistry_active_space",
  "chemistry_aimd",
  "chemistry_export",
  "chemistry_harness",
  "chemistry_nmr",
  "chemistry_pbc_dft",
  "chemistry_qpe",
  "chemistry_skqd",
  "chemistry_sqdrift",
  "classical_challenger",
  "embedding_offline",
  "periodic_band_gap",
  "periodic_pbc_dft",
  "plane_wave_dft",
  "qec_chemistry",
  "qse_offline",
  "sqd_offline",
  "vibrational_analysis",
] as const;
export type ChemistryNonClaimableKind = (typeof CHEMISTRY_NON_CLAIMABLE_KINDS)[number];
export function isChemistryNonClaimableKind(kind: string): boolean {
  return (CHEMISTRY_NON_CLAIMABLE_KINDS as readonly string[]).includes(kind);
}
