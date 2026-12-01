import { createRef, type Ref } from 'react';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vitest';
import '@testing-library/jest-dom';
import { cleanup, render, screen } from '@testing-library/react';
import { Field, type FieldControl } from '../Field';
import { Input } from '../Input';
import { Select } from '../Select';
import { Textarea } from '../Textarea';

const uiDir = join(dirname(fileURLToPath(import.meta.url)), '..');

const controls = [
  { name: 'Input', Control: Input, tag: 'INPUT' },
  { name: 'Select', Control: Select, tag: 'SELECT' },
  { name: 'Textarea', Control: Textarea, tag: 'TEXTAREA' },
] as const;

describe('form controls', () => {
  it.each(controls)('$name renders one native element, passes props through, and forwards its ref', ({ Control, tag }) => {
    const ref = createRef<HTMLInputElement | HTMLSelectElement | HTMLTextAreaElement>();
    const { container } = render(
      <Control
        ref={ref as Ref<HTMLInputElement & HTMLSelectElement & HTMLTextAreaElement>}
        name="fragment"
        disabled
        data-track="yes"
        placeholder="Name"
      >
        {tag === 'SELECT' ? <option value="a">A</option> : undefined}
      </Control>,
    );
    const element = container.firstElementChild as HTMLElement;
    expect(container.childNodes).toHaveLength(1);
    expect(element.tagName).toBe(tag);
    expect(element).toHaveAttribute('name', 'fragment');
    expect(element).toBeDisabled();
    expect(element).toHaveAttribute('data-track', 'yes');
    expect(element).toHaveAttribute('placeholder', 'Name');
    expect(element).not.toHaveAttribute('aria-invalid');
    expect(element).not.toHaveAttribute('aria-describedby');
    expect(ref.current).toBe(element);
    if (tag === 'SELECT') expect(element).toHaveTextContent('A');
  });

  it('uses md classes by default and applies xs and sm', () => {
    const { rerender } = render(<Input placeholder="Name" />);
    const input = screen.getByPlaceholderText('Name');
    expect(input).toHaveClass('px-3', 'py-2', 'text-xs', 'rounded-lg', 'border-border-input');
    expect(input).not.toHaveClass('text-3xs');
    expect(input).not.toHaveClass('text-2xs');

    rerender(<Input placeholder="Name" size="sm" />);
    expect(screen.getByPlaceholderText('Name')).toHaveClass('text-2xs', 'py-1.5', 'px-2');
    expect(screen.getByPlaceholderText('Name')).not.toHaveClass('px-3', 'text-xs');

    rerender(<Input placeholder="Name" size="xs" />);
    expect(screen.getByPlaceholderText('Name')).toHaveClass('text-3xs', 'py-1', 'rounded');
    expect(screen.getByPlaceholderText('Name')).not.toHaveClass('rounded-lg', 'px-3');
  });

  it('drops size, padding, radius, and border color on the bare variant', () => {
    render(<Textarea variant="bare" placeholder="Body" size="xs" />);
    const area = screen.getByPlaceholderText('Body');
    expect(area).toHaveClass('border-0', 'bg-transparent', 'focus-visible:-outline-offset-2');
    for (const token of [
      'px-3',
      'py-2',
      'text-xs',
      'text-2xs',
      'text-3xs',
      'px-2',
      'py-1.5',
      'py-1',
      'rounded-lg',
      'rounded',
      'border-border-input',
      'border-status-error',
    ]) {
      expect(area).not.toHaveClass(token);
    }
  });

  it('adds font-mono when mono is set', () => {
    render(<Input mono placeholder="Name" />);
    expect(screen.getByPlaceholderText('Name')).toHaveClass('font-mono');
  });

  it('marks an invalid field control and leaves a valid one unmarked', () => {
    const { rerender } = render(<Input placeholder="Name" invalid />);
    const input = screen.getByPlaceholderText('Name');
    expect(input).toHaveAttribute('aria-invalid', 'true');
    expect(input).toHaveClass('border-status-error');
    expect(input).not.toHaveClass('border-border-input');

    rerender(<Input placeholder="Name" />);
    expect(screen.getByPlaceholderText('Name')).not.toHaveAttribute('aria-invalid');
    expect(screen.getByPlaceholderText('Name')).toHaveClass('border-border-input');
    expect(screen.getByPlaceholderText('Name')).not.toHaveClass('border-status-error');

    rerender(<Input placeholder="Name" aria-invalid={true} />);
    expect(screen.getByPlaceholderText('Name')).toHaveAttribute('aria-invalid', 'true');
    expect(screen.getByPlaceholderText('Name')).toHaveClass('border-status-error');

    rerender(<Input placeholder="Name" aria-invalid="true" />);
    expect(screen.getByPlaceholderText('Name')).toHaveClass('border-status-error');

    rerender(<Input placeholder="Name" aria-invalid={false} />);
    expect(screen.getByPlaceholderText('Name')).not.toHaveAttribute('aria-invalid');
    expect(screen.getByPlaceholderText('Name')).not.toHaveClass('border-status-error');
  });

  it('does not paint an error border on an invalid bare control', () => {
    render(<Input variant="bare" invalid placeholder="Name" />);
    const input = screen.getByPlaceholderText('Name');
    expect(input).toHaveAttribute('aria-invalid', 'true');
    expect(input).not.toHaveClass('border-status-error');
  });

  it('lets className override a default width', () => {
    render(<Input className="w-auto" placeholder="Name" />);
    const input = screen.getByPlaceholderText('Name');
    expect(input).toHaveClass('w-auto');
    expect(input).not.toHaveClass('w-full');
  });

  it.each(controls)('pairs $name with Field without call-site ARIA', ({ Control, tag }) => {
    render(
      <Field label="Name" help="Kebab-case" error="Name is required">
        {(field) => <Control field={field} />}
      </Field>,
    );
    const control = screen.getByLabelText(/^Name/);
    expect(control.tagName).toBe(tag);
    expect(control).toHaveAttribute('aria-invalid', 'true');
    const ids = control.getAttribute('aria-describedby')!.split(' ');
    expect(ids).toHaveLength(2);
    const texts = ids.map((id) => document.getElementById(id)?.textContent ?? '');
    expect(texts.join(' ')).toContain('Name is required');
    expect(texts.join(' ')).toContain('Kebab-case');
    ids.forEach((id) => expect(document.getElementById(id)).not.toBeNull());
  });

  it('merges described-by ids and lets an explicit id win', () => {
    let seen: FieldControl | undefined;
    render(
      <Field label="Name" error="Name is required">
        {(field) => {
          seen = field;
          return <Input field={field} id="explicit" aria-describedby="extra" />;
        }}
      </Field>,
    );
    const input = document.getElementById('explicit');
    expect(input).not.toBeNull();
    expect(input!.id).toBe('explicit');
    expect(input!.id).not.toBe(seen!.id);
    expect(input).toHaveAttribute('aria-describedby', `${seen!.describedBy} extra`);
    cleanup();

    render(<Input aria-describedby="extra" />);
    expect(screen.getByRole('textbox')).toHaveAttribute('aria-describedby', 'extra');
    cleanup();

    render(<Select />);
    expect(screen.getByRole('combobox')).not.toHaveAttribute('aria-describedby');
  });

  it('keeps outline and focus substitutes out of the primitive sources', () => {
    const patterns = [
      /(?:^|[\s"'`:])outline-(?:none|hidden|0)\b/,
      /\bfocus(?:-visible)?:(?:ring|border|bg)-/,
      /\bfocus-within:ring-/,
    ];
    const files = ['Input.tsx', 'Select.tsx', 'Textarea.tsx', 'formControl.ts'];
    const hits = files.flatMap((file) => {
      const text = readFileSync(join(uiDir, file), 'utf8');
      return patterns.flatMap((pattern) => {
        const match = text.match(pattern);
        return match ? [`${file}: ${match[0]}`] : [];
      });
    });
    expect(hits).toEqual([]);
    expect(readFileSync(join(uiDir, 'formControl.ts'), 'utf8')).not.toMatch(
      /text-text-(?:muted|secondary|primary)\//,
    );
  });
});
