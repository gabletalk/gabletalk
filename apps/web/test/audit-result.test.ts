import { describe, expect, it } from 'vitest';
import { resultLabel } from '../src/pages/admin/Audit';

describe('resultLabel', () => {
  const tt = (k: string) => k;
  it('maps the server values ok | denied | error', () => {
    expect(resultLabel(tt, 'ok')).toBe('admin.success');
    expect(resultLabel(tt, 'denied')).toBe('admin.denied');
    expect(resultLabel(tt, 'error')).toBe('admin.failure');
  });
  it('shows unknown values as-is', () => {
    expect(resultLabel(tt, 'other')).toBe('other');
  });
});
