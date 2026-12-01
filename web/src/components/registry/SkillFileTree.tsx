import { useState, useEffect, useMemo } from 'react';
import {
  File,
  FolderOpen,
  Folder,
  Plus,
  Trash2,
  ChevronDown,
  ChevronRight,
} from 'lucide-react';
import { cn } from '../../lib/cn';
import { fetchSkillFiles, writeSkillFile, deleteSkillFile } from '../../lib/api';
import { FILE_SORTS, formatFileSize, groupFilesByDir, type FileSort } from '../../lib/skillFiles';
import { showToast } from '../ui/Toast';
import { ConfirmDialog } from '../ui/ConfirmDialog';
import { FailureBanner } from '../ui/EmptyState';
import type { SkillFile } from '../../types';
import { describeError, isCancellation } from '../../lib/describeError';
import { SkillFilePreview } from './SkillFilePreview';

interface SkillFileTreeProps {
  skillName: string;
  /** Hide the write affordances (add file, delete file) for read-only surfaces
   *  like the Library inspector. Defaults to false (full editor behavior). */
  readOnly?: boolean;
  /** Lets the editor raise its height cap while a preview is open. */
  onPreviewOpenChange?: (open: boolean) => void;
}

export function SkillFileTree({ skillName, readOnly = false, onPreviewOpenChange }: SkillFileTreeProps) {
  const [files, setFiles] = useState<SkillFile[]>([]);
  const [sort, setSort] = useState<FileSort>('name');
  const [loading, setLoading] = useState(!!skillName);
  const [expandedDirs, setExpandedDirs] = useState<Set<string>>(new Set(['scripts', 'references', 'assets']));
  const [showNewFile, setShowNewFile] = useState(false);
  const [newFilePath, setNewFilePath] = useState('');
  const [pendingDelete, setPendingDelete] = useState<string | null>(null);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [attempt, setAttempt] = useState(0);
  const [selectedPath, setSelectedPath] = useState<string | null>(null);

  // Flag loading when the skill changes (state adjustment during render, so
  // the spinner commits together with the switch).
  const [prevSkillName, setPrevSkillName] = useState(skillName);
  if (prevSkillName !== skillName) {
    setPrevSkillName(skillName);
    setLoading(!!skillName);
    setLoadError(null);
    setFiles([]);
    setSelectedPath(null);
  }

  // Fetch files on mount and when skill changes
  useEffect(() => {
    if (!skillName) return;
    let cancelled = false;
    fetchSkillFiles(skillName)
      .then((list) => {
        if (cancelled) return;
        setFiles(list);
        setLoadError(null);
        setLoading(false);
      })
      .catch((err) => {
        // A cancelled fetch stays on the loading line rather than claiming
        // the skill has no files.
        if (cancelled || isCancellation(err)) return;
        setLoadError(describeError(err, 'Load files').text);
        setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [skillName, attempt]);

  const retry = () => {
    setLoadError(null);
    setLoading(true);
    setAttempt((n) => n + 1);
  };

  const toggleDir = (dir: string) => {
    setExpandedDirs((prev) => {
      const next = new Set(prev);
      if (next.has(dir)) next.delete(dir);
      else next.add(dir);
      return next;
    });
  };

  const handleCreateFile = async () => {
    if (!newFilePath.trim()) return;
    try {
      await writeSkillFile(skillName, newFilePath.trim(), '');
      showToast('success', `File created: ${newFilePath}`);
      setNewFilePath('');
      setShowNewFile(false);
      const updated = await fetchSkillFiles(skillName);
      setFiles(updated);
      setLoadError(null);
    } catch (err) {
      if (!isCancellation(err)) {
        const described = describeError(err, 'Create file');
        showToast('error', described.text, { detail: described.fullDetail });
      }
    }
  };

  const handleDeleteFile = async (path: string) => {
    try {
      await deleteSkillFile(skillName, path);
      showToast('success', `File deleted: ${path}`);
      const updated = await fetchSkillFiles(skillName);
      setFiles(updated);
      setLoadError(null);
    } catch (err) {
      if (!isCancellation(err)) {
        const described = describeError(err, 'Delete file');
        showToast('error', described.text, { detail: described.fullDetail });
      }
    }
  };

  const grouped = groupFilesByDir(files, sort);
  const selectedFile = useMemo(
    () => (selectedPath ? files.find((file) => file.path === selectedPath) ?? null : null),
    [files, selectedPath],
  );
  const previewOpen = selectedFile !== null;

  useEffect(() => {
    onPreviewOpenChange?.(previewOpen);
    return () => onPreviewOpenChange?.(false);
  }, [previewOpen, onPreviewOpenChange]);

  if (loading) {
    return <p className="text-3xs text-text-muted p-2">Loading files...</p>;
  }

  return (
    <div className="border-t border-border/30">
      {/* Header */}
      <div className="flex items-center justify-between gap-2 px-3 py-1.5">
        <span className="text-3xs text-text-muted uppercase tracking-wider">Files</span>
        <div className="flex items-center gap-2">
          {files.length > 1 && <FileSortControl sort={sort} onChange={setSort} />}
          {!readOnly && (
            <button
              onClick={() => setShowNewFile(!showNewFile)}
              className="text-3xs text-primary hover:text-primary-light flex items-center gap-0.5 transition-colors"
            >
              <Plus size={10} /> Add
            </button>
          )}
        </div>
      </div>

      {/* New file input */}
      {!readOnly && showNewFile && (
        <div className="px-3 pb-2 flex items-center gap-1.5">
          <input
            value={newFilePath}
            onChange={(e) => setNewFilePath(e.target.value)}
            placeholder="scripts/my-script.sh"
            className="flex-1 bg-background/60 border border-border/40 rounded px-2 py-1 text-3xs font-mono text-text-primary placeholder:text-text-muted"
            onKeyDown={(e) => e.key === 'Enter' && handleCreateFile()}
          />
          <button
            onClick={handleCreateFile}
            className="px-2 py-1 text-3xs text-primary bg-primary/10 rounded hover:bg-primary/20 transition-colors"
          >
            Create
          </button>
        </div>
      )}

      {/* File list */}
      {loadError ? (
        <FailureBanner message={loadError} onRetry={retry} className="mx-2 mt-0 mb-2" />
      ) : files.length === 0 ? (
        <p className="text-3xs text-text-muted px-3 pb-2 italic">No supporting files</p>
      ) : (
        <div className="px-2 pb-2 space-y-0.5">
          {Object.entries(grouped).map(([dir, dirFiles]) => (
            <div key={dir}>
              <button
                onClick={() => toggleDir(dir)}
                className="w-full flex items-center gap-1.5 px-1 py-0.5 text-3xs text-text-secondary hover:text-text-primary transition-colors"
              >
                {expandedDirs.has(dir) ? <ChevronDown size={10} /> : <ChevronRight size={10} />}
                {expandedDirs.has(dir) ? <FolderOpen size={10} className="text-primary" /> : <Folder size={10} className="text-text-muted" />}
                <span className="font-mono">{dir}/</span>
                <span className="text-text-muted">({dirFiles.length})</span>
              </button>
              {expandedDirs.has(dir) && (
                <div className="ml-4 space-y-0.5">
                  {dirFiles.map((file) => (
                    <div
                      key={file.path}
                      className={cn(
                        'flex items-center gap-1.5 px-1 py-0.5 rounded hover:bg-surface-highlight/50 group',
                        selectedPath === file.path && 'bg-primary/10',
                      )}
                    >
                      <File size={9} className="text-text-muted flex-shrink-0" />
                      <button
                        type="button"
                        onClick={() =>
                          setSelectedPath((current) => (current === file.path ? null : file.path))
                        }
                        aria-current={selectedPath === file.path ? 'true' : undefined}
                        className="text-3xs font-mono text-text-secondary hover:text-primary flex-1 text-left truncate transition-colors"
                      >
                        {file.path.split('/').pop()}
                      </button>
                      <span className="text-3xs text-text-muted font-mono">
                        {formatFileSize(file.size)}
                      </span>
                      {!readOnly && (
                        <button
                          type="button"
                          onClick={() => setPendingDelete(file.path)}
                          title="Delete file"
                          aria-label={`Delete file ${file.path}`}
                          className="hit-target opacity-0 group-hover:opacity-100 group-focus-within:opacity-100 hover-none:opacity-100 p-1.5 rounded text-text-muted hover:text-status-error hover:bg-status-error/10 focus:opacity-100 transition-all"
                        >
                          <Trash2 size={10} />
                        </button>
                      )}
                    </div>
                  ))}
                </div>
              )}
            </div>
          ))}
        </div>
      )}
      {selectedFile && (
        <SkillFilePreview
          skillName={skillName}
          file={selectedFile}
          onClose={() => setSelectedPath(null)}
        />
      )}
      {!readOnly && (
        <ConfirmDialog
          isOpen={pendingDelete !== null}
          onClose={() => setPendingDelete(null)}
          onConfirm={() => {
            const path = pendingDelete;
            setPendingDelete(null);
            if (path) void handleDeleteFile(path);
          }}
          title="Delete file"
          message={
            <p>
              Delete <span className="font-mono text-primary">{pendingDelete}</span>?
            </p>
          }
          confirmLabel={`Delete "${pendingDelete ? pendingDelete.split('/').pop() : ''}"`}
          variant="danger"
        />
      )}
    </div>
  );
}

/**
 * Compact segmented control for the file ordering, matching the Library's Sort
 * and Group controls. Rendered only when there is more than one file, so a
 * single-file skill gets no control that cannot change anything.
 */
function FileSortControl({ sort, onChange }: { sort: FileSort; onChange: (s: FileSort) => void }) {
  return (
    <div className="flex items-center gap-0.5" role="group" aria-label="Sort files by">
      <span className="text-3xs uppercase tracking-wider text-text-muted">Sort</span>
      {FILE_SORTS.map((opt) => (
        <button
          key={opt.key}
          type="button"
          onClick={() => onChange(opt.key)}
          aria-pressed={sort === opt.key}
          className={cn(
            'px-1.5 py-0.5 rounded text-3xs font-medium transition-colors',
            sort === opt.key
              ? 'bg-primary/10 text-primary'
              : 'text-text-muted hover:text-text-secondary hover:bg-surface-highlight',
          )}
        >
          {opt.label}
        </button>
      ))}
    </div>
  );
}


