import { API_BASE, apiFetch } from './api';

export type Mission = {
  mission_id: string;
  objective: string;
  domain: string;
  status: string;
  blocker?: string;
  spent_usd?: number;
  steps?: unknown[];
  report?: { signed?: boolean; success?: string; report_sha256?: string };
};

/** Read the server-owned mission documents for one session. */
export async function fetchMissions(sessionId: string): Promise<Mission[]> {
  const res = await apiFetch(
    `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/missions`,
  );
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  const body = (await res.json()) as { missions?: Mission[] };
  return body.missions ?? [];
}
