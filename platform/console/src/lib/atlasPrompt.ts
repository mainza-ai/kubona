/**
 * Canonical default Atlas lens prompt. Mirrors the backend fallback in
 * observatory_lens.go so the operator previews the exact outbound text before
 * dispatch; edits are sent verbatim (server still refuses secret-shaped input).
 */
export function defaultAtlasLensPrompt(targetSystem: string): string {
  const target = (targetSystem || 'No target').trim() || 'No target';
  return `Minimalist architectural subterranean observatory pavilion overlooking a crystalline ${target} quantum potential energy landscape, dark titanium trim, 6500K recessed lighting, floor-to-ceiling quartz observation windows`;
}
