// Copy is fixed to the runtime: warn is the default and does not stop
// serving changed definitions. Block withholds the server's tools, prompts,
// and resources from clients and refuses its calls; approving releases a
// hold with no restart once the server verifies clean.
// Do not claim the UI knows which policy is active.

const EXPLAINER =
  "A pin is a fingerprint gridctl records the first time it sees an MCP server's tool definitions, a skill's files, or a context fragment (trust on first use). Drift means the current content no longer matches its pin. By default drift is recorded for review and the changed content keeps being served. A drifted MCP server is held only when the stack sets ";

const SCHEMA_PINNING_BLOCK = 'gateway.security.schema_pinning.action: block';

const EXPLAINER_REST =
  ': its tools, prompts, and resources are withheld from clients and its calls are refused until the drift is approved. Approving releases the hold with no restart once the server verifies clean. Approving replaces the pin with the current content and adds an entry to the approval history. There is no undo.';

const SERVER_CONSEQUENCE_BEFORE =
  "While this drift is unapproved, the gateway keeps serving this MCP server's tools with the changed definitions (the default, ";

const SERVER_CONSEQUENCE_MID = '). If the stack sets ';

const SERVER_CONSEQUENCE_AFTER =
  ', the server is held instead: its tools, prompts, and resources are withheld from clients and its calls are refused. Approving pins the live definitions shown below as the new baseline and releases a held server with no restart once it verifies clean.';

export function PinsExplainer({ onDismiss }: { onDismiss: () => void }) {
  return (
    <section
      aria-label="About pins"
      className="flex-shrink-0 border-b border-border-subtle px-6 py-3 space-y-2"
    >
      <p className="text-xs text-text-secondary">
        {EXPLAINER}
        <code className="font-mono">{SCHEMA_PINNING_BLOCK}</code>
        {EXPLAINER_REST}
      </p>
      <p>
        <a
          href="https://github.com/gridctl/gridctl/blob/main/docs/config-schema.md#security"
          target="_blank"
          rel="noreferrer"
          className="text-xs text-text-secondary underline underline-offset-2 hover:text-text-primary"
        >
          Schema pinning reference
        </a>
      </p>
      <button
        type="button"
        onClick={onDismiss}
        className="text-xs text-text-secondary hover:text-text-primary hover:underline"
      >
        Dismiss
      </button>
    </section>
  );
}

export function PinDriftConsequence({ kind }: { kind: 'server' | 'skill' | 'context' }) {
  return (
    <p className="w-full text-2xs text-text-secondary">
      {kind === 'server' && (
        <>
          {SERVER_CONSEQUENCE_BEFORE}
          <code className="font-mono">action: warn</code>
          {SERVER_CONSEQUENCE_MID}
          <code className="font-mono">schema_pinning.action: block</code>
          {SERVER_CONSEQUENCE_AFTER}
        </>
      )}
      {kind === 'skill' &&
        'Pin drift does not stop this skill from being served. Approving pins the current files as the new baseline.'}
      {kind === 'context' &&
        'Pin drift does not block projection: the changed fragment may already be in your clients. Approving pins the current content as the new baseline.'}
    </p>
  );
}
