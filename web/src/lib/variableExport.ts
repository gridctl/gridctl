import type { Consumer, Variable } from './api';
import { consumerCount } from '../components/vault/consumerHelpers';

// Metadata-only inventory of the variable store. Values are never read and
// never copied: each field is taken by name from an allowlist.

export interface VariableExportConsumer {
  kind: string;
  name: string;
  field: string;
  target?: string;
  targetKind?: string;
}

export interface VariableExportEntry {
  key: string;
  type: string;
  is_secret: boolean;
  set: string | null;
  description: string;
  docs: string;
  example: string;
  deprecated: string;
  last_rotated: string | null;
  used_by: number | null;
  consumers: VariableExportConsumer[] | null;
}

export interface VariableExportDocument {
  version: 1;
  exported_at: string;
  count: number;
  usage_known: boolean;
  variables: VariableExportEntry[];
}

function textOrEmpty(value: string | undefined): string {
  return value ?? '';
}

function copyConsumer(consumer: Consumer): VariableExportConsumer {
  const copy: VariableExportConsumer = {
    kind: consumer.kind,
    name: consumer.name ?? '',
    field: consumer.field,
  };
  if (consumer.target !== undefined) copy.target = consumer.target;
  if (consumer.targetKind !== undefined) copy.targetKind = consumer.targetKind;
  return copy;
}

function copyVariable(
  variable: Variable,
  usage: Record<string, Consumer[]>,
  usageLoaded: boolean,
): VariableExportEntry {
  const entry: VariableExportEntry = {
    key: variable.key,
    type: variable.type,
    is_secret: variable.is_secret,
    set: variable.set ?? null,
    description: textOrEmpty(variable.description),
    docs: textOrEmpty(variable.docs),
    example: textOrEmpty(variable.example),
    deprecated: textOrEmpty(variable.deprecated),
    last_rotated: variable.last_rotated ?? null,
    used_by: null,
    consumers: null,
  };
  if (usageLoaded) {
    const consumers = usage[variable.key] ?? [];
    entry.used_by = consumerCount(consumers);
    entry.consumers = consumers.map(copyConsumer);
  }
  return entry;
}

export function buildVariableExport(
  variables: readonly Variable[],
  usage: Record<string, Consumer[]>,
  usageLoaded: boolean,
  now: Date,
): VariableExportDocument {
  return {
    version: 1,
    exported_at: now.toISOString(),
    count: variables.length,
    usage_known: usageLoaded,
    variables: variables.map((variable) => copyVariable(variable, usage, usageLoaded)),
  };
}

export function variableExportFilename(now: Date): string {
  return `gridctl-variables-${now.toISOString().slice(0, 19).replaceAll(':', '-')}.json`;
}
