// Copy the PDF.js worker next to the app so the preview loads it same-origin.
//
// `pdfjs-dist` ships the worker inside node_modules, which Next does not serve.
// Copying it at build/dev start keeps the worker version locked to the library
// version and avoids a vendored 1.2 MB duplicate in git. The copied file is
// gitignored; predev/prebuild regenerate it from the installed package.
import { copyFileSync, mkdirSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const here = dirname(fileURLToPath(import.meta.url));
const source = resolve(here, '../node_modules/pdfjs-dist/build/pdf.worker.min.mjs');
const targetDir = resolve(here, '../public');
const target = resolve(targetDir, 'pdf.worker.min.mjs');

mkdirSync(targetDir, { recursive: true });
copyFileSync(source, target);
console.log(`copy-pdf-worker: ${source} -> ${target}`);
