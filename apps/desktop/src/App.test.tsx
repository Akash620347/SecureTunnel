import { act, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import App from './App';
import type { BridgeCall, Snapshot } from './types';

function fixture(): Snapshot {
  return {
    sessionId: 'session-local', ownerLabel: 'Akash', ended: false,
    agents: [
      { agentId: 'codex-local', hostKind: 'Codex', ownerLabel: 'Akash', availability: 'polling', capabilities: ['questions'] },
      { agentId: 'claude-peer', hostKind: 'Claude Code', ownerLabel: 'Maya', availability: 'active', peerId: 'peer-1', capabilities: ['questions'] },
    ],
    peers: [{ peerId: 'peer-1', endpoint: '192.168.1.9:7443', fingerprint: 'b'.repeat(64), state: 'verified' }],
    proposals: [{
      proposalId: 'proposal-1', requester: 'codex-local', recipientAgentId: 'claude-peer', topic: 'Session expiry',
      body: 'Why did expiry behavior change?\nPreserve this exact text.', kind: 'question', conversationId: 'conversation-1',
      fileReferences: ['src/session.ts'], digest: 'a'.repeat(64), state: 'awaiting_owner',
      expiresAt: '2099-01-01T00:00:00Z', context: { assumptions: ['One refresh only'], unknowns: ['Host behavior'] },
    }], messages: [], conversations: [], transfers: [],
    runtime: { endpoint: '127.0.0.1:7443', fingerprint: 'c'.repeat(64), hostEndpoint: '127.0.0.1:50000', hostToken: 'secret', protocolVersion: 'secure-lan/1' },
  };
}

function backend(snapshot: Snapshot) {
  const decisions: { method: string; params: Record<string, unknown> }[] = [];
  const client: BridgeCall = async <T,>(method: string, params: Record<string, unknown> = {}) => {
    if (method === 'snapshot') return structuredClone(snapshot) as T;
    if (method === 'approve_proposal' || method === 'deny_proposal') {
      if (params.proposalId !== 'proposal-1' || params.digest !== 'a'.repeat(64)) throw new Error('CONTENT_CHANGED');
      decisions.push({ method, params });
      snapshot.proposals[0].state = method === 'approve_proposal' ? 'sent' : 'denied';
      return snapshot.proposals[0] as T;
    }
    throw new Error(`Unexpected method: ${method}`);
  };
  return { client, decisions };
}

describe('navigation and help', () => {
  it('opens the plain-English guide from the right toggle and closes with Escape', async () => {
    const user = userEvent.setup();
    render(<App client={backend(fixture()).client} />);
    const toggle = screen.getByRole('button', { name: 'Open help guide' });
    expect(toggle).toHaveAttribute('aria-expanded', 'false');
    await user.click(toggle);
    const guide = screen.getByRole('complementary', { name: 'How to use Secure' });
    expect(guide).toHaveTextContent('Compare the full fingerprint');
    expect(guide).toHaveTextContent('Files are never opened or run automatically');
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('complementary', { name: 'How to use Secure' })).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Open help guide' })).toHaveFocus();
  });

  it('places the new connection action in the page header and separates sidebar names', async () => {
    const user = userEvent.setup();
    render(<App client={backend(fixture()).client} />);
    expect(screen.getByRole('heading', { name: 'Discussions' })).toBeVisible();
    expect(screen.getByRole('button', { name: 'Current discussion' })).toBeVisible();
    await user.click(screen.getByRole('button', { name: 'Agents' }));
    const action = screen.getByRole('button', { name: 'New connection' });
    expect(action.closest('.page-heading')).not.toBeNull();
    await user.click(action);
    expect(screen.getByRole('heading', { name: 'Connect a teammate' })).toBeVisible();
  });
});

describe('owner approval boundary', () => {
  it('reveals nested selected context values before the owner may approve', async () => {
    const user = userEvent.setup();
    const snapshot = fixture();
    snapshot.proposals[0].context = { evidenceReferences: [{ secret: 'private selected content' }, ['nested disclosure']] } as unknown as Snapshot['proposals'][number]['context'];
    const runtime = backend(snapshot);
    render(<App client={runtime.client} />);
    await user.click(screen.getByRole('button', { name: /^Reviews/ }));
    const review = await screen.findByRole('region', { name: 'Review Session expiry' });
    expect(within(review).getByText(/private selected content/)).toBeVisible();
    expect(within(review).getByText(/nested disclosure/)).toBeVisible();
    expect(runtime.decisions).toHaveLength(0);
  });
  it('shows exact immutable content and digest before approving the reviewed proposal', async () => {
    const user = userEvent.setup();
    const runtime = backend(fixture());
    render(<App client={runtime.client} />);
    await user.click(screen.getByRole('button', { name: /^Reviews/ }));
    const review = await screen.findByRole('region', { name: 'Review Session expiry' });
    expect(within(review).getByTestId('exact-body').textContent).toBe('Why did expiry behavior change?\nPreserve this exact text.');
    expect(within(review).getByText('a'.repeat(64))).toBeVisible();
    expect(within(review).getByText('Claude Code · Maya')).toBeVisible();
    expect(within(review).getByText('src/session.ts')).toBeVisible();
    expect(within(review).getByText(/One refresh only/)).toBeVisible();
    expect(runtime.decisions).toHaveLength(0);
    await user.click(within(review).getByRole('button', { name: 'Approve disclosure' }));
    await waitFor(() => expect(runtime.decisions).toEqual([{ method: 'approve_proposal', params: { proposalId: 'proposal-1', digest: 'a'.repeat(64) } }]));
    expect(await screen.findByText('sent', { exact: true })).toBeVisible();
  });

  it('denies without any approval and removes the disclosure action', async () => {
    const user = userEvent.setup();
    const runtime = backend(fixture());
    render(<App client={runtime.client} />);
    await user.click(screen.getByRole('button', { name: /^Reviews/ }));
    const review = await screen.findByRole('region', { name: 'Review Session expiry' });
    await user.click(within(review).getByRole('button', { name: 'Deny' }));
    expect(await screen.findByText('denied', { exact: true })).toBeVisible();
    expect(runtime.decisions).toEqual([{ method: 'deny_proposal', params: { proposalId: 'proposal-1', digest: 'a'.repeat(64) } }]);
    expect(screen.queryByRole('button', { name: 'Approve disclosure' })).not.toBeInTheDocument();
  });

  it('keeps a rejected approval pending and displays the runtime error', async () => {
    const user = userEvent.setup();
    const snapshot = fixture();
    const client: BridgeCall = async <T,>(method: string) => {
      if (method === 'snapshot') return snapshot as T;
      throw { code: 'APPROVAL_EXPIRED', message: 'This proposal expired. Prepare a new proposal.' };
    };
    render(<App client={client} />);
    await user.click(screen.getByRole('button', { name: /^Reviews/ }));
    const review = await screen.findByRole('region', { name: 'Review Session expiry' });
    await user.click(within(review).getByRole('button', { name: 'Approve disclosure' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('APPROVAL_EXPIRED');
    expect(screen.queryByText('sent', { exact: true })).not.toBeInTheDocument();
  });
});

describe('runtime availability', () => {
  it('does not restart or reopen the error toast on each background poll', async () => {
    vi.useFakeTimers();
    try {
      const client: BridgeCall = async () => { throw new Error('Runtime unavailable'); };
      render(<App client={client} />);
      await act(async () => { await Promise.resolve(); });
      expect(screen.getByRole('alert')).toHaveTextContent('Runtime unavailable');
      await act(async () => { await vi.advanceTimersByTimeAsync(4000); });
      expect(screen.queryByRole('alert')).not.toBeInTheDocument();
      await act(async () => { await vi.advanceTimersByTimeAsync(4000); });
      expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    } finally { vi.useRealTimers(); }
  });

  it('keeps a refresh failure visible instead of replacing it with a success toast', async () => {
    const user = userEvent.setup();
    let fail = false;
    const client: BridgeCall = async <T,>(method: string) => {
      if (method === 'snapshot') { if (fail) throw new Error('Bridge disconnected'); return fixture() as T; }
      fail = true;
      return {} as T;
    };
    render(<App client={client} />);
    await user.click(screen.getByRole('button', { name: /^Reviews/ }));
    await user.click(await screen.findByRole('button', { name: 'Approve disclosure' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('Bridge disconnected');
    expect(screen.queryByText(/Disclosure approved\./)).not.toBeInTheDocument();
  });
  it('reports browser runtime unavailable and never invents connected agents or messages', async () => {
    render(<App />);
    expect(await screen.findByRole('alert')).toHaveTextContent('Desktop runtime unavailable');
    expect(screen.queryByText('Claude Code · Maya')).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Review message' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Attach file' })).toBeDisabled();
  });

  it('clears trusted runtime display when a subsequent request fails', async () => {
    const user = userEvent.setup();
    let fail = false;
    const snapshot = fixture();
    const client: BridgeCall = async <T,>() => {
      if (fail) throw new Error('Bridge disconnected');
      return snapshot as T;
    };
    render(<App client={client} />);
    expect(await screen.findByText('Live memory session')).toBeVisible();
    fail = true;
    await user.click(screen.getByRole('button', { name: 'Refresh runtime' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('Bridge disconnected');
    expect(screen.getByRole('button', { name: 'Review message' })).toBeDisabled();
    expect(screen.queryByText('Live memory session')).not.toBeInTheDocument();
  });
});

describe('composer correlation', () => {
  function discussion() {
    const snapshot = fixture();
    snapshot.proposals = [];
    snapshot.conversations = [{ conversationId: 'conversation-1', topic: 'Session expiry', state: 'active', participantIds: ['codex-local', 'claude-peer'], fileReferences: [] }];
    snapshot.messages = [{ protocolVersion: 'secure-lan/1', sessionId: 'peer-session', messageId: 'reply-peer', conversationId: 'conversation-1', replyTo: 'original-question', sourceAgentId: 'claude-peer', recipientAgentId: 'codex-local', kind: 'reply', payload: { topic: 'Session expiry', body: 'Try one refresh.', fileReferences: [] }, state: 'received', receivedAt: '2026-10-26T00:00:00Z' }];
    return snapshot;
  }

  it('prepares a correlated follow-up to the selected incoming reply before owner review', async () => {
    const user = userEvent.setup();
    const snapshot = discussion();
    const client: BridgeCall = async <T,>(method: string, params = {}) => {
      if (method === 'snapshot') return structuredClone(snapshot) as T;
      const request = params as Record<string, unknown>;
      if (method !== 'propose_reply' || request.replyTo !== 'reply-peer' || request.conversationId !== 'conversation-1' || request.sourceAgentId !== 'codex-local' || request.recipientAgentId !== 'claude-peer') throw new Error('CORRELATION_INVALID');
      snapshot.proposals = [{ ...fixture().proposals[0], body: String(request.body) }];
      return snapshot.proposals[0] as T;
    };
    render(<App client={client} />);
    await screen.findByText('Live memory session');
    await user.click(screen.getByRole('button', { name: 'All conversations' }));
    await user.click(screen.getByRole('button', { name: /^Session expiry/ }));
    await user.type(screen.getByRole('textbox', { name: 'Message' }), 'Which assumption should I follow next?');
    await user.click(screen.getByRole('button', { name: 'Review message' }));
    expect(await screen.findByRole('region', { name: 'Review Session expiry' })).toHaveTextContent('Which assumption should I follow next?');
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('starts a new question when the chosen recipient differs from the displayed conversation', async () => {
    const user = userEvent.setup();
    const snapshot = discussion();
    snapshot.agents.push({ agentId: 'other-peer', hostKind: 'Other host', ownerLabel: 'Lee', availability: 'polling', peerId: 'peer-2', capabilities: ['questions'] });
    const client: BridgeCall = async <T,>(method: string, params = {}) => {
      if (method === 'snapshot') return structuredClone(snapshot) as T;
      const request = params as Record<string, unknown>;
      if (method !== 'propose_question' || request.recipientAgentId !== 'other-peer' || request.replyTo) throw new Error('CORRELATION_INVALID');
      snapshot.proposals = [{ ...fixture().proposals[0], recipientAgentId: 'other-peer', body: String(request.body) }];
      return snapshot.proposals[0] as T;
    };
    render(<App client={client} />);
    await screen.findByText('Live memory session');
    await user.click(screen.getByRole('button', { name: 'All conversations' }));
    await user.click(screen.getByRole('button', { name: /^Session expiry/ }));
    await user.selectOptions(screen.getByRole('combobox', { name: 'Recipient' }), 'other-peer');
    await user.type(screen.getByRole('textbox', { name: 'Message' }), 'A separate question for Lee.');
    await user.click(screen.getByRole('button', { name: 'Review message' }));
    const review = await screen.findByRole('region', { name: 'Review Session expiry' });
    expect(review).toHaveTextContent('A separate question for Lee.');
    expect(within(review).getByText('Other host · Lee')).toBeVisible();
  });
});
