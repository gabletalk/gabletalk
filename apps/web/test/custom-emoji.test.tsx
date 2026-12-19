import { type Message, type RealtimeClient, Store } from '@app/client-sdk';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { useRef } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { isEmojiOnly, searchEmoji } from '../src/lib/emoji';
import { renderMarkdown } from '../src/lib/markdown';
import { CustomEmojiPage, nameFromFile } from '../src/pages/admin/Emoji';
import { EmojiPicker, MessageItem, type MessageActions } from '../src/pages/app/MessageList';
import { Wrap, ctx } from './helpers';

// M14-02: custom emoji are written ":name:" and shown as images only while they exist.

const map = { shipit: '/api/v1/emoji/shipit/image?v=1', party_parrot: '/api/v1/emoji/party_parrot/image?v=2' };

describe('custom emoji in message text', () => {
  it('turns :name: of an existing emoji into an image, and leaves everything else as text', () => {
    const html = renderMarkdown('ready :shipit: and :nope: and `:shipit:`\n\n```\n:shipit:\n```', { emoji: map });
    const box = document.createElement('div');
    box.innerHTML = html;
    const imgs = box.querySelectorAll('img.cemoji');
    expect(imgs).toHaveLength(1);
    expect(imgs[0].getAttribute('src')).toBe(map.shipit);
    expect(imgs[0].getAttribute('alt')).toBe(':shipit:');
    expect(box.textContent).toContain(':nope:');
    expect(box.querySelector('code')?.textContent).toBe(':shipit:');
    expect(box.querySelector('pre')?.textContent).toContain(':shipit:');
  });
  it('handles names with underscores the composer escapes, and neighbours without spaces', () => {
    const box = document.createElement('div');
    box.innerHTML = renderMarkdown('\\:party\\_parrot\\::shipit::x:', { emoji: map });
    expect([...box.querySelectorAll('img.cemoji')].map((i) => i.getAttribute('alt'))).toEqual([':party_parrot:', ':shipit:']);
  });
  it('never uses a URL that is not same-origin, and renders no images without a list', () => {
    expect(renderMarkdown(':evil:', { emoji: { evil: 'javascript:alert(1)' } })).not.toContain('<img');
    expect(renderMarkdown(':evil:', { emoji: { evil: 'https://tracker.example/x.png' } })).not.toContain('<img');
    expect(renderMarkdown(':shipit:')).not.toContain('<img');
  });
  it('counts custom emoji as emoji for the large "emoji only" style', () => {
    expect(isEmojiOnly(':shipit:', map)).toBe(true);
    expect(isEmojiOnly(':shipit: 🎉', map)).toBe(true);
    expect(isEmojiOnly(':shipit: :shipit: :shipit: :shipit:', map)).toBe(false);
    expect(isEmojiOnly(':nope:', map)).toBe(false);
    expect(isEmojiOnly(':shipit: ok', map)).toBe(false);
  });
  it('offers custom emoji in ":" completion, before system ones with the same start', () => {
    expect(searchEmoji('pa', 3, map)[0]).toEqual(['party_parrot', ':party_parrot:']);
    expect(searchEmoji('ship', 8, map)).toContainEqual(['shipit', ':shipit:']);
    expect(searchEmoji('ship', 8, {})).not.toContainEqual(['shipit', ':shipit:']);
  });
});

function withStore(role: 'member' | 'admin' = 'member', api: Record<string, unknown> = {}) {
  const store = new Store();
  store.setCustomEmoji(Object.entries(map).map(([name, url]) => ({ name, url })));
  const value = ctx(role, api);
  (value as { client: unknown }).client = { store } as unknown as RealtimeClient;
  (value as { users: unknown }).users = { get: () => undefined, request: () => {}, subscribe: () => () => {}, getVersion: () => 0 };
  return { value, store };
}

const msg = (over: Partial<Message> = {}) => ({
  id: 'm1', conversation_id: 'c1', stream_id: 'c1', seq: 1, created_at: '2026-12-12T09:00:00Z', sender_id: 'u-me', sender_kind: 'user', kind: 'text',
  body: 'done :shipit:', mentions: { user_ids: [], channel: false, here: false }, files: [], reactions: [], thread: null, edited_at: null, deleted_at: null,
  ...over,
} as unknown as Message);

describe('custom emoji in messages', () => {
  it('shows text and reactions as images, and falls back to :name: once the emoji is deleted', () => {
    const { value, store } = withStore();
    const a = { react: vi.fn(), retry: () => {}, discard: () => {}, canReact: true } as MessageActions;
    render(<Wrap value={value}><MessageItem m={msg({ reactions: [{ emoji: ':shipit:', count: 2, me: true }] })} grouped={false} selfId="u-me" tz="UTC" actions={a} highlight={false} flash={false} /></Wrap>);
    expect(document.querySelectorAll('.md img.cemoji')).toHaveLength(1);
    expect(document.querySelector('.rx img.cemoji')).toHaveAttribute('src', map.shipit);
    fireEvent.click(document.querySelector('.rx')!);
    expect(a.react).toHaveBeenCalledWith(expect.anything(), ':shipit:');
    act(() => store.patchCustomEmoji('shipit', null));
    expect(document.querySelector('img.cemoji')).toBeNull();
    expect(document.querySelector('.md')?.textContent).toContain(':shipit:');
    expect(within(document.querySelector('.rx') as HTMLElement).getByText(':shipit:')).toBeInTheDocument();
  });
});

function Picker({ custom, onPick }: { custom?: boolean; onPick: (e: string) => void }) {
  const ref = useRef<HTMLButtonElement>(null);
  return <><button ref={ref}>anchor</button><EmojiPicker anchor={ref} custom={custom} onPick={onPick} onClose={() => {}} /></>;
}

describe('emoji picker', () => {
  it('has a custom section that picks ":name:"; the status picker leaves it out', () => {
    const { value } = withStore();
    const onPick = vi.fn();
    const { unmount } = render(<Wrap value={value}><Picker onPick={onPick} /></Wrap>);
    expect(screen.getByText('Custom')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: ':shipit:' }));
    expect(onPick).toHaveBeenCalledWith(':shipit:');
    unmount();
    render(<Wrap value={value}><Picker custom={false} onPick={() => {}} /></Wrap>);
    expect(screen.queryByText('Custom')).toBeNull();
    expect(screen.queryByRole('button', { name: ':shipit:' })).toBeNull();
  });
});

describe('custom emoji admin page', () => {
  const items = [{ name: 'shipit', url: map.shipit, content_type: 'image/png', size_bytes: 900, width: 128, height: 128, created_at: '2026-12-14T10:00:00Z', created_by: { id: 'u1', display_name: 'Ann' } }];
  it('suggests a name from the file name', () => {
    expect(nameFromFile('Party Parrot.gif')).toBe('party-parrot');
    expect(nameFromFile('ship_it!!.PNG')).toBe('ship_it');
  });
  it('lists emoji, checks the name before uploading, and explains a refused file', async () => {
    const admin = {
      emoji: vi.fn(async () => ({ items, limit: 1000 })),
      addEmoji: vi.fn(async () => { throw Object.assign(new Error('x'), { code: 'VALIDATION_FAILED', details: { field: 'file', reason: 'format' } }); }),
      deleteEmoji: vi.fn(async () => {}),
    };
    if (typeof URL.createObjectURL !== 'function') Object.assign(URL, { createObjectURL: () => 'blob:x', revokeObjectURL: () => {} });
    const { value } = withStore('admin', { admin });
    render(<Wrap value={value}><CustomEmojiPage /></Wrap>);
    expect(await screen.findByText(':shipit:')).toBeInTheDocument();
    expect(screen.getByText('Ann')).toBeInTheDocument();
    fireEvent.click(screen.getAllByRole('button', { name: /Add emoji/ })[0]);
    const dialog = screen.getByRole('dialog');
    const file = new File(['<svg/>'], 'Ship It.svg', { type: 'image/svg+xml' });
    fireEvent.change(within(dialog).getByLabelText('Image'), { target: { files: [file] } });
    const name = within(dialog).getByLabelText('Name') as HTMLInputElement;
    expect(name.value).toBe('ship-it');
    fireEvent.change(name, { target: { value: 'shipit' } });
    expect(within(dialog).getByText('An emoji with this name already exists.')).toBeInTheDocument();
    const add = within(dialog).getAllByRole('button', { name: 'Add emoji' }).at(-1)!;
    expect(add).toBeDisabled();
    fireEvent.change(name, { target: { value: 'Bad Name' } });
    expect(add).toBeDisabled();
    fireEvent.change(name, { target: { value: 'ship-it' } });
    expect(add).toBeEnabled();
    fireEvent.click(add);
    await waitFor(() => expect(admin.addEmoji).toHaveBeenCalledWith('ship-it', file));
    expect(await within(dialog).findByText('This file is not a PNG, JPEG, GIF or WebP image.')).toBeInTheDocument();
  });
});
