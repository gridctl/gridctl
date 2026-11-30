import { describe, it, expect } from 'vitest';
import '@testing-library/jest-dom';
import { render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { Button } from '../Button';

function classList(name: string): string[] {
  return screen.getByRole('button', { name }).className.split(/\s+/).filter(Boolean);
}

describe('Button', () => {
  it('renders the danger variant as a flat danger fill under white text', () => {
    render(<Button variant="danger">Delete</Button>);
    const button = screen.getByRole('button', { name: 'Delete' });
    expect(button).toHaveClass('bg-danger', 'text-white', 'hover:bg-danger-hover');
    expect(button.className).not.toMatch(/bg-gradient|from-|to-status-error|bg-danger\/\d+|status-error/);
  });

  it('defaults type to button and lets an explicit type win', () => {
    const { rerender } = render(<Button>Save</Button>);
    expect(screen.getByRole('button', { name: 'Save' })).toHaveAttribute('type', 'button');

    rerender(<Button type="submit">Save</Button>);
    expect(screen.getByRole('button', { name: 'Save' })).toHaveAttribute('type', 'submit');
  });

  it('forwards a ref to the button element', () => {
    const ref = createRef<HTMLButtonElement>();
    render(<Button ref={ref}>Save</Button>);
    expect(ref.current).toBe(screen.getByRole('button', { name: 'Save' }));
  });

  it('renders xs as a compact rounded-md control and keeps sm rounded-lg', () => {
    const { rerender } = render(<Button size="xs">Save</Button>);
    const xs = screen.getByRole('button', { name: 'Save' });
    expect(xs).toHaveClass('text-2xs', 'px-2', 'py-1', 'rounded-md');
    expect(xs).not.toHaveClass('rounded-lg');

    rerender(<Button size="sm">Save</Button>);
    const sm = screen.getByRole('button', { name: 'Save' });
    expect(sm).toHaveClass('rounded-lg', 'px-3', 'py-1.5', 'text-xs');
    expect(sm).not.toHaveClass('rounded-md');
  });

  it('keeps the existing md and lg size classes', () => {
    const { rerender } = render(<Button size="md">Save</Button>);
    expect(screen.getByRole('button', { name: 'Save' })).toHaveClass('px-4', 'py-2', 'text-sm', 'rounded-lg');

    rerender(<Button size="lg">Save</Button>);
    expect(screen.getByRole('button', { name: 'Save' })).toHaveClass('px-5', 'py-2.5', 'text-base', 'rounded-lg');
  });

  it('renders soft-primary as a tinted primary border', () => {
    render(<Button variant="soft-primary">Done</Button>);
    expect(screen.getByRole('button', { name: 'Done' })).toHaveClass(
      'bg-primary/10',
      'text-primary',
      'border-primary/40',
    );
  });

  it('drops gradient, shadow, and lift when flat', () => {
    const { rerender } = render(<Button variant="primary" flat>Save</Button>);
    let classes = classList('Save');
    expect(classes).not.toContain('bg-gradient-to-r');
    expect(classes.filter((cls) => cls.startsWith('shadow-'))).toEqual([]);
    expect(classes.filter((cls) => cls.includes('shadow-') && cls !== 'disabled:shadow-none')).toEqual([]);
    expect(classes.filter((cls) => cls.includes('translate-y'))).toEqual([]);
    expect(classes.filter((cls) => /^(?:[\w-]+:)?(?:from|to)-/.test(cls))).toEqual([]);
    expect(classes).toEqual(expect.arrayContaining(['bg-primary', 'text-background', 'hover:bg-primary-light']));

    rerender(<Button variant="danger" flat>Delete</Button>);
    classes = classList('Delete');
    expect(classes).not.toContain('bg-gradient-to-r');
    expect(classes.filter((cls) => cls.startsWith('shadow-'))).toEqual([]);
    expect(classes.filter((cls) => cls.includes('shadow-') && cls !== 'disabled:shadow-none')).toEqual([]);
    expect(classes.filter((cls) => cls.includes('translate-y'))).toEqual([]);
    expect(classes).toEqual(expect.arrayContaining(['bg-danger', 'text-white', 'hover:bg-danger-hover']));

    rerender(<Button variant="secondary" flat>Cancel</Button>);
    classes = classList('Cancel');
    expect(classes).not.toContain('bg-gradient-to-r');
    expect(classes.filter((cls) => cls.startsWith('shadow-'))).toEqual([]);
    expect(classes.filter((cls) => cls.includes('translate-y'))).toEqual([]);
    expect(classes).toEqual(expect.arrayContaining(['bg-surface-elevated', 'border-border']));
  });

  it('keeps the gradient on primary when flat is omitted', () => {
    render(<Button variant="primary">Save</Button>);
    const button = screen.getByRole('button', { name: 'Save' });
    expect(button).toHaveClass('bg-gradient-to-r', 'hover:-translate-y-0.5');
    expect(button.className).toMatch(/\bshadow-/);
  });

  it('leaves already-flat variants unchanged when flat is set', () => {
    const { rerender } = render(<Button variant="ghost">Quiet</Button>);
    const plain = screen.getByRole('button', { name: 'Quiet' }).className;
    rerender(<Button variant="ghost" flat>Quiet</Button>);
    expect(screen.getByRole('button', { name: 'Quiet' }).className).toBe(plain);

    rerender(<Button variant="outline-danger">Stop</Button>);
    const outline = screen.getByRole('button', { name: 'Stop' }).className;
    rerender(<Button variant="outline-danger" flat>Stop</Button>);
    expect(screen.getByRole('button', { name: 'Stop' }).className).toBe(outline);

    rerender(<Button variant="soft-primary">Done</Button>);
    const soft = screen.getByRole('button', { name: 'Done' }).className;
    rerender(<Button variant="soft-primary" flat>Done</Button>);
    expect(screen.getByRole('button', { name: 'Done' }).className).toBe(soft);
  });
});
