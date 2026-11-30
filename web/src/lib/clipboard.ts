// Copies text via the async clipboard API, falling back to the legacy
// textarea + execCommand path in contexts where the API is unavailable
// (non-secure origins, detached windows on some platforms). Returns true
// when a path copied the text, false otherwise. Never throws.
export async function copyTextToClipboard(text: string): Promise<boolean> {
  try {
    const clipboard = navigator.clipboard;
    if (clipboard && typeof clipboard.writeText === 'function') {
      await clipboard.writeText(text);
      return true;
    }
  } catch {
    // Fall through to the legacy path.
  }
  let textArea: HTMLTextAreaElement | null = null;
  try {
    if (typeof document.execCommand !== 'function') return false;
    textArea = document.createElement('textarea');
    textArea.value = text;
    document.body.appendChild(textArea);
    textArea.select();
    return document.execCommand('copy') === true;
  } catch {
    return false;
  } finally {
    textArea?.remove();
  }
}

// Clears the clipboard through the async API only. The legacy execCommand
// path copies the current selection, so an empty write would not clear it.
// Rejects when the API is missing or the write is refused.
export async function clearClipboard(): Promise<void> {
  const clipboard = navigator.clipboard;
  if (!clipboard || typeof clipboard.writeText !== 'function') {
    throw new Error('Clipboard is unavailable');
  }
  await clipboard.writeText('');
}
