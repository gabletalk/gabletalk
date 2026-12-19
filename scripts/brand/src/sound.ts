// The default notification sound, synthesized here so it is original and reproducible:
// two soft sine tones a fourth apart (A5 then D6), each with a quick attack and an exponential
// fade, plus a faint octave above. `pnpm --filter @app/brand sound` writes branding/notify.wav.
// Buyers may replace that file with their own (16-bit PCM WAV, at most MAX_SOUND_BYTES).

export const MAX_SOUND_BYTES = 200 * 1024;

const RATE = 24_000;
const NOTES = [
  { at: 0, hz: 880, len: 0.3 },
  { at: 0.11, hz: 1174.66, len: 0.34 },
];
const PEAK = 0.32; // well below full scale: a notification, not an alarm

export function notifySoundWav(): Buffer {
  const total = Math.ceil((NOTES.at(-1)!.at + NOTES.at(-1)!.len) * RATE);
  const pcm = new Float64Array(total);
  for (const n of NOTES) {
    const start = Math.round(n.at * RATE);
    const len = Math.round(n.len * RATE);
    for (let i = 0; i < len && start + i < total; i++) {
      const t = i / RATE;
      const attack = Math.min(1, t / 0.006);
      const env = attack * Math.exp(-t * 11);
      pcm[start + i] += env * (Math.sin(2 * Math.PI * n.hz * t) + 0.18 * Math.sin(2 * Math.PI * n.hz * 2 * t));
    }
  }
  let max = 0;
  for (const v of pcm) max = Math.max(max, Math.abs(v));
  const data = Buffer.alloc(total * 2);
  for (let i = 0; i < total; i++) {
    const fadeOut = Math.min(1, (total - i) / (0.02 * RATE)); // no click at the end
    data.writeInt16LE(Math.round((pcm[i] / max) * PEAK * fadeOut * 32767), i * 2);
  }
  return Buffer.concat([wavHeader(data.length), data]);
}

function wavHeader(dataBytes: number): Buffer {
  const h = Buffer.alloc(44);
  h.write('RIFF', 0, 'ascii');
  h.writeUInt32LE(36 + dataBytes, 4);
  h.write('WAVE', 8, 'ascii');
  h.write('fmt ', 12, 'ascii');
  h.writeUInt32LE(16, 16); // PCM chunk size
  h.writeUInt16LE(1, 20); // PCM
  h.writeUInt16LE(1, 22); // mono
  h.writeUInt32LE(RATE, 24);
  h.writeUInt32LE(RATE * 2, 28); // byte rate
  h.writeUInt16LE(2, 32); // block align
  h.writeUInt16LE(16, 34); // bits per sample
  h.write('data', 36, 'ascii');
  h.writeUInt32LE(dataBytes, 40);
  return h;
}

/** Problems with a buyer's sound file, or [] when it is a WAV file browsers can play. */
export function checkSound(b: Buffer): string[] {
  if (b.length > MAX_SOUND_BYTES) return [`branding/notify.wav is ${b.length} bytes; keep it under ${MAX_SOUND_BYTES} (a short sound)`];
  if (b.length < 44 || b.toString('ascii', 0, 4) !== 'RIFF' || b.toString('ascii', 8, 12) !== 'WAVE') return ['branding/notify.wav is not a WAV file'];
  return [];
}
