import type { Ref } from 'react';
import { Search, X } from 'lucide-react';

interface LibrarySearchFieldProps {
  /** Plural noun, as in "Search skills". */
  plural: string;
  value: string;
  onChange: (value: string) => void;
  inputRef?: Ref<HTMLInputElement>;
}

/**
 * The Library search field. The accessible name and the placeholder are the
 * same words ("Search skills", "Search skills…") in every segment.
 */
export function LibrarySearchField({ plural, value, onChange, inputRef }: LibrarySearchFieldProps) {
  const name = `Search ${plural}`;
  return (
    <div className="relative">
      <Search
        size={13}
        aria-hidden="true"
        className="absolute left-3 top-1/2 -translate-y-1/2 text-text-muted pointer-events-none"
      />
      <input
        ref={inputRef}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        placeholder={`${name}…`}
        aria-label={name}
        className="w-full bg-background/60 border border-border/40 rounded-lg pl-9 pr-8 py-2 text-sm text-text-primary placeholder:text-text-muted transition-colors"
      />
      {value !== '' && (
        <button
          type="button"
          onClick={() => onChange('')}
          aria-label="Clear search"
          className="icon-target absolute right-1.5 top-1/2 -translate-y-1/2 rounded hover:bg-surface-highlight transition-colors"
        >
          <X size={13} className="text-text-muted" />
        </button>
      )}
    </div>
  );
}
