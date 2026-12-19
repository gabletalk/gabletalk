import { fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { PANEL_MIN, PanelResizer, applySavedPanelWidth, clampPanelWidth, panelMax } from '../src/components/PanelResizer';
import { Wrap } from './helpers';

const panelVar = () => document.documentElement.style.getPropertyValue('--panel-w');

function mount(width = 400) {
  render(<Wrap><aside className="panel"><PanelResizer /></aside></Wrap>);
  const panel = document.querySelector<HTMLElement>('.panel')!;
  panel.getBoundingClientRect = () => ({ width } as DOMRect);
  return screen.getByRole('separator', { name: 'Resize panel' });
}

afterEach(() => { localStorage.clear(); document.documentElement.style.removeProperty('--panel-w'); });

describe('panel width limits', () => {
  it('keeps room for the conversation column', () => {
    expect(panelMax(1600)).toBe(900);
    expect(panelMax(1280)).toBe(640);
    expect(panelMax(700)).toBe(PANEL_MIN);
  });
  it('clamps to the minimum and the maximum', () => {
    expect(clampPanelWidth(100, 1600)).toBe(PANEL_MIN);
    expect(clampPanelWidth(5000, 1600)).toBe(900);
    expect(clampPanelWidth(480.4, 1600)).toBe(480);
  });
});

describe('panel resizer', () => {
  it('widens with the left arrow and saves the width', () => {
    window.innerWidth = 1600;
    const handle = mount(400);
    fireEvent.keyDown(handle, { key: 'ArrowLeft' });
    expect(panelVar()).toBe('416px');
    expect(localStorage.getItem('panel-width')).toBe('416');
    fireEvent.keyDown(handle, { key: 'Home' });
    expect(panelVar()).toBe(`${PANEL_MIN}px`);
  });
  it('double-click resets to the stylesheet default', () => {
    window.innerWidth = 1600;
    const handle = mount(400);
    fireEvent.keyDown(handle, { key: 'End' });
    fireEvent.doubleClick(handle);
    expect(panelVar()).toBe('');
    expect(localStorage.getItem('panel-width')).toBeNull();
  });
  it('applies a saved width on start, clamped to the window', () => {
    window.innerWidth = 1000;
    localStorage.setItem('panel-width', '800');
    applySavedPanelWidth();
    expect(panelVar()).toBe('360px');
  });
});
