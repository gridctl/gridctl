import { beforeEach, describe, expect, it, vi } from 'vitest';

vi.mock('../lib/gatewayRequest', () => ({
  gatewayRequest: vi.fn(),
  AuthError: class AuthError extends Error {},
  GatewayRequestError: class GatewayRequestError extends Error {
    kind: string;
    constructor(kind: string, message: string) {
      super(message);
      this.kind = kind;
    }
  },
}));

import { fetchSkillFile } from '../lib/api';
import { gatewayRequest } from '../lib/gatewayRequest';

describe('fetchSkillFile', () => {
  beforeEach(() => {
    vi.mocked(gatewayRequest).mockResolvedValue({
      status: 200,
      ok: true,
      headers: { get: () => null },
      text: async () => 'body',
    } as unknown as Response);
  });

  it('percent-encodes each path segment and keeps the slashes', async () => {
    await fetchSkillFile('s', 'references/a b#c.md');
    expect(gatewayRequest).toHaveBeenCalledWith(
      '/api/registry/skills/s/files/references/a%20b%23c.md',
      expect.anything(),
    );
  });

  it('encodes a question mark inside a segment', async () => {
    await fetchSkillFile('s', 'notes/why?.md');
    expect(gatewayRequest).toHaveBeenCalledWith(
      '/api/registry/skills/s/files/notes/why%3F.md',
      expect.anything(),
    );
  });
});
