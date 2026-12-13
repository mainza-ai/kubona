import { defineConfig, globalIgnores } from "eslint/config";
import nextVitals from "eslint-config-next/core-web-vitals";
import nextTs from "eslint-config-next/typescript";

const eslintConfig = defineConfig([
  ...nextVitals,
  ...nextTs,
  // Override default ignores of eslint-config-next.
  globalIgnores([
    // Default ignores of eslint-config-next:
    ".next/**",
    "out/**",
    "build/**",
    "next-env.d.ts",
    // Generated coverage reports (CI runs coverage before lint); these are
    // istanbul HTML/JS artifacts, not our source.
    "coverage/**",
    "coverage-node/**",
    "coverage-browser/**",
    // Copied verbatim from pdfjs-dist by scripts/copy-pdf-worker.mjs; it is
    // third-party minified output, not our source, and is gitignored.
    "public/pdf.worker.min.mjs",
  ]),
]);

export default eslintConfig;
