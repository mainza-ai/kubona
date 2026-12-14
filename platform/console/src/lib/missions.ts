import { API_BASE } from './api';
import {
  cloneSessionMission,
  fetchSessionMissionReport,
  fetchSessionMissions,
  runMissionAction,
  saveSessionMission,
  type MissionCheckpointRecord,
  type MissionRecord,
  type MissionReportBundle,
  type MissionStepRecord,
} from './api';

export type Mission = MissionRecord;
export type { MissionReportBundle };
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

/** Same-origin/absolute URL for the mission event stream (supports since_seq resume). */
export function missionEventsUrl(sessionId: string, missionId: string, sinceSeq?: number): string {
  const base = `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/missions/${encodeURIComponent(missionId)}/events`;
  if (typeof sinceSeq === 'number' && Number.isFinite(sinceSeq) && sinceSeq > 0) {
    return `${base}?since_seq=${Math.floor(sinceSeq)}`;
  }
  return base;
}

/** Clone a terminal (or any) mission into a fresh draft, optionally from a checkpoint. */
export async function cloneMission(
  sessionId: string,
  missionId: string,
  options?: { missionId?: string; fromCheckpoint?: string },
): Promise<{ ok: true; mission_id: string; status: string } | { ok: false; error: string }> {
  return cloneSessionMission(sessionId, missionId, options);
}

/** Read the server-signed mission report and its steps/checkpoints. */
export async function fetchMissionReport(
  sessionId: string,
  missionId: string,
): Promise<{ ok: true; data: MissionReportBundle } | { ok: false; error: string }> {
  return fetchSessionMissionReport(sessionId, missionId);
}

/** Execute a server-owned mission lifecycle transition or step action. */
export async function missionAction(
  sessionId: string,
  missionId: string,
  action: 'start' | 'pause' | 'resume' | 'stop' | 'complete' | 'run' | 'approve' | 'step' | 'checkpoint' | 'clone' | 'retry',
  body?: Record<string, unknown>,
): Promise<{ ok: true; data: Record<string, unknown> } | { ok: false; error: string }> {
  return runMissionAction(sessionId, missionId, action, body);
}
