import { contractWithSchema, type ResponseSchema } from './responseContract';

const any: ResponseSchema = { type: 'any' };
const str: ResponseSchema = { type: 'string' };
const num: ResponseSchema = { type: 'number' };
const bool: ResponseSchema = { type: 'boolean' };
const obj = (
  properties: Record<string, ResponseSchema> = {},
  required: string[] = Object.keys(properties),
): ResponseSchema => ({ type: 'object', properties, required });
const arr = (items: ResponseSchema): ResponseSchema => ({ type: 'array', items });

export const READINESS_SCHEMAS = {
  'onboarding.checklist': obj({
    ok: bool,
    launch_ready: bool,
    items: arr(obj({
      id: str,
      label: str,
      status: str,
      detail: str,
      remediation: str,
      docs: str,
    })),
    counts: obj({ ok: num, warn: num, action_required: num }),
    lab_mode: obj({ single_lab_declared: bool, single_lab_effective: bool }),
  }),
  'crypto.posture': obj({
    ok: bool,
    policy: obj({
      v: num,
      type: str,
      policy_path: str,
      policy_sha256: str,
      approved: obj(),
      forbidden: arr(str),
      metadata_required: arr(str),
      migration_targets: obj(),
    }),
    cbom: obj({
      available: bool,
      error: str,
      bom_format: str,
      spec_version: str,
      serial_number: str,
      component_count: num,
      quantum_status: obj(),
      asset_types: obj(),
      assets: arr(obj({ name: str, ref: str, asset_type: str, primitive: str, quantum_status: str })),
    }),
  }),
  'crypto.audit.reports': obj({
    ok: bool,
    reports: arr(any),
    latest: any,
  }, ['ok', 'reports']),
} satisfies Record<string, ResponseSchema>;

export function contractReadiness<T>(name: keyof typeof READINESS_SCHEMAS, value: T): T {
  return contractWithSchema(name, READINESS_SCHEMAS[name], value);
}
