import {
  fetchSessionMissions,
  saveSessionMission,
  type MissionRecord,
  type MissionStepRecord,
} from './api';

export type Mission = MissionRecord;
export type MissionStep = MissionStepRecord;

/** Read the server-owned mission documents for one session (contract-validated). */
export async function fetchMissions(sessionId: string): Promise<Mission[]> {
  return fetchSessionMissions(sessionId);
}

/** Save or update a server-owned mission document for one session. */
export async function saveMission(
  sessionId: string,
  mission: Record<string, unknown>,
): Promise<{ ok: true; mission_id: string } | { ok: false; error: string }> {
  return saveSessionMission(sessionId, mission);
}
