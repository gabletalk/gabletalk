import { act, renderHook } from '@testing-library/react';
import { beforeEach, describe, expect, it } from 'vitest';
import { resetServerVersion, trackServerVersion, useUpdateAvailable } from '../src/lib/version';

describe('server upgrade detection', () => {
  beforeEach(() => resetServerVersion());
  it('the first version is the baseline; reconnects to the same version change nothing', () => {
    const { result } = renderHook(() => useUpdateAvailable());
    act(() => { trackServerVersion('1.2.0'); trackServerVersion('1.2.0'); });
    expect(result.current).toBe(false);
  });
  it('a different version after a reconnect offers a refresh', () => {
    const { result } = renderHook(() => useUpdateAvailable());
    act(() => { trackServerVersion('1.2.0'); trackServerVersion('1.2.1'); });
    expect(result.current).toBe(true);
  });
  it('ignores empty versions', () => {
    const { result } = renderHook(() => useUpdateAvailable());
    act(() => { trackServerVersion(''); trackServerVersion('1.0.0'); trackServerVersion(''); });
    expect(result.current).toBe(false);
  });
});
