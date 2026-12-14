'use client';

import React, { useEffect, useRef, useState } from 'react';
import { AlertTriangle, FileText, ShieldCheck } from 'lucide-react';
import { fetchSkillBody, fetchSkills, installSkill, removeSkill, toggleSkill, type SkillsCatalog } from '@/domain/skills';
import { hasOperatorBearer } from '@/domain/auth-state';

type LoadState = 'loading' | 'ready' | 'unavailable';

type BodyResult = { ok: true; body: { name: string; body: string; sections: string[] } } | { ok: false; error: string };

export function SkillsSettings({
  load = fetchSkills,
  loadBody = fetchSkillBody,
  save = installSkill,
}: {
  load?: () => Promise<SkillsCatalog | null>;
  loadBody?: (name: string) => Promise<BodyResult>;
  save?: (name: string, content: string) => Promise<{ ok: true } | { ok: false; error: string }>;
}) {
  const [catalog, setCatalog] = useState<SkillsCatalog | null>(null);
  const [state, setState] = useState<LoadState>('loading');
  const [busy, setBusy] = useState<string | null>(null);
  const [status, setStatus] = useState<string | null>(null);
  const [installName, setInstallName] = useState('');
  const [installContent, setInstallContent] = useState('');
  const [installing, setInstalling] = useState(false);
  const [editLoading, setEditLoading] = useState(false);
  // F-29: the preview is the exact body the runtime load_skill tool returns,
  // shown with its UTF-8 byte count against the per-skill budget.
  const [preview, setPreview] = useState<{ name: string; body: string; sections: string[] } | null>(null);
  const loadSeq = useRef(0);

  useEffect(() => {
    let cancelled = false;
    load()
      .then((next) => {
        if (cancelled) return;
        setCatalog(next);
        setState(next ? 'ready' : 'unavailable');
      })
      .catch(() => {
        if (cancelled) return;
        setCatalog(null);
        setState('unavailable');
      });
    return () => {
      cancelled = true;
    };
  }, [load]);

  const refresh = async () => {
    const next = await load();
    setCatalog(next);
    setState(next ? 'ready' : 'unavailable');
  };

  return (
    <section className="space-y-3" aria-labelledby="skills-settings-title">
      <header className="space-y-1">
        <h2 id="skills-settings-title" className="text-page-title font-semibold text-text">
          Runtime skills
        </h2>
        <p className="text-label-secondary text-body">
          Only skill names and descriptions enter the copilot prompt. The body is read on demand through the read-only{' '}
          <code className="mx-0.5 rounded-inset bg-code-chip px-1 font-code text-code-chip-ink">load_skill</code>{' '}
          tool.
        </p>
      </header>

      <details className="rounded-control border border-border bg-surface px-3 py-2">
        <summary className="cursor-pointer select-none text-label font-semibold text-text">Install or update a user skill</summary>
        <div className="mt-2 space-y-1.5">
          <div className="flex flex-wrap items-center gap-2">
            <input
              aria-label="New skill name"
              value={installName}
              onChange={(event) => setInstallName(event.target.value)}
              placeholder="skill-name"
              className="flex-1 min-w-[160px] rounded-inset border border-border bg-field px-2 py-1 font-code text-label text-text placeholder:text-faint"
            />
            <label className="cursor-pointer rounded-control-compact border border-border bg-fill hover:bg-fill-hover px-2 py-1 text-caption font-medium text-text">
              <span>Upload .md file</span>
              <input
                type="file"
                accept=".md,.markdown,text/markdown,text/plain"
                className="sr-only"
                onChange={(e) => {
                  const file = e.target.files?.[0];
                  if (!file) return;
                  const reader = new FileReader();
                  reader.onload = () => {
                    const text = typeof reader.result === 'string' ? reader.result : '';
                    setInstallContent(text);
                    if (!installName.trim()) {
                      const base = file.name.replace(/\.(md|markdown)$/i, '').toLowerCase().replace(/[^a-z0-9_-]+/g, '-');
                      setInstallName(base || 'custom-skill');
                    }
                  };
                  reader.readAsText(file);
                }}
              />
            </label>
          </div>
          <textarea
            aria-label="SKILL.md content"
            value={installContent}
            onChange={(event) => setInstallContent(event.target.value)}
            rows={6}
            placeholder={'---\nname: skill-name\ndescription: one line\nrole: copilot\ntools: get_anchor\n---\nbody'}
            className="w-full rounded-inset border border-border bg-field px-2 py-1 font-code text-[12px] text-text placeholder:text-faint"
          />
          <button
            type="button"
            disabled={installing || editLoading || !installName.trim() || !installContent.trim()}
            onClick={async () => {
              setInstalling(true);
              setStatus(null);
              const out = await save(installName.trim(), installContent);
              if (out.ok) {
                setStatus(`Installed ${installName.trim()}.`);
                setInstallName('');
                setInstallContent('');
                await refresh();
              } else {
                setStatus(out.error);
              }
              setInstalling(false);
            }}
            className="rounded-control-compact border border-border px-2 py-1 text-label text-label-secondary hover:text-text disabled:opacity-40"
          >
            {installing ? 'Installing…' : 'Install skill'}
          </button>
        </div>
      </details>

      {preview && (() => {
        const bytes = new TextEncoder().encode(preview.body).length;
        const budget = catalog?.limits.max_skill_bytes ?? null;
        const over = budget !== null && bytes > budget;
        return (
          <div data-testid="skill-preview" className="rounded-control border border-border bg-surface px-3 py-2 space-y-1">
            <div className="flex flex-wrap items-center gap-2">
              <span className="font-code text-label text-text">{preview.name}</span>
              <span className={`text-caption ${over ? 'text-danger-ink' : 'text-muted'}`}>
                {bytes} bytes{budget !== null ? ` · limit ${budget}${over ? ' (over budget)' : ''}` : ''} · sections:{' '}
                {preview.sections.length > 0 ? preview.sections.join(', ') : '(none)'}
              </span>
              <button
                type="button"
                onClick={() => setPreview(null)}
                className="rounded-chip border border-border px-1.5 py-0.5 text-caption text-label-secondary hover:text-text"
              >
                Close preview
              </button>
            </div>
            <pre className="max-h-64 overflow-auto whitespace-pre-wrap font-code text-[12px] text-text">{preview.body}</pre>
          </div>
        );
      })()}

      {state === 'loading' && (
        <p role="status" className="text-label-secondary text-body">
          Loading skills…
        </p>
      )}

      {state === 'unavailable' && (
        <p role="status" className="rounded-control border border-danger-edge bg-danger-wash px-3 py-2 text-danger-ink text-body">
          Skill catalogue unavailable: the server did not return a readable catalogue. No skills are advertised to the
          copilot in this state.
        </p>
      )}

      {state === 'ready' && catalog && (
        <>
          <div className="flex items-center gap-2 text-label-secondary text-label">
            <ShieldCheck className="h-4 w-4 text-success" aria-hidden="true" />
            <span>
              {catalog.skills.length} skill{catalog.skills.length === 1 ? '' : 's'} · limit {catalog.limits.max_skills} ·{' '}
              {Math.round(catalog.limits.max_skill_bytes / 1024)} KiB each
            </span>
          </div>

          {status && <p role="status" className="text-label-secondary text-body">{status}</p>}

          {catalog.skills.length === 0 ? (
            <p className="text-label-secondary text-body">No skills are installed for the copilot role.</p>
          ) : (
            <ul className="space-y-2" aria-label="Installed skills">
              {catalog.skills.map((skill) => (
                <li key={skill.name} className="rounded-control border border-border bg-surface px-3 py-2">
                  <div className="flex flex-wrap items-center gap-2">
                    <FileText className="h-3.5 w-3.5 text-accent" aria-hidden="true" />
                    <span className="font-code text-label text-text">{skill.name}</span>
                    <span className="rounded-chip border border-border px-1.5 py-0.5 text-caption text-label-secondary">
                      {skill.source}
                    </span>
                    <button
                      type="button"
                      disabled={busy !== null}
                      aria-pressed={skill.enabled}
                      title={!hasOperatorBearer() ? 'Requires operator bearer token in multi-lab mode (global skill toggle).' : undefined}
                      onClick={async () => {
                        setBusy(skill.name);
                        setStatus(null);
                        const out = await toggleSkill(skill.name, !skill.enabled);
                        if (out.ok) {
                          setCatalog((prev) => prev ? {
                            ...prev,
                            skills: prev.skills.map((item) => item.name === skill.name ? { ...item, enabled: out.enabled } : item),
                          } : prev);
                          setStatus(`${skill.name}: ${out.enabled ? 'enabled' : 'disabled'}`);
                        } else {
                          setStatus(`${skill.name}: ${out.error}`);
                        }
                        setBusy(null);
                      }}
                      className="rounded-chip border border-border px-1.5 py-0.5 text-caption text-label-secondary hover:text-text disabled:opacity-40"
                    >
                      {busy === skill.name ? 'Saving…' : skill.enabled ? 'Disable' : 'Enable'}
                    </button>
                    <button
                      type="button"
                      aria-label={`Preview ${skill.name}`}
                      title={!hasOperatorBearer() ? 'Requires operator bearer token in multi-lab mode (global skill body inspection).' : undefined}
                      onClick={async () => {
                        const out = await loadBody(skill.name);
                        if (out.ok) setPreview(out.body);
                        else setStatus(`${skill.name}: ${out.error} (operator authority required in multi-lab mode)`);
                      }}
                      className="rounded-chip border border-border px-1.5 py-0.5 text-caption text-label-secondary hover:text-text"
                    >
                      Preview
                    </button>
                    {skill.source === 'user' && (
                      <>
                        <button
                          type="button"
                          disabled={editLoading}
                          onClick={async () => {
                            // A-07: load the real body first. The editor is
                            // never seeded with a template that a Save would
                            // write over the stored SKILL.md.
                            const seq = ++loadSeq.current;
                            setInstallName(skill.name);
                            setInstallContent('');
                            setEditLoading(true);
                            setStatus(`Loading ${skill.name}…`);
                            const out = await loadBody(skill.name);
                            if (seq !== loadSeq.current) return;
                            if (out.ok) {
                              setInstallContent(out.body.body);
                              setStatus(`Loaded ${skill.name} (${out.body.sections.length} section${out.body.sections.length === 1 ? '' : 's'}).`);
                            } else {
                              setStatus(`${skill.name}: ${out.error} — editor left empty, nothing can be overwritten.`);
                            }
                            setEditLoading(false);
                          }}
                          className="rounded-chip border border-border px-1.5 py-0.5 text-caption text-label-secondary hover:text-text disabled:opacity-40"
                        >
                          {editLoading ? 'Loading…' : 'Edit'}
                        </button>
                        <button
                          type="button"
                          disabled={busy !== null}
                          onClick={async () => {
                            setBusy(skill.name);
                            setStatus(null);
                            const out = await removeSkill(skill.name);
                            if (out.ok) {
                              setStatus(`Removed ${skill.name}.`);
                              await refresh();
                            } else {
                              setStatus(`${skill.name}: ${out.error}`);
                            }
                            setBusy(null);
                          }}
                          className="rounded-chip border border-danger-edge px-1.5 py-0.5 text-caption text-danger-ink hover:bg-danger-wash disabled:opacity-40"
                        >
                          Remove
                        </button>
                      </>
                    )}
                    {skill.tools.map((tool) => (
                      <span
                        key={`${skill.name}-${tool}`}
                        className="rounded-chip bg-fill px-1.5 py-0.5 font-code text-caption text-muted"
                      >
                        {tool}
                      </span>
                    ))}
                  </div>
                  <p className="mt-1 text-body text-label-secondary">{skill.description}</p>
                </li>
              ))}
            </ul>
          )}

          {catalog.faults.length > 0 && (
            <div
              role="alert"
              className="rounded-control border border-warning-edge bg-warning-wash px-3 py-2 text-warning-ink"
            >
              <div className="flex items-center gap-2 text-label font-semibold">
                <AlertTriangle className="h-4 w-4" aria-hidden="true" />
                {catalog.faults.length} rejected skill file{catalog.faults.length === 1 ? '' : 's'}
              </div>
              <ul className="mt-1 space-y-1 text-body">
                {catalog.faults.map((fault) => (
                  <li key={`${fault.code}-${fault.skill}`}>
                    <code className="font-code text-label">{fault.code}</code>
                    {fault.skill ? <span className="ml-1 text-label-secondary">{fault.skill}</span> : null}
                    <span className="ml-1 text-muted">— {fault.detail}</span>
                  </li>
                ))}
              </ul>
            </div>
          )}
        </>
      )}
    </section>
  );
}
