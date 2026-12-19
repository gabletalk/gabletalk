import type { FileRef } from '@app/client-sdk';
import { act, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { Attachments, IMAGE_RETRY_MS } from '../src/pages/app/files';
import { api } from '../src/lib/api';
import { Wrap } from './helpers';

const f = { id: 'f1', name: 'photo.png', mime: 'image/png', size_bytes: 1000, width: 400, height: 300 } as FileRef;
afterEach(() => { vi.useRealTimers(); vi.restoreAllMocks(); });

// A freshly uploaded image can fail to load for a moment: the box shows a placeholder, retries
// on its own, and only then offers a manual retry instead of a broken image.
describe('image attachment', () => {
  it('shows a placeholder while loading and after an error, retries, then offers Retry', async () => {
    vi.useFakeTimers();
    const spy = vi.spyOn(api.files, 'info');
    const id = `f-${Math.random()}`;
    render(<Wrap><Attachments files={[{ ...f, id }]} /></Wrap>);
    await act(async () => {});
    const box = screen.getByRole('button', { name: /Open photo.png/ });
    expect(box).toHaveAttribute('data-state', 'loading');
    // a stable URL checked against the session: no signed URL to fetch first
    expect(box.querySelector('img')).toHaveAttribute('src', `/api/v1/files/${id}/inline`);

    for (const wait of IMAGE_RETRY_MS) {
      const img = box.querySelector('img')!;
      fireEvent.error(img);
      expect(box).toHaveAttribute('data-state', 'loading'); // still the placeholder, never a broken image
      await act(async () => { vi.advanceTimersByTime(wait); });
      expect(box.querySelector('img')).not.toBe(img); // a new <img>: the URL is fetched again
    }
    fireEvent.error(box.querySelector('img')!);
    expect(box).toHaveAttribute('data-state', 'error');
    expect(box.querySelector('img')).toBeNull();
    expect(box).toHaveTextContent('Image unavailable. Click to retry.');

    fireEvent.click(box);
    await act(async () => {});
    expect(box).toHaveAttribute('data-state', 'loading');
    expect(box.querySelector('img')).toHaveAttribute('src', `/api/v1/files/${id}/inline`);
    expect(spy).not.toHaveBeenCalled();
    fireEvent.load(box.querySelector('img')!);
    expect(box).toHaveAttribute('data-state', 'loaded');
  });

  it('uses the thumbnail when there is one, and the original in the enlarged view', async () => {
    render(<Wrap><Attachments files={[{ ...f, id: 'f9', has_thumb: true }]} /></Wrap>);
    await act(async () => {});
    const box = screen.getByRole('button', { name: /Open photo.png/ });
    expect(box.querySelector('img')).toHaveAttribute('src', '/api/v1/files/f9/thumb');
    fireEvent.load(box.querySelector('img')!);
    fireEvent.click(box);
    expect(screen.getByRole('dialog').querySelector('img')).toHaveAttribute('src', '/api/v1/files/f9/inline');
  });
});
