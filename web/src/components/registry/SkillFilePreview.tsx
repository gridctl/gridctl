import { useEffect, useState } from 'react';
import { fetchSkillFile } from '../../lib/api';
import { describeError, isCancellation } from '../../lib/describeError';
import { formatFileSize } from '../../lib/skillFiles';
import type { SkillFile } from '../../types';

const PREVIEW_LIMIT = 256 * 1024;

const DENIED_EXTENSIONS = new Set([
  '.png',
  '.jpg',
  '.jpeg',
  '.gif',
  '.webp',
  '.svg',
  '.ico',
  '.pdf',
  '.zip',
  '.gz',
  '.tar',
  '.woff',
  '.woff2',
  '.ttf',
  '.bin',
  '.exe',
  '.so',
  '.dylib',
  '.wasm',
]);

interface PreviewResult {
  path: string;
  text?: string;
  error?: string;
}

function extensionOf(path: string): string {
  const base = path.split('/').pop() ?? path;
  const dot = base.lastIndexOf('.');
  if (dot < 0) return '';
  return base.slice(dot).toLowerCase();
}

function fileName(path: string): string {
  return path.split('/').pop() ?? path;
}

/**
 * Read-only text preview of one supporting file. Content is untrusted and is
 * rendered only as a text node. A response for a path that is no longer
 * selected is discarded.
 */
export function SkillFilePreview({
  skillName,
  file,
  onClose,
}: {
  skillName: string;
  file: SkillFile;
  onClose: () => void;
}) {
  const denied = DENIED_EXTENSIONS.has(extensionOf(file.path));
  const tooLarge = file.size > PREVIEW_LIMIT;
  const blocked = denied || tooLarge;
  const [attempt, setAttempt] = useState(0);
  const [result, setResult] = useState<PreviewResult | null>(null);

  useEffect(() => {
    if (blocked) return;
    let active = true;
    fetchSkillFile(skillName, file.path)
      .then((text) => {
        if (active) setResult({ path: file.path, text });
      })
      .catch((err) => {
        if (!active || isCancellation(err)) return;
        setResult({ path: file.path, error: describeError(err, 'Preview').text });
      });
    return () => {
      active = false;
    };
  }, [skillName, file.path, blocked, attempt]);

  const current = result?.path === file.path ? result : null;
  const name = fileName(file.path);

  let body;
  if (denied) {
    body = <p className="text-3xs text-text-muted">No preview for this file type.</p>;
  } else if (tooLarge) {
    body = (
      <p className="text-3xs text-text-muted">Too large to preview ({formatFileSize(file.size)}).</p>
    );
  } else if (!current) {
    body = (
      <p role="status" className="text-3xs text-text-muted">
        Loading {name}…
      </p>
    );
  } else if (current.error) {
    body = (
      <div className="flex items-center gap-2">
        <p className="text-3xs text-status-error">{current.error}</p>
        <button
          type="button"
          onClick={() => {
            setResult(null);
            setAttempt((n) => n + 1);
          }}
          className="text-3xs text-primary hover:text-primary-light"
        >
          Retry
        </button>
      </div>
    );
  } else if (current.text?.includes('\u0000')) {
    body = <p className="text-3xs text-text-muted">Binary file, no preview.</p>;
  } else if (current.text === '') {
    body = <p className="text-3xs text-text-muted">Empty file.</p>;
  } else {
    body = (
      <pre className="font-mono text-3xs text-text-secondary overflow-auto max-h-48 whitespace-pre">
        {current.text}
      </pre>
    );
  }

  return (
    <div
      role="region"
      aria-label={`Preview of ${file.path}`}
      className="border-t border-border/30 mx-2 mb-2 px-1 pt-2"
    >
      <div className="flex items-center gap-2 mb-1.5">
        <span className="font-mono text-3xs text-text-secondary truncate flex-1" title={file.path}>
          {file.path}
        </span>
        <span className="font-mono text-3xs text-text-muted flex-shrink-0">{formatFileSize(file.size)}</span>
        <button
          type="button"
          onClick={onClose}
          className="text-3xs text-primary hover:text-primary-light flex-shrink-0"
        >
          Close preview
        </button>
      </div>
      {body}
    </div>
  );
}
