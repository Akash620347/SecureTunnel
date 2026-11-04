import { act, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import Toast from './Toast';

afterEach(() => vi.useRealTimers());

describe('notification lifetime', () => {
  it('closes after four seconds', () => {
    vi.useFakeTimers();
    let dismissed = false;
    render(<Toast message="Connection ready" kind="success" onDismiss={() => { dismissed = true; }} />);
    act(() => vi.advanceTimersByTime(3999));
    expect(dismissed).toBe(false);
    act(() => vi.advanceTimersByTime(1));
    expect(dismissed).toBe(true);
  });

  it('pauses while hovered and resumes with the remaining time', () => {
    vi.useFakeTimers();
    const dismiss = vi.fn();
    render(<Toast message="Connection ready" kind="success" onDismiss={dismiss} />);
    act(() => vi.advanceTimersByTime(1000));
    fireEvent.mouseEnter(screen.getByRole('status'));
    act(() => vi.advanceTimersByTime(12000));
    expect(dismiss).not.toHaveBeenCalled();
    fireEvent.mouseLeave(screen.getByRole('status'));
    act(() => vi.advanceTimersByTime(2999));
    expect(dismiss).not.toHaveBeenCalled();
    act(() => vi.advanceTimersByTime(1));
    expect(dismiss).toHaveBeenCalledOnce();
  });

  it('pauses for keyboard focus and can be dismissed with the cross button', () => {
    vi.useFakeTimers();
    const dismiss = vi.fn();
    render(<Toast message="Check the fingerprint" kind="error" onDismiss={dismiss} />);
    const close = screen.getByRole('button', { name: 'Dismiss notification' });
    fireEvent.focus(close);
    act(() => vi.advanceTimersByTime(8000));
    expect(dismiss).not.toHaveBeenCalled();
    fireEvent.click(close);
    expect(dismiss).toHaveBeenCalledOnce();
  });
});
