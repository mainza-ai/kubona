'use client';

import { useCallback, useState } from 'react';
import { fetchLoops } from './api';
import type { Loop } from '@/types';

/** Owns the loop projection; every refresh still reads the server's state. */
export function useLoopsProjection(sessionId: string | null, enabled = true) {
  const [loops, setLoops] = useState<Loop[]>([]);
  const refresh = useCallback(async () => {
    // /api/loops is bearer-gated in every mode; never issue anonymous polls.
    if (!enabled) return [];
    const next = await fetchLoops(sessionId || undefined);
    setLoops(next);
    return next;
  }, [enabled, sessionId]);
  return { loops, setLoops, refresh };
}
