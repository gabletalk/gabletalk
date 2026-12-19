import type { ConvEntry } from '@app/client-sdk';
import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { badge } from '../src/lib/conversations';
import { ConvRow, attentionTotal, rowBadge } from '../src/pages/app/Sidebar';
import { Wrap } from './helpers';

const entry = (unread: number, mentions: number, muted = false, type = 'public_channel'): ConvEntry => ({
  conversation: { id: 'c1', type, name: 'general' },
  membership: { unread_count: unread, mention_count: mentions, muted, notify_level: 'default' },
  last_message: null,
} as unknown as ConvEntry);

describe('sidebar unread badge', () => {
  it('shows a bold row and a mention pill', () => {
    render(<Wrap><ConvRow e={entry(5, 2)} name="general" selected={false} /></Wrap>);
    const row = screen.getByTestId('conv-c1');
    expect(row).toHaveClass('unread');
    expect(screen.getByLabelText('2 mentions')).toHaveTextContent('2');
  });
  it('has no pill and is not bold when everything is read', () => {
    render(<Wrap><ConvRow e={entry(0, 0)} name="general" selected={false} /></Wrap>);
    expect(screen.getByTestId('conv-c1')).not.toHaveClass('unread');
    expect(screen.queryByLabelText(/mentions/)).toBeNull();
  });
  it('dims muted conversations', () => {
    render(<Wrap><ConvRow e={entry(3, 0, true)} name="general" selected={false} /></Wrap>);
    expect(screen.getByTestId('conv-c1')).toHaveClass('muted');
  });
  it('caps the badge at 99+', () => {
    expect(badge(7)).toBe('7');
    expect(badge(100)).toBe('99+');
  });
  it('shows a red count for unread direct messages, a neutral one for channels', () => {
    expect(rowBadge(entry(3, 0, false, 'dm'))).toEqual({ kind: 'direct', n: 3 });
    expect(rowBadge(entry(3, 1, false, 'group_dm'))).toEqual({ kind: 'mention', n: 3 });
    expect(rowBadge(entry(3, 0, true, 'dm'))).toEqual({ kind: 'muted', n: 0 });
    expect(rowBadge(entry(3, 0))).toEqual({ kind: 'quiet', n: 3 });
    expect(rowBadge(entry(0, 0, false, 'dm'))).toEqual({ kind: null, n: 0 });
    render(<Wrap><ConvRow e={entry(2, 0, false, 'dm')} name="Ana" selected={false} /></Wrap>);
    expect(screen.getByLabelText('2 unread messages')).not.toHaveClass('quiet');
  });
});

describe('attentionTotal (desktop badge)', () => {
  it('sums red badges only, skipping muted channels and conversations I left', () => {
    const left = { ...entry(9, 9, false, 'dm'), membership: { ...entry(9, 9).membership, left_at: '2026-01-01' } } as unknown as ConvEntry;
    expect(attentionTotal({
      a: entry(3, 0, false, 'dm'),          // direct: 3
      b: entry(5, 2),                       // channel mentions: 2
      c: entry(7, 0),                       // quiet channel unread: 0
      d: entry(4, 0, true, 'dm'),           // muted DM: 0
      e: left,                              // left: 0
    })).toBe(5);
  });
});
