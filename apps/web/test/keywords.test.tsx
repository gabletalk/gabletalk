import { fireEvent, render, screen } from '@testing-library/react';
import { useState } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { KeywordsField } from '../src/pages/app/Settings';
import { Wrap } from './helpers';

function Harness({ initial, spy }: { initial: string[]; spy: (v: string[]) => void }) {
  const [v, setV] = useState(initial);
  return <KeywordsField value={v} onChange={(x) => { spy(x); setV(x); }} />;
}

describe('keyword alerts field', () => {
  it('adds with Enter and commas, skips duplicates, and removes', () => {
    const spy = vi.fn();
    render(<Wrap><Harness initial={['outage']} spy={spy} /></Wrap>);
    const input = screen.getByLabelText('Add a keyword');
    fireEvent.change(input, { target: { value: '  release  day ' } });
    fireEvent.keyDown(input, { key: 'Enter' });
    expect(spy).toHaveBeenLastCalledWith(['outage', 'release day']);
    expect(input).toHaveValue('');
    // a comma adds what was typed, in either width
    fireEvent.change(input, { target: { value: '上线，' } });
    expect(spy).toHaveBeenLastCalledWith(['outage', 'release day', '上线']);
    // the same word again, in another case, changes nothing
    fireEvent.change(input, { target: { value: 'OUTAGE' } });
    fireEvent.keyDown(input, { key: 'Enter' });
    expect(spy).toHaveBeenCalledTimes(2);
    fireEvent.click(screen.getByRole('button', { name: 'Remove release day' }));
    expect(spy).toHaveBeenLastCalledWith(['outage', '上线']);
    expect(screen.getAllByRole('listitem').map((li) => li.firstChild?.textContent)).toEqual(['outage', '上线']);
  });

  it('does not add while an input method is composing, and stops at 30', () => {
    const spy = vi.fn();
    const full = Array.from({ length: 30 }, (_, i) => `k${i}`);
    const { unmount } = render(<Wrap><Harness initial={[]} spy={spy} /></Wrap>);
    const input = screen.getByLabelText('Add a keyword');
    fireEvent.change(input, { target: { value: 'shang' } });
    fireEvent.keyDown(input, { key: 'Enter', isComposing: true });
    expect(spy).not.toHaveBeenCalled();
    unmount();
    render(<Wrap><Harness initial={full} spy={spy} /></Wrap>);
    expect(screen.getByLabelText('Add a keyword')).toBeDisabled();
    expect(screen.getByLabelText('Add a keyword')).toHaveAttribute('placeholder', 'You have 30 keywords, the most allowed');
  });
});
