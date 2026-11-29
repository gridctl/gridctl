import { describe, it, expect, vi, beforeEach } from 'vitest';
import { renderHook } from '@testing-library/react';
import { useSelectionDeepLink } from '../components/library/useSelectionDeepLink';
import { showToast } from '../components/ui/Toast';

vi.mock('../components/ui/Toast', () => ({
  showToast: vi.fn(),
  ToastContainer: () => null,
}));

describe('useSelectionDeepLink', () => {
  beforeEach(() => {
    vi.mocked(showToast).mockClear();
  });

  it('waits until the list has loaded', () => {
    const onClear = vi.fn();
    renderHook(() => useSelectionDeepLink({
      selected: 'missing',
      loaded: false,
      exists: false,
      kindLabel: 'Hook',
      onClear,
    }));
    expect(showToast).not.toHaveBeenCalled();
    expect(onClear).not.toHaveBeenCalled();
  });

  it('toasts and clears a missing value once, then again after the parameter is removed', () => {
    const onClear = vi.fn();
    // initialProps would infer selected as string. The hook clears on null
    // when the parameter is removed, so the props type has to include null.
    const { rerender } = renderHook<void, { selected: string | null; loaded: boolean }>(
      ({ selected, loaded }) => useSelectionDeepLink({
        selected,
        loaded,
        exists: false,
        kindLabel: 'Pack',
        onClear,
      }),
      { initialProps: { selected: 'ghost', loaded: true } },
    );
    expect(showToast).toHaveBeenCalledTimes(1);
    expect(showToast).toHaveBeenCalledWith('error', 'Pack "ghost" not found');
    expect(onClear).toHaveBeenCalledTimes(1);

    rerender({ selected: 'ghost', loaded: true });
    expect(showToast).toHaveBeenCalledTimes(1);

    rerender({ selected: null, loaded: true });
    rerender({ selected: 'ghost', loaded: true });
    expect(showToast).toHaveBeenCalledTimes(2);
  });

  it('does not toast when the value names an item', () => {
    const onClear = vi.fn();
    renderHook(() => useSelectionDeepLink({
      selected: 'team-pack',
      loaded: true,
      exists: true,
      kindLabel: 'Pack',
      onClear,
    }));
    expect(showToast).not.toHaveBeenCalled();
    expect(onClear).not.toHaveBeenCalled();
  });
});
