import type { CommandResult } from '@app/client-sdk';
import { describe, expect, it, vi } from 'vitest';
import { commandQuery, loadCommands, parseCommand, resultNotices } from '../src/lib/commands';

// M13-03: the composer runs "/name args" when name is a known command.

const tt = (k: string, v?: Record<string, string | number>) => (v ? `${k} ${JSON.stringify(v)}` : k);
const res = (o: Partial<CommandResult>): CommandResult => ({ response_type: 'ephemeral', text: null, message: null, builtin: null, notice: null, ...o });

describe('slash commands', () => {
  it('opens the list only for a name at the start', () => {
    expect(commandQuery('/')).toBe('');
    expect(commandQuery('/Dep')).toBe('dep');
    expect(commandQuery('/deploy ')).toBeNull();
    expect(commandQuery('hi /deploy')).toBeNull();
  });
  it('splits the name from its arguments and keeps markdown in them', () => {
    expect(parseCommand('/invite @Ann', '/invite [@Ann](mention:user:u1)')).toEqual({ name: 'invite', text: '[@Ann](mention:user:u1)' });
    expect(parseCommand('/my_cmd x', '/my\\_cmd x')).toEqual({ name: 'my_cmd', text: 'x' });
    expect(parseCommand('/mute', '/mute')).toEqual({ name: 'mute', text: '' });
    expect(parseCommand('/usr/bin is here', '/usr/bin is here')).toBeNull();
    expect(parseCommand('hello', 'hello')).toBeNull();
  });
  it('loads the list once and again after a failure', async () => {
    const list = vi.fn().mockRejectedValueOnce(new Error('offline')).mockResolvedValue({ items: [{ name: 'mute' }] });
    const api = { commands: { list } } as never;
    await expect(loadCommands(api)).rejects.toThrow();
    expect(await loadCommands(api)).toEqual([{ name: 'mute' }]);
    await loadCommands(api);
    expect(list).toHaveBeenCalledTimes(2);
  });
  it('turns results into notices', () => {
    expect(resultNotices(tt, 'invite', res({ builtin: { command: 'invite', added: ['a', 'b'] } }))).toEqual(['cmd.invited {"count":2}']);
    expect(resultNotices(tt, 'unmute', res({ builtin: { command: 'unmute', muted: false } }))).toEqual(['cmd.unmuted']);
    expect(resultNotices(tt, 'deploy', res({ text: 'Started', notice: 'BOT_NOT_IN_CONVERSATION' }))).toEqual(['Started', 'cmd.notice.BOT_NOT_IN_CONVERSATION']);
    expect(resultNotices(tt, 'deploy', res({ response_type: 'in_channel' }))).toEqual([]);
    expect(resultNotices(tt, 'deploy', res({}))).toEqual(['cmd.done {"name":"deploy"}']);
  });
});
