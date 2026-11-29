import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import '@testing-library/jest-dom/vitest';
import { useRef, useState } from 'react';
import { render, screen, fireEvent } from '@testing-library/react';
import { useLibraryListKeys } from '../useLibraryListKeys';

function Harness({
  names = ['alpha', 'mid', 'zebra'],
  onNew,
  enabled = true,
  withSearch = true,
}: {
  names?: string[];
  onNew?: () => void;
  enabled?: boolean;
  withSearch?: boolean;
}) {
  const [selected, setSelected] = useState<string | null>(null);
  const listRef = useRef<HTMLDivElement>(null);
  const searchRef = useRef<HTMLInputElement>(null);
  useLibraryListKeys({
    names,
    selected,
    onSelect: setSelected,
    containerRef: listRef,
    searchRef: withSearch ? searchRef : undefined,
    onNew,
    enabled,
  });
  return (
    <>
      {withSearch && <input ref={searchRef} aria-label="Search skills" defaultValue="keep" />}
      {/* Before the list, so a document-wide aria-current lookup would hit this first. */}
      <button type="button" aria-current="true" data-testid="file-button">
        open-file
      </button>
      <div ref={listRef} data-testid="list">
        {names.map((name) => (
          <div key={name} aria-current={selected === name ? 'true' : undefined} data-testid={`row-${name}`}>
            {name}
          </div>
        ))}
      </div>
      <div data-testid="selected">{selected ?? ''}</div>
    </>
  );
}

describe('useLibraryListKeys', () => {
  const scrolled: Element[] = [];

  beforeEach(() => {
    scrolled.length = 0;
    vi.spyOn(HTMLElement.prototype, 'scrollIntoView').mockImplementation(function (this: HTMLElement) {
      scrolled.push(this);
    });
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('selects the first item on j and the last on k when nothing is selected', () => {
    render(<Harness />);
    fireEvent.keyDown(document.body, { key: 'j' });
    expect(screen.getByTestId('selected')).toHaveTextContent('alpha');
    fireEvent.keyDown(document.body, { key: 'k' });
    expect(screen.getByTestId('selected')).toHaveTextContent('zebra');
  });

  it('moves to the next and previous name', () => {
    render(<Harness />);
    fireEvent.keyDown(document.body, { key: 'j' });
    fireEvent.keyDown(document.body, { key: 'j' });
    expect(screen.getByTestId('selected')).toHaveTextContent('mid');
    fireEvent.keyDown(document.body, { key: 'k' });
    expect(screen.getByTestId('selected')).toHaveTextContent('alpha');
  });

  it('focuses search on / and leaves a slash typed into an input alone', () => {
    render(<Harness />);
    fireEvent.keyDown(document.body, { key: '/' });
    const input = screen.getByRole('textbox', { name: 'Search skills' });
    expect(input).toHaveFocus();
    expect(fireEvent.keyDown(input, { key: '/' })).toBe(true);
    expect(screen.getByTestId('selected')).toHaveTextContent('');
  });

  it('calls onNew for a bare n and ignores n without that callback', () => {
    const onNew = vi.fn();
    const { unmount } = render(<Harness onNew={onNew} />);
    fireEvent.keyDown(document.body, { key: 'n' });
    expect(onNew).toHaveBeenCalledTimes(1);
    unmount();

    render(<Harness />);
    expect(fireEvent.keyDown(document.body, { key: 'n' })).toBe(true);
  });

  it('does nothing while a modal dialog is open', () => {
    const onNew = vi.fn();
    render(<Harness onNew={onNew} />);
    const dialog = document.createElement('div');
    dialog.setAttribute('aria-modal', 'true');
    document.body.appendChild(dialog);
    expect(fireEvent.keyDown(document.body, { key: 'j' })).toBe(true);
    expect(fireEvent.keyDown(document.body, { key: 'n' })).toBe(true);
    expect(fireEvent.keyDown(document.body, { key: '/' })).toBe(true);
    expect(screen.getByTestId('selected')).toHaveTextContent('');
    expect(onNew).not.toHaveBeenCalled();
    expect(screen.getByRole('textbox', { name: 'Search skills' })).not.toHaveFocus();
    dialog.remove();
  });

  it('scrolls the list item into view and not a file button outside the list', () => {
    render(<Harness />);
    fireEvent.keyDown(document.body, { key: 'j' });
    expect(scrolled).toEqual([screen.getByTestId('row-alpha')]);
    expect(scrolled).not.toContain(screen.getByTestId('file-button'));
  });
});
