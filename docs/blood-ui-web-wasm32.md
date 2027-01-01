# Blood `pkg/ui/web` 12-Plane Wasm32 Telemetry Surface (`VIS3-03`)

Kubona's primary web console runs Next.js 16 / React 19 with lazy-loaded browser WebGPU (`BloodShaderViewport` via `webgpu-engine.ts`) over Blood `pkg/shader` WGSL, while native desktop runs `kubona-studio` (`pkg/ui` + `pkg/ui/inspect` caliper linter) and HPC SSH runs `kubona-tui` (`pkg/tui`).

For environments requiring a zero-React, single-binary browser telemetry pane compiled directly from Blood `pkg/ui` to `wasm32`, Blood `v0.0.29` ships `pkg/ui/web` (`Surface` + 12-plane command buffer + `js/{abi,host,render,window,editor,trap}.js`):

- **Architecture:** `kubona-studio` view functions (`draw(state, v)`) already target pure `pkg/ui` (`View` / `ui.Scene<Msg>`). Compiling the same `draw` tree for `wasm32-unknown-unknown` with `pkg/ui/web` streams compact 12-plane draw commands over linear Wasm memory to a single `<canvas>` host without duplicating React state.
- **Current Posture:** Browser visual intelligence in production is served by `BloodShaderViewport.tsx` (WGSL `shader_fs_pm` premultiplied alpha + `controls_json` `lanes` uniform packing + live frame variance verification + `bleed`-style MCP SSE) with `0.0 KiB` first-load bundle growth, while `kubona-studio` is verified headless in CI with `ui.lint_layout` (`VIS3-04`). Full `wasm32` `pkg/ui/web` compilation remains opt-in behind the existing lazy `/api/wasm/` boundary so first-load JS never regresses.
