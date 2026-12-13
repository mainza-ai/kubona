// Lab administration facade: member CRUD and lab-scoped manuscript/mission
// writes. Components consume this boundary instead of lib/api.
export {
  addLabMember,
  fetchLabMembers,
  revokeLabMember,
  saveSessionMission,
} from '@/lib/api';
export type { LabMember, LabMemberRole } from '@/lib/api';
