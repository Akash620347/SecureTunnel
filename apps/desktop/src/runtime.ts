import { invoke, isTauri } from '@tauri-apps/api/core';
import type { BridgeCall, Snapshot } from './types';

export const bridgeCall: BridgeCall = async <T,>(method: string, params: Record<string, unknown> = {}) => {
  if (!isTauri()) throw new Error('Desktop runtime unavailable. Open the Secure desktop app to start a private bridge session.');
  return invoke<T>('bridge_call', { method, params });
};

export function normalizeSnapshot(value: Snapshot): Snapshot {
  if (!value?.sessionId || !value.runtime?.fingerprint) throw new Error('Invalid bridge snapshot. Restart the desktop session.');
  return {
    ...value, agents: value.agents ?? [], peers: value.peers ?? [], proposals: value.proposals ?? [],
    messages: value.messages ?? [], conversations: value.conversations ?? [], transfers: value.transfers ?? [],
  };
}

export function describeError(error: unknown): string {
  if (typeof error === 'string') return error;
  if (error && typeof error === 'object' && 'message' in error) {
    const code = 'code' in error ? `${String(error.code)} · ` : '';
    return `${code}${String(error.message)}`;
  }
  return 'Bridge request failed. Refresh the runtime and try again.';
}
