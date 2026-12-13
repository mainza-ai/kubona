#!/usr/bin/env node
// Hold-the-line ratchet for arbitrary Tailwind font sizes (`text-[…]`).
// Arbitrary sizes bypass the named type scale, so the count may only shrink.
//
// Usage: node scripts/console-text-arbitrary-ratchet.mjs [--write|--check]
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const SRC = path.join(ROOT, 'platform', 'console', 'src');
const BASELINE = path.join(ROOT, 'platform', 'contracts', 'console-text-arbitrary-baseline.json');
const PATTERN = /text-\[/g;

function walk(dir) {
  const out = [];
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) out.push(...walk(full));
    else if (entry.isFile() && /\.(tsx|ts)$/.test(entry.name) && !/\.test\.(tsx|ts)$/.test(entry.name)) out.push(full);
  }
  return out;
}

function measure() {
  const files = {};
  let total = 0;
  for (const file of walk(SRC)) {
    const count = (fs.readFileSync(file, 'utf8').match(PATTERN) || []).length;
    if (count) {
      files[path.relative(ROOT, file)] = count;
      total += count;
    }
  }
  return { total, files };
}

const current = measure();
if (process.argv.includes('--write')) {
  fs.writeFileSync(BASELINE, `${JSON.stringify(current, null, 2)}\n`);
  console.log(`console-text-arbitrary-ratchet: wrote baseline (${current.total} arbitrary text sizes)`);
  process.exit(0);
}
if (!fs.existsSync(BASELINE)) {
  console.error('console-text-arbitrary-ratchet: baseline missing; run with --write');
  process.exit(1);
}
const baseline = JSON.parse(fs.readFileSync(BASELINE, 'utf8'));
if (current.total > baseline.total) {
  console.error(`console-text-arbitrary-ratchet: arbitrary text-size debt grew ${baseline.total} → ${current.total}`);
  for (const [file, count] of Object.entries(current.files)) {
    if (count > (baseline.files[file] ?? 0)) console.error(`  ${file}: ${count} (was ${baseline.files[file] ?? 0})`);
  }
  process.exit(1);
}
if (current.total < baseline.total) {
  console.log(`console-text-arbitrary-ratchet: debt fell ${baseline.total} → ${current.total}; update the baseline after review`);
} else {
  console.log(`console-text-arbitrary-ratchet: ${current.total} arbitrary text sizes (no growth)`);
}
