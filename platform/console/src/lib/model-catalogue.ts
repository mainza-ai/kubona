// F-34: live model-catalogue drift. One predicate for the active model and
// every role assignment, so a typo'd id is visible before any run.

export interface CatalogueModel {
  id: string;
  provider: string;
}

/**
 * True when `model` is absent from the live catalogue of `provider`.
 *
 * Never cries wolf: an empty catalogue or a failed probe (recorded in
 * `errors`) means "unknown", not "drifted".
 */
export function modelDrift(
  provider: string,
  model: string,
  live: CatalogueModel[],
  errors: Record<string, string> = {},
): boolean {
  if (!provider || !model) return false;
  const models = live.filter((m) => m.provider === provider);
  if (models.length === 0 || errors[provider]) return false;
  return !models.some((m) => m.id === model);
}
