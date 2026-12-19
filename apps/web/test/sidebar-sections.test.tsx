import type { ConvEntry, SidebarSection } from '@app/client-sdk';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { ContextMenu } from '../src/components/ui';
import { groupConversations, orderedIds } from '../src/lib/conversations';
import { useSections } from '../src/pages/app/sections';
import { ctx, Wrap } from './helpers';

const conv = (id: string, type: string, over: Record<string, unknown> = {}): ConvEntry => ({
  conversation: { id, type, name: id },
  membership: { unread_count: 0, mention_count: 0, muted: false, notify_level: 'default', starred: false, hidden: false, section_id: null, ...over },
  last_message: null,
} as unknown as ConvEntry);
const sec = (id: string, name: string, position: number): SidebarSection => ({ id, name, position, created_at: '2026-12-13T00:00:00Z' } as SidebarSection);

describe('groupConversations with custom sections', () => {
  const sections = [sec('s1', 'Projects', 1), sec('s2', 'Empty', 2)];
  const convs = {
    a: conv('a', 'public_channel', { section_id: 's1' }),
    b: conv('b', 'public_channel'),
    c: conv('c', 'dm', { section_id: 's1', starred: true }),
    d: conv('d', 'public_channel', { section_id: 'gone' }),
  };
  const g = groupConversations(convs, { unreadFirst: false, name: (e) => e.conversation.id, sections });

  it('puts conversations in their section, ahead of the starred group', () => {
    expect(g.sections.map((x) => [x.section.id, x.list.map((e) => e.conversation.id)])).toEqual([['s1', ['a', 'c']], ['s2', []]]);
    expect(g.starred).toEqual([]);
    expect(g.channels.map((e) => e.conversation.id)).toEqual(['b', 'd']);
  });
  it('falls back to the default place for an unknown section', () => {
    expect(g.channels.some((e) => e.conversation.id === 'd')).toBe(true);
  });
  it('keeps section conversations in keyboard order', () => {
    const ids = orderedIds(g);
    expect(ids.indexOf('c')).toBeLessThan(ids.indexOf('b'));
  });
});

function Harness({ e, sections }: { e: ConvEntry; sections: SidebarSection[] }) {
  const s = useSections(sections);
  return <>
    <ContextMenu at={{ x: 0, y: 0 }} items={s.rowItems(e)} label="row" onClose={() => {}} />
    {s.dialogs}
  </>;
}

describe('moving a conversation to a section', () => {
  const setup = (sectionId: string | null) => {
    const moveToSection = vi.fn(async () => {});
    const createSection = vi.fn(async (name: string) => ({ section: sec('s9', name, 9) }));
    let state = { sections: [sec('s1', 'Projects', 1)] };
    const value = ctx('member', { me: { createSection } });
    value.client = { moveToSection, store: { getState: () => state, setSections: (x: SidebarSection[]) => { state = { sections: x }; } } } as unknown as typeof value.client;
    render(<Wrap value={value}><Harness e={conv('a', 'public_channel', { section_id: sectionId })} sections={state.sections} /></Wrap>);
    return { moveToSection, createSection };
  };

  it('moves into a section from the submenu', async () => {
    const { moveToSection } = setup(null);
    fireEvent.click(screen.getByRole('menuitem', { name: /Move to section/ }));
    fireEvent.click(await screen.findByRole('menuitem', { name: /Projects/ }));
    expect(moveToSection).toHaveBeenCalledWith('a', 's1');
    expect(screen.queryByRole('menuitem', { name: 'Remove from section' })).toBeNull();
  });
  it('removes from the current section', () => {
    const { moveToSection } = setup('s1');
    fireEvent.click(screen.getByRole('menuitem', { name: 'Remove from section' }));
    expect(moveToSection).toHaveBeenCalledWith('a', null);
  });
  it('creates a section and moves the conversation into it', async () => {
    const { moveToSection, createSection } = setup(null);
    fireEvent.click(screen.getByRole('menuitem', { name: /Move to section/ }));
    fireEvent.click(await screen.findByRole('menuitem', { name: 'New section…' }));
    fireEvent.change(await screen.findByLabelText('Section name'), { target: { value: '  Clients ' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(moveToSection).toHaveBeenCalledWith('a', 's9'));
    expect(createSection).toHaveBeenCalledWith('Clients');
  });
});
