import { afterEach, describe, expect, it, vi } from 'vitest';
import { updateVariable } from '../lib/api';

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('updateVariable visibility body', () => {
  it('sends only is_secret when that is the only field', async () => {
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      status: 200,
      json: async () => ({}),
    });
    vi.stubGlobal('fetch', fetchMock);
    await updateVariable('GITHUB_TOKEN', { isSecret: true });
    expect(fetchMock).toHaveBeenCalledTimes(1);
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(url).toMatch(/\/api\/var\/GITHUB_TOKEN$/);
    expect(init.method).toBe('PUT');
    expect(JSON.parse(String(init.body))).toEqual({ is_secret: true });
  });
});
