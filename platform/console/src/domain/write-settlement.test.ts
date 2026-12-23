import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  acceptWrite,
  IDLE_WRITE,
  launchJobId,
  newWriteRequestId,
  reconcileOperation,
  reconcileOperationFull,
  settleWrite,
  writeSettlementLabel,
} from './write-settlement';

afterEach(() => vi.unstubAllGlobals());

describe('write settlement', () => {
  it('never labels accepted as applied', () => {
    const accepted = acceptWrite('req-1', 'saving layout');
    expect(writeSettlementLabel(accepted)).toBe('accepted · saving layout');
    expect(writeSettlementLabel(settleWrite('req-1', 'applied', 'revision 4'))).toBe('applied · revision 4');
    expect(newWriteRequestId().length).toBeGreaterThan(8);
    const ids = new Set(Array.from({ length: 100 }, () => newWriteRequestId()));
    expect(ids.size).toBe(100);
  });

  it('reconciles an unknown write from its server receipt', async () => {
    vi.stubGlobal('fetch', vi.fn()
      .mockResolvedValueOnce({ ok: false, status: 404, json: async () => ({}) })
      .mockResolvedValueOnce({ ok: true, status: 200, json: async () => ({
        request_id: 'req-2', status: 'complete', status_code: 200,
        receipt: { status: 'saved', revision: 2 },
      }) }));
    const settled = await reconcileOperation('req-2', 's1', 2, 0);
    expect(writeSettlementLabel(settled)).toBe('applied · saved');
  });

  it('reads an in-progress launch as admitted, not unknown', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({
      ok: true, status: 200, json: async () => ({ status: 'in_progress', disposition: 'admitted', reason: 'queued' }),
    }));
    const settled = await reconcileOperation('req-3', 's1', 1, 0);
    expect(writeSettlementLabel(settled)).toBe('admitted · queued');
  });

  it('covers refused, outcome_unknown, no_op, string/null receipt details, HTTP error, and unknown fallback', async () => {
    expect(launchJobId(null)).toBeNull();
    expect(launchJobId({ job: { id: '' } })).toBeNull();
    expect(launchJobId({ job: { id: 'job-9' } })).toBe('job-9');

    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({
      ok: true, status: 200, json: async () => ({ status: 'complete', status_code: 409, disposition: 'refused', receipt: 'conflict text' }),
    }));
    expect((await reconcileOperationFull('req-4', 's1', 1, 0)).phase).toBe('refused');

    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({
      ok: true, status: 200, json: async () => ({ status: 'complete', status_code: 200, disposition: 'outcome_unknown', receipt: null }),
    }));
    const unk = await reconcileOperationFull('req-5', 's1', 1, 0);
    expect(unk.phase).toBe('unknown');
    expect(unk.detail).toBe('HTTP 200');

    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({
      ok: true, status: 200, json: async () => ({ status: 'complete', status_code: 200, disposition: 'no_op', receipt: { message: 'already applied' } }),
    }));
    const noop = await reconcileOperationFull('req-6', 's1', 1, 0);
    expect(noop.phase).toBe('applied');
    expect(noop.detail).toBe('already applied');

    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({
      ok: false, status: 500, json: async () => ({}),
    }));
    const exhausted = await reconcileOperationFull('req-7', 's1', 1, 0);
    expect(exhausted.phase).toBe('unknown');
  });

  it('keeps refusal and unknown distinct', () => {
    expect(writeSettlementLabel(settleWrite('req-1', 'refused', 'revision conflict'))).toBe('refused · revision conflict');
    expect(writeSettlementLabel(settleWrite('req-1', 'unknown', 'network lost'))).toBe('unknown · network lost');
    expect(writeSettlementLabel(IDLE_WRITE)).toBe('');
  });
});
