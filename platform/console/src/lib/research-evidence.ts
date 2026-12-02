import {
  fetchResearchCatalog,
  runResearchOperation,
  type ResearchCapabilityRecord,
} from './api';

export type ResearchCapability = ResearchCapabilityRecord;

/** Read the backend-measured research capability catalogue (Go kernel). */
export async function fetchResearchCapabilities(): Promise<ResearchCapability[]> {
  const { go } = await fetchResearchCatalog();
  return go;
}

/** Read both Go kernel and Python bridged worker capability catalogues. */
export async function fetchAllResearchCapabilities(): Promise<{
  go: ResearchCapability[];
  python: string[];
}> {
  return fetchResearchCatalog();
}

/** Execute a pure-computation Go or bridged Python PRA research operation. */
export async function runResearchEvidenceOp(
  kind: string,
  payload: Record<string, unknown>,
): Promise<{ ok: true; data: Record<string, unknown> } | { ok: false; error: string }> {
  return runResearchOperation(kind, payload);
}
