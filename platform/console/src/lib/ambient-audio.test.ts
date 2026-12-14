import { afterEach, describe, expect, it, vi } from 'vitest';
import { ambientAudio } from './ambient-audio';

afterEach(() => {
  vi.unstubAllGlobals();
  ambientAudio.setMuted(true);
});

describe('ambientAudio engine', () => {
  it('unlocks, toggles mute, starts hum, and plays tick and chime safely with WebAudio', () => {
    const start = vi.fn();
    const stop = vi.fn();
    const setTargetAtTime = vi.fn();
    const setValueAtTime = vi.fn();
    const exponentialRampToValueAtTime = vi.fn();
    const connect = vi.fn().mockImplementation(function (this: unknown, target: unknown) {
      return target;
    });

    class FakeAudioContext {
      currentTime = 1.0;
      destination = {};
      createGain() {
        return {
          gain: { value: 0, setTargetAtTime, setValueAtTime, exponentialRampToValueAtTime },
          connect,
        };
      }
      createOscillator() {
        return {
          type: 'sine',
          frequency: { value: 0 },
          connect,
          start,
          stop,
        };
      }
    }

    const storage = new Map<string, string>();
    vi.stubGlobal('window', {
      AudioContext: FakeAudioContext,
      localStorage: {
        getItem: (k: string) => storage.get(k) ?? null,
        setItem: (k: string, v: string) => { storage.set(k, v); },
      },
    });

    // No-op while muted
    ambientAudio.setMuted(true);
    ambientAudio.play('tick');
    expect(start).not.toHaveBeenCalled();

    // Unmute unlocks, starts hum, and plays tick + chime
    ambientAudio.setMuted(false);
    expect(ambientAudio.muted).toBe(false);
    expect(storage.get('kubona-ambient-muted')).toBe('0');
    expect(start).toHaveBeenCalled();

    ambientAudio.play('none');
    ambientAudio.play('tick');
    ambientAudio.play('chime');
    expect(exponentialRampToValueAtTime).toHaveBeenCalled();
    expect(stop).toHaveBeenCalled();

    // Re-mute ramps master gain to 0
    ambientAudio.setMuted(true);
    expect(setTargetAtTime).toHaveBeenCalledWith(0, 1.0, 0.05);
  });
});
