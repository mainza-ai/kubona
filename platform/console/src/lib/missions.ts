import {
  fetchSessionMissions,
  runMissionAction,
  saveSessionMission,
  type MissionCheckpointRecord,
  type MissionRecord,
  type MissionStepRecord,
} from './api';

export type Mission = MissionRecord;
export type MissionStep = MissionStepRecord;
export type MissionCheckpoint = MissionCheckpointRecord;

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

/** Execute a server-owned mission lifecycle transition or step action. */
export async function missionAction(
  sessionId: string,
  missionId: string,
  action: 'start' | 'pause' | 'resume' | 'stop' | 'approve' | 'step' | 'checkpoint',
  body?: Record<string, unknown>,
): Promise<{ ok: true; data: Record<string, unknown> } | { ok: false; error: string }> {
  return runMissionAction(sessionId, missionId, action, body);
}
