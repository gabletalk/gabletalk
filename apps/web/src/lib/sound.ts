import { brand } from '../brand.generated';

/** The brand's notification sound (branding/notify.wav), when the build has one. */
export const notifySoundAvailable = () => !!brand.soundUrl;

let audio: HTMLAudioElement | null = null;
let lastAt = 0;

/** Plays the notification sound, at most once every 2 seconds so a burst of messages is one sound. */
export function playNotifySound(now = Date.now()): boolean {
  if (!brand.soundUrl || now - lastAt < 2000) return false;
  lastAt = now;
  try {
    audio ??= new Audio(brand.soundUrl);
    audio.currentTime = 0;
    void audio.play().catch(() => { /* blocked until the user has interacted with the page */ });
    return true;
  } catch {
    return false;
  }
}
