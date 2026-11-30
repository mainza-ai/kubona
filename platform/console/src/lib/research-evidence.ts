import { API_BASE, apiFetch } from './api';

export type ResearchCapability = {
  id: string;
  name: string;
  phase: string;
  status: string;
  description: string;
};

/** Read the backend-measured research capability catalogue. */
export async function fetchResearchCapabilities(): Promise<ResearchCapability[]> {
  const res = await apiFetch(`${API_BASE}/api/research/capabilities`);
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  const body = (await res.json()) as { go?: ResearchCapability[] };
  return body.go ?? [];
}
