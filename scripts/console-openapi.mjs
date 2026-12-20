#!/usr/bin/env node
// Generate OpenAPI 3.1 for the modeled console endpoints from:
//   - platform/contracts/console-contract-inventory.json (paths/methods)
//   - platform/console/src/lib/responseContract.ts (response schemas)
//
// Unmodeled API functions are named explicitly at the document root; they are
// not silently presented as documented operations. Run --write to regenerate,
// --check to enforce freshness in CI.
import fs from 'node:fs';
import path from 'node:path';
import { createRequire } from 'node:module';
import { fileURLToPath } from 'node:url';

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const CONSOLE = path.join(ROOT, 'platform', 'console');
const INVENTORY = path.join(ROOT, 'platform', 'contracts', 'console-contract-inventory.json');
const CONTRACT = path.join(CONSOLE, 'src', 'lib', 'responseContract.ts');
const READINESS_CONTRACT = path.join(CONSOLE, 'src', 'lib', 'readinessContracts.ts');
const CHEMISTRY_OPERATIONS = path.join(ROOT, 'platform', 'contracts', 'chemistry-openapi-operations-v1.json');
const SERVER_OPERATIONS = path.join(ROOT, 'platform', 'contracts', 'server-openapi-operations-v1.json');
const OUT = path.join(ROOT, 'platform', 'contracts', 'console-openapi.json');
const TS_OUT = path.join(CONSOLE, 'src', 'lib', 'generated', 'openapi.ts');
const require = createRequire(path.join(CONSOLE, 'package.json'));
const ts = require('typescript');

function loadTsModule(file, deps = {}) {
  const source = fs.readFileSync(file, 'utf8');
  const js = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2020 },
  }).outputText;
  const mod = { exports: {} };
  const localRequire = (id) => (id in deps ? deps[id] : require(id));
  const fn = new Function('exports', 'require', 'module', '__filename', '__dirname', js);
  fn(mod.exports, localRequire, mod, file, path.dirname(file));
  return mod.exports;
}

function loadSchemas() {
  const base = loadTsModule(CONTRACT);
  if (!base.RESPONSE_SCHEMAS) throw new Error('RESPONSE_SCHEMAS missing');
  const readiness = loadTsModule(READINESS_CONTRACT, { './responseContract': base });
  if (!readiness.READINESS_SCHEMAS) throw new Error('READINESS_SCHEMAS missing');
  // Keep the historical component order (lazy readiness schemas were
  // originally adjacent to ops.science) so regenerating is diff-stable.
  const ordered = {};
  let inserted = false;
  for (const [name, schema] of Object.entries(base.RESPONSE_SCHEMAS)) {
    if (name === 'ops.science' && !inserted) {
      Object.assign(ordered, readiness.READINESS_SCHEMAS);
      inserted = true;
    }
    ordered[name] = schema;
  }
  if (!inserted) Object.assign(ordered, readiness.READINESS_SCHEMAS);
  return ordered;
}

function toJsonSchema(schema) {
  if (!schema || typeof schema !== 'object') return {};
  if (schema.type === 'any') return {};
  const out = { type: schema.type };
  if (schema.nullable) out.nullable = true;
  if (schema.required) out.required = schema.required;
  if (schema.properties) {
    out.properties = {};
    for (const [key, value] of Object.entries(schema.properties)) out.properties[key] = toJsonSchema(value);
  }
  if (schema.items) out.items = toJsonSchema(schema.items);
  return out;
}

function operationId(name) {
  return name.replace(/[^A-Za-z0-9_]/g, '_');
}

function typeName(name) {
  const clean = name.replace(/[^A-Za-z0-9]+/g, ' ').trim().split(/\s+/);
  const joined = clean.map((part) => part.charAt(0).toUpperCase() + part.slice(1)).join('');
  return /^[0-9]/.test(joined) ? `Schema${joined}` : joined || 'Schema';
}

function tsType(schema) {
  if (!schema || typeof schema !== 'object' || schema.type === 'any') return 'unknown';
  let base;
  switch (schema.type) {
    case 'string':
      base = 'string';
      break;
    case 'number':
    case 'integer':
      base = 'number';
      break;
    case 'boolean':
      base = 'boolean';
      break;
    case 'array':
      base = `${tsType(schema.items)}[]`;
      break;
    case 'object': {
      if (!schema.properties || Object.keys(schema.properties).length === 0) {
        base = 'Record<string, unknown>';
        break;
      }
      const required = new Set(schema.required || []);
      const fields = Object.entries(schema.properties)
        .map(([name, value]) => `  ${JSON.stringify(name)}${required.has(name) ? '' : '?'}: ${tsType(value)};`)
        .join('\n');
      base = `{\n${fields}\n}`;
      break;
    }
    default:
      base = 'unknown';
  }
  return schema.nullable ? `${base} | null` : base;
}

function requestOperationNames() {
  const used = new Set();
  const pattern = /(?:requestOperation|postTenantMutation)\(\s*['"]([A-Za-z0-9_]+)['"]/g;
  const walk = (dir) => {
    for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
      const full = path.join(dir, entry.name);
      if (entry.isDirectory()) walk(full);
      else if (/\.(ts|tsx)$/.test(entry.name)) {
        const text = fs.readFileSync(full, 'utf8');
        for (const match of text.matchAll(pattern)) used.add(match[1]);
      }
    }
  };
  walk(path.join(CONSOLE, 'src'));
  return used;
}

function renderTypes(components, operations) {
  const lines = [
    '// Generated by scripts/console-openapi.mjs. Do not edit.',
    '// Source: platform/contracts/console-openapi.json + responseContract schemas.',
    '',
  ];
  for (const [name, schema] of Object.entries(components)) {
    lines.push(`export type ${typeName(name)} = ${tsType(schema)};`, '');
  }
  // Only operations actually dispatched through requestOperation need a
  // runtime table entry; the full inventory stays in console-openapi.json.
  // Unused entries (~160) otherwise ship in the first-load bundle.
  const used = requestOperationNames();
  const runtime = operations.filter((op) => used.has(op.operationId));
  lines.push('export type ApiOperationResponse = {');
  for (const op of runtime) {
    lines.push(`  ${op.operationId}: ${typeName(op.contract)};`);
  }
  lines.push('};', '');
  lines.push('export const API_OPERATIONS = {');
  for (const op of runtime) {
    lines.push(`  ${op.operationId}: { method: ${JSON.stringify(op.method)}, path: ${JSON.stringify(op.path)}, response: ${JSON.stringify(op.contract)} },`);
  }
  lines.push('} as const;', '');
  lines.push('export type ApiOperationName = keyof typeof API_OPERATIONS;', '');
  return lines.join('\n');
}

const REQUEST_BODY_SCHEMAS = {
  'POST /api/tenants': {
    type: 'object',
    properties: {
      id: { type: 'string' },
      display_name: { type: 'string' },
      admin_pubkey_hex: { type: 'string' },
      spend_ceiling_usd: { type: 'number' },
      monthly_budget_usd: { type: 'number' },
    },
    required: ['id'],
  },
  'POST /api/sessions': {
    type: 'object',
    properties: {
      title: { type: 'string' },
      target_system: { type: 'string' },
      spend_limit_usd: { type: 'number' },
      tenant_id: { type: 'string' },
    },
    required: ['title'],
  },
  'POST /api/experiments': {
    type: 'object',
    properties: {
      session_id: { type: 'string' },
      kind: { type: 'string' },
      spec: { type: 'object' },
      budget_usd: { type: 'number' },
      request_id: { type: 'string' },
    },
    required: ['session_id', 'spec'],
  },
  'POST /api/discovery/plan': {
    type: 'object',
    properties: { goal: { type: 'string' } },
    required: ['goal'],
  },
  'POST /api/discovery/run': {
    type: 'object',
    properties: {
      session_id: { type: 'string' },
      goal: { type: 'string' },
      steps: { type: 'array', items: { type: 'object' } },
      step_timeout_s: { type: 'integer' },
      request_id: { type: 'string' },
      allow_failure: { type: 'boolean' },
    },
    required: ['session_id', 'steps'],
  },
  'POST /api/sessions/{sessionId}/hypotheses': {
    type: 'object',
    properties: {
      goal: { type: 'string' },
      count: { type: 'integer' },
      use_llm: { type: 'boolean' },
      statement: { type: 'string' },
      rationale: { type: 'string' },
      falsifier: { type: 'string' },
    },
  },
  'POST /api/sessions/{sessionId}/manuscripts': {
    type: 'object',
    properties: {
      title: { type: 'string' },
      build: { type: 'boolean' },
    },
  },
  'POST /api/discovery/pipeline': {
    type: 'object',
    properties: {
      session_id: { type: 'string' },
      candidates: { type: 'array', items: { type: 'object' } },
    },
  },
  'POST /api/sessions/{sessionId}/lab-knowledge': {
    type: 'object',
    properties: {
      kind: { type: 'string' },
      title: { type: 'string' },
      statement: { type: 'string' },
      evidence: { type: 'object' },
    },
    required: ['kind', 'statement'],
  },
  'POST /api/memory/retain': {
    type: 'object',
    properties: {
      session_id: { type: 'string' },
      content: { type: 'string' },
      bank: { type: 'string' },
      confidence: { type: 'number' },
    },
    required: ['session_id', 'content'],
  },
  'PUT /api/sessions/{sessionId}/autonomy': {
    type: 'object',
    properties: {
      agentic_enabled: { type: 'boolean' },
      stages: { type: 'object' },
      max_act_budget_usd: { type: 'number' },
    },
  },
};

function main() {
  const inventory = JSON.parse(fs.readFileSync(INVENTORY, 'utf8'));
  if (fs.existsSync(CHEMISTRY_OPERATIONS)) {
    const manifest = JSON.parse(fs.readFileSync(CHEMISTRY_OPERATIONS, 'utf8'));
    for (const op of manifest.operations || []) {
      if (op.request_schema) REQUEST_BODY_SCHEMAS[`${String(op.method).toUpperCase()} ${op.path}`] = op.request_schema;
    }
  }
  const schemas = loadSchemas();
  const components = {};
  for (const [name, schema] of Object.entries(schemas)) components[name] = toJsonSchema(schema);

  const paths = {};
  const used = new Map();
  const operations = [];
  for (const fn of inventory.modeled_functions) {
    if (!fn.path || !fn.method) continue;
    const rawPath = String(fn.path)
      .split('?')[0]
      .replace(/(?::|\$\{|\{)(?:qs|qstr|query|queryString)\}?$/g, '');
    const openapiPath = rawPath.replace(/:([A-Za-z0-9_]+)/g, '{$1}');
    paths[openapiPath] ??= {};
    const key = `${fn.method} ${openapiPath}`;
    if (used.has(key)) {
      const existing = used.get(key);
      if (existing !== fn.contract) {
        throw new Error(`console-openapi: ${key} has conflicting contracts ${existing} and ${fn.contract}`);
      }
      // Same REST operation, different client function: keep both names in
      // the generated operation map. OpenAPI still documents one operation.
      operations.push({ operationId: operationId(fn.function), method: fn.method.toLowerCase(), path: openapiPath, contract: fn.contract });
      continue;
    }
    used.set(key, fn.contract);
    operations.push({ operationId: operationId(fn.function), method: fn.method.toLowerCase(), path: openapiPath, contract: fn.contract });
    const params = [...openapiPath.matchAll(/\{([^}]+)\}/g)].map((m) => ({
      name: m[1],
      in: 'path',
      required: true,
      schema: { type: 'string' },
    }));
    const reqSchema = REQUEST_BODY_SCHEMAS[`${fn.method.toUpperCase()} ${openapiPath}`];
    paths[openapiPath][fn.method.toLowerCase()] = {
      operationId: operationId(fn.function),
      tags: [openapiPath.split('/')[2] || 'api'],
      ...(params.length ? { parameters: params } : {}),
      ...(reqSchema
        ? {
            requestBody: {
              required: true,
              content: { 'application/json': { schema: reqSchema } },
            },
          }
        : {}),
      responses: {
        '200': {
          description: `Response contract: ${fn.contract}`,
          content: {
            'application/json': {
              schema: { $ref: `#/components/schemas/${fn.contract}` },
            },
          },
        },
      },
    };
  }

  // Server-only routes (bearer/public rails the Console does not call
  // directly) are documented from the reviewed server manifest so the route
  // coverage gate can require every registered route to appear in OpenAPI.
  if (fs.existsSync(SERVER_OPERATIONS)) {
    const manifest = JSON.parse(fs.readFileSync(SERVER_OPERATIONS, 'utf8'));
    if (manifest.schema !== 'kubona.server.openapi-operations/v1') {
      throw new Error('console-openapi: unsupported server operation manifest schema');
    }
    const seenIds = new Set(operations.map((op) => op.operationId));
    for (const op of manifest.operations || []) {
      const method = String(op.method || '').toLowerCase();
      const openapiPath = String(op.path || '');
      const opId = String(op.operation_id || '');
      if (!opId || !openapiPath.startsWith('/') || !['get', 'post', 'put', 'patch', 'delete'].includes(method)) {
        throw new Error(`console-openapi: malformed server operation ${JSON.stringify(op)}`);
      }
      if (seenIds.has(opId)) {
        throw new Error(`console-openapi: duplicate operationId ${opId}`);
      }
      seenIds.add(opId);
      paths[openapiPath] ??= {};
      if (paths[openapiPath][method]) {
        const existing = paths[openapiPath][method];
        if (existing['x-contract'] !== op.contract) {
          throw new Error(`console-openapi: ${method.toUpperCase()} ${openapiPath} conflicts with existing operation`);
        }
        continue;
      }
      const params = [...openapiPath.matchAll(/\{([^}]+)\}/g)].map((m) => ({
        name: m[1],
        in: 'path',
        required: true,
        schema: { type: 'string' },
      }));
      const reqSchema = op.request_schema || REQUEST_BODY_SCHEMAS[`${method.toUpperCase()} ${openapiPath}`];
      let response;
      if (op.contract) {
        response = {
          description: `Response contract: ${op.contract}`,
          content: {
            'application/json': {
              schema: { $ref: `#/components/schemas/${op.contract}` },
            },
          },
        };
      } else if (op.response_content_type && op.response_schema) {
        response = {
          description: `Non-JSON response (${op.response_content_type})`,
          content: {
            [op.response_content_type]: { schema: op.response_schema },
          },
        };
      } else {
        throw new Error(`console-openapi: server operation ${opId} needs contract or response_content_type+response_schema`);
      }
      paths[openapiPath][method] = {
        operationId: opId,
        tags: [openapiPath.split('/')[2] || 'api'],
        ...(params.length ? { parameters: params } : {}),
        ...(reqSchema
          ? {
              requestBody: {
                required: true,
                content: { 'application/json': { schema: reqSchema } },
              },
            }
          : {}),
        responses: { '200': response },
        ...(op.contract ? { 'x-contract': op.contract } : {}),
      };
      operations.push({ operationId: opId, method, path: openapiPath, contract: op.contract || null });
    }
  }

  const doc = {
    openapi: '3.1.0',
    info: {
      title: 'Kubona Console API',
      version: '1.0.0',
      description:
        'Generated from the console contract inventory. Modeled operations and response schemas are documented; client-only helpers and any unmodeled functions are listed explicitly.',
    },
    paths,
    components: { schemas: components },
    'x-kubona-unmodeled-functions': inventory.unmodeled_functions.map((f) => f.function),
    'x-kubona-client-only-functions': (inventory.client_only_functions || []).map((f) => f.function),
  };
  const rendered = JSON.stringify(doc, null, 2) + '\n';
  const renderedTypes = renderTypes(components, operations);
  if (process.argv.includes('--check')) {
    for (const [file, expected] of [[OUT, rendered], [TS_OUT, renderedTypes]]) {
      if (!fs.existsSync(file)) {
        console.error(`console-openapi: missing ${path.relative(ROOT, file)}`);
        process.exit(1);
      }
      if (fs.readFileSync(file, 'utf8') !== expected) {
        console.error(`console-openapi: ${path.relative(ROOT, file)} is stale; run node scripts/console-openapi.mjs --write`);
        process.exit(1);
      }
    }
    console.log(`console-openapi: ${Object.keys(paths).length} paths, ${Object.keys(components).length} schemas, ${doc['x-kubona-unmodeled-functions'].length} unmodeled, ${doc['x-kubona-client-only-functions'].length} client-only`);
    return;
  }
  fs.mkdirSync(path.dirname(TS_OUT), { recursive: true });
  fs.writeFileSync(OUT, rendered);
  fs.writeFileSync(TS_OUT, renderedTypes);
  console.log(`console-openapi: wrote ${path.relative(ROOT, OUT)} and ${path.relative(ROOT, TS_OUT)}`);
}

main();
