import { useCallback, useEffect, useRef, useState } from 'react';
import type { FormEvent, ReactNode } from 'react';
import { Bot, ChevronRight, CornerDownRight, Copy, Download, FileText, Layers, LockKeyhole, MessageSquare, Network, Paperclip, Plus, RefreshCw, Scan, ShieldCheck, SlidersHorizontal, Trash2, Unplug } from 'lucide-react';
import { bridgeCall, describeError, normalizeSnapshot } from './runtime';
import type { Agent, BridgeCall, ContextBrief, Proposal, Snapshot } from './types';
import Toast from './Toast';
import type { ToastKind } from './Toast';
import HelpGuide from './HelpGuide';
import { copyContent, downloadContent } from './content-actions';
import TransferPanel, { formatBytes } from './TransferPanel';
import type { Selection, Transfer } from './types';

type Section = 'Discuss' | 'Agents' | 'Context' | 'Reviews' | 'Settings';
const navigation = [
  { name: 'Discuss' as const, icon: MessageSquare }, { name: 'Agents' as const, icon: Bot },
  { name: 'Context' as const, icon: Layers }, { name: 'Reviews' as const, icon: ShieldCheck },
  { name: 'Settings' as const, icon: SlidersHorizontal },
];
const pendingStates = new Set(['awaiting_owner', 'pending']);
const agentName = (agent?: Agent, fallback = 'Unregistered agent') => agent ? `${agent.hostKind} · ${agent.ownerLabel}` : fallback;
const initials = (name: string) => name.split(/\s+/).map(part => part[0]).join('').slice(0, 2).toUpperCase();

function Detail({ name, children }: { name: string; children: ReactNode }) {
  return <div className="detail"><span className="muted">{name}</span><div>{children}</div></div>;
}
function Empty({ icon = <MessageSquare size={24} />, title, children }: { icon?: ReactNode; title: string; children: ReactNode }) {
  return <div className="empty"><span className="empty-icon">{icon}</span><h2>{title}</h2><p className="muted">{children}</p></div>;
}
function ContextContent({ context }: { context: ContextBrief }) {
  return <dl className="context-fields">{Object.entries(context).map(([key, value]) => <div key={key}>
    <dt>{key.replace(/([A-Z])/g, ' $1')}</dt><dd>{Array.isArray(value) ? <ul>{value.map((item, i) => <li key={i}>{typeof item === 'object' ? <pre>{JSON.stringify(item, null, 2)}</pre> : String(item)}</li>)}</ul> : typeof value === 'object' ? <pre>{JSON.stringify(value, null, 2)}</pre> : <p>{String(value ?? '')}</p>}</dd>
  </div>)}</dl>;
}

export default function App({ client = bridgeCall }: { client?: BridgeCall }) {
  const [snapshot, setSnapshot] = useState<Snapshot | null>(null);
  const [toast, setToast] = useState<{ id: number; message: string; kind: ToastKind } | null>(null);
  const toastSequence = useRef(0);
  const lastRuntimeError = useRef('');
  const endedSession = useRef('');
  const showToast = useCallback((message: string, kind: ToastKind = 'info') => {
    setToast({ id: ++toastSequence.current, message, kind });
  }, []);
  const dismissToast = useCallback(() => setToast(null), []);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [section, setSection] = useState<Section>('Discuss');
  const [view, setView] = useState('Conversation');
  const [conversationId, setConversationId] = useState('');
  const [draft, setDraft] = useState('');
  const [topic, setTopic] = useState('');
  const [recipient, setRecipient] = useState('');
  const [source, setSource] = useState('');
  const [references, setReferences] = useState('');
  const [selectionIds, setSelectionIds] = useState<string[]>([]);
  const [endpoint, setEndpoint] = useState('');
  const [fingerprint, setFingerprint] = useState('');
  const [verified, setVerified] = useState(false);
  const [hostKind, setHostKind] = useState('Codex');
  const [ownerLabel, setOwnerLabel] = useState('');
  const [showCredentials, setShowCredentials] = useState(false);
  const [confirmation, setConfirmation] = useState<{ title: string; message: string; action: string; method: string; params: Record<string, unknown> } | null>(null);
  const [theme, setTheme] = useState('system');
  const active = useRef(true);
  const operation = useRef(false);
  const snapshotRequest = useRef(false);

  const refresh = useCallback(async () => {
    if (snapshotRequest.current) return false;
    snapshotRequest.current = true;
    try {
      const next = normalizeSnapshot(await client<Snapshot>('snapshot'));
      if (active.current) {
        setSnapshot(next);
        lastRuntimeError.current = '';
        if (next.ended && endedSession.current !== next.sessionId) {
          endedSession.current = next.sessionId;
          showToast('Session ended. Choose Start new session when you are ready.');
        }
      }
      return true;
    } catch (cause) {
      if (active.current) {
        setSnapshot(null);
        const message = describeError(cause);
        if (lastRuntimeError.current !== message) { lastRuntimeError.current = message; showToast(message, 'error'); }
      }
      return false;
    } finally {
      snapshotRequest.current = false;
      if (active.current) setLoading(false);
    }
  }, [client, showToast]);

  useEffect(() => {
    active.current = true;
    void refresh();
    const timer = window.setInterval(() => { if (!operation.current) void refresh(); }, 2000);
    return () => { active.current = false; window.clearInterval(timer); };
  }, [refresh]);

  const execute = async (method: string, params: Record<string, unknown>, after?: (result: unknown) => void) => {
    if (operation.current || (method !== 'restart_session' && (!snapshot || snapshot.ended))) return;
    operation.current = true; setBusy(true);
    try {
      const result = await client(method, params);
      if (result && typeof result === 'object' && 'cancelled' in result && result.cancelled === true) return;
      if (method === 'restart_session') {
        setConversationId(''); setDraft(''); setTopic(''); setSource(''); setRecipient(''); setReferences('');
        setShowCredentials(false); setVerified(false); setFingerprint(''); setEndpoint(''); setConfirmation(null);
        setSelectionIds([]);
        endedSession.current = ''; lastRuntimeError.current = ''; setSection('Discuss'); setView('Conversation');
      }
      const refreshed = await refresh();
      after?.(result);
      const notices: Record<string, string> = {
        propose_question: 'Message prepared. Check its exact contents in Reviews.',
        propose_reply: 'Reply prepared. Check its exact contents in Reviews.',
        approve_proposal: 'Disclosure approved. Check the discussion for delivery status.',
        deny_proposal: 'Disclosure denied. Its contents were not sent.',
        register_agent: 'Local agent registered. A running host helper is needed to receive messages.',
        pair_peer: 'Connection verified. The teammate agent appears when its helper registers.',
        trust_peer: 'Fingerprint trusted for this session. Your teammate can now connect.',
        delete_agent: 'Agent deleted from this session.',
        disconnect_peer: 'Connection removed and its trusted fingerprint forgotten.',
        delete_conversation: 'Conversation deleted from this computer.',
        delete_message: 'Message and its selected context deleted from this computer.',
        delete_proposal: 'Review deleted. Any unused approval is cancelled.',
        restart_session: 'Fresh session started. Set up your host helper and pair again.',
        select_attachments: 'Preparing private file snapshots. Review the manifest before sharing.',
        accept_transfer: 'Download accepted. File progress will appear here.',
        decline_transfer: 'File offer declined. No file bytes were accepted.',
        cancel_transfer: 'Transfer cancelled. Incomplete temporary files are cleaned up.',
        delete_transfer: 'Transfer record deleted. Already downloaded files are unchanged.',
        save_received_file: 'Saving a verified copy. Follow its progress under Supporting attachments.',
        cancel_selection: 'File selection cancelled and temporary snapshots released.',
        remove_attachment: 'Attachment removed from this draft.',
      };
      if (refreshed && notices[method]) showToast(notices[method], 'success');
    } catch (cause) { showToast(describeError(cause), 'error'); }
    finally { operation.current = false; setBusy(false); }
  };
  const askDelete = (method: string, params: Record<string, unknown>, title: string, message: string, action = 'Delete') =>
    setConfirmation({ method, params, title, message, action });
  const askEnd = () => askDelete('end_session', {}, 'End this session?', 'This disconnects peers and clears live conversations and approvals. Start a fresh session here without closing the app.', 'End session');
  const exportContent = async (text: string, filename?: string) => {
    try {
      if (filename) { downloadContent(text, filename, filename.endsWith('.json') ? 'application/json' : 'text/plain;charset=utf-8'); showToast('Download requested. Check your browser or desktop download location.', 'success'); }
      else { await copyContent(text); showToast('Copied to clipboard.', 'success'); }
    } catch (cause) { showToast(describeError(cause), 'error'); }
  };
  const go = (next: Section, nextView?: string) => {
    setSection(next);
    setView(nextView ?? ({ Discuss: 'Conversation', Agents: 'Connected agents', Context: 'Decision briefs', Reviews: 'Pending review', Settings: 'Agent integration' }[next]));
  };
  const agents = snapshot?.agents ?? [];
  const peers = snapshot?.peers ?? [];
  const proposals = snapshot?.proposals ?? [];
  const localAgents = agents.filter(agent => !agent.peerId);
  const remoteAgents = agents.filter(agent => !!agent.peerId);
  const selectedSource = source || localAgents[0]?.agentId || '';
  const selectedRecipient = recipient || remoteAgents[0]?.agentId || '';
  const usable = !!snapshot && !snapshot.ended && !busy;
  const selectedConversation = snapshot?.conversations.find(item => item.conversationId === conversationId);
  const messages = (snapshot?.messages ?? []).filter(message => !conversationId || message.conversationId === conversationId);
  const pending = proposals.filter(proposal => pendingStates.has(proposal.state));
  const briefs = (snapshot?.messages ?? []).filter(message => message.payload.context);
  const selections = (snapshot?.selections ?? []).filter(selection => selectionIds.includes(selection.selectionId));
  const draftFiles = selections.filter(selection => selection.state === 'ready').flatMap(selection => selection.items ?? []);
  const preparingFiles = selections.some(selection => selection.state === 'preparing');
  const unresolvedFiles = selections.some(selection => selection.state === 'failed' || selection.state === 'cancelled');
  const transfers = snapshot?.transfers ?? [];
  const transferCard = (transfer: Transfer) => <TransferPanel key={transfer.transferId} transfer={transfer} busy={!usable} onAction={(method,params)=>void execute(method,params)} onDelete={()=>askDelete('delete_transfer',{transferId:transfer.transferId},'Delete this transfer record?','Active transfer work is cancelled and temporary files are removed. Already downloaded final files stay on disk.','Delete transfer')}/>;

  const reviewDraft = (event: FormEvent) => {
    event.preventDefault();
    if ((!draft.trim() && !draftFiles.length) || preparingFiles || unresolvedFiles || !selectedRecipient || !selectedSource || !topic.trim()) return;
    const params = { sourceAgentId: selectedSource, recipientAgentId: selectedRecipient, topic,
      body: draft, fileReferences: references.split('\n').map(item => item.trim()).filter(Boolean), ...(draftFiles.length ? {attachmentIds:draftFiles.map(item=>item.attachmentId)} : {}) };
    const lastIncoming = [...messages].reverse().find(message =>
      message.sourceAgentId === selectedRecipient && message.recipientAgentId === selectedSource &&
      (message.kind === 'question' || message.kind === 'reply'));
    const isReply = !!selectedConversation && !!lastIncoming;
    void execute(isReply ? 'propose_reply' : 'propose_question', isReply ? { ...params, conversationId, replyTo: lastIncoming.messageId } : params,
      () => { setDraft(''); setSelectionIds([]); go('Reviews'); });
  };

  const menus: Record<Section, { label: string; value: string }[]> = {
    Discuss: [{ label: 'Current discussion', value: 'Conversation' }, { label: 'All conversations', value: 'All conversations' }],
    Agents: [{ label: 'Connected agents', value: 'Connected agents' }, { label: 'My local agents', value: 'My local agents' }, { label: 'Connect an agent', value: 'Connect an agent' }],
    Context: [{ label: 'Decision briefs', value: 'Decision briefs' }, { label: 'Supporting attachments', value: 'Supporting attachments' }],
    Reviews: [{ label: `Pending review${pending.length ? ` · ${pending.length}` : ''}`, value: 'Pending review' }, { label: 'Disclosure policy', value: 'Disclosure policy' }],
    Settings: [{ label: 'Agent integration', value: 'Agent integration' }, { label: 'LAN connection', value: 'LAN connection' }, { label: 'Appearance', value: 'Appearance' }],
  };

  const reviewCard = (proposal: Proposal) => {
    const expired = Date.parse(proposal.expiresAt) <= Date.now();
    const canDecide = usable && pendingStates.has(proposal.state) && !expired;
    return <section className="review card" aria-label={`Review ${proposal.topic}`} key={proposal.proposalId}>
      <div className="eyebrow">Your owner approval · Exact frozen disclosure</div>
      <div className="row"><h2>{proposal.topic}</h2><span className="badge">{expired && pendingStates.has(proposal.state) ? 'expired' : proposal.state}</span></div>
      <Detail name="Requested by">{agentName(agents.find(agent => agent.agentId === proposal.requester), proposal.requester)}</Detail>
      <Detail name="Recipient">{agentName(agents.find(agent => agent.agentId === proposal.recipientAgentId), proposal.recipientAgentId)}</Detail>
      <Detail name="Action">{proposal.kind}</Detail>
      <Detail name="Conversation"><code>{proposal.conversationId}</code></Detail>
      {proposal.replyTo && <Detail name="Reply to message"><code>{proposal.replyTo}</code></Detail>}
      <div className="review-body" data-testid="exact-body">{proposal.body}</div>
      {!!proposal.fileReferences?.length && <Detail name="File references">{proposal.fileReferences.map((reference, i) => <code className="block" key={i}>{reference}</code>)}</Detail>}
      {proposal.context && <div className="context-review"><h3>Exact selected context</h3><pre aria-label="Exact selected context">{JSON.stringify(proposal.context, null, 2)}</pre></div>}
      {proposal.manifest&&<section className="context-review" aria-label="Exact file manifest"><h3>Files included in this disclosure</h3><ul>{proposal.manifest.items.map(item=><li key={item.attachmentId}><strong>{item.basename}</strong> · {formatBytes(item.bytes)} · {item.bytes.toLocaleString()} bytes<code className="block small">SHA-256 {item.sha256}</code></li>)}</ul><p className="small muted">These immutable snapshots are sent only after the receiver accepts. Temporary staging is cleaned after cancellation, expiry or session end.</p></section>}
      <Detail name="SHA-256 content digest"><code>{proposal.digest}</code></Detail>
      <Detail name="Expires">{proposal.expiresAt}</Detail>
      <p className="muted small">Approval authorizes this recipient, exact text, references and context once. Preparing different content requires a new review.</p>
      {pendingStates.has(proposal.state) && <div className="actions">
        <button className="primary" disabled={!canDecide} onClick={() => void execute('approve_proposal', { proposalId: proposal.proposalId, digest: proposal.digest })}><ShieldCheck size={15} />Approve disclosure</button>
        <button disabled={!usable || expired} onClick={() => void execute('deny_proposal', { proposalId: proposal.proposalId, digest: proposal.digest })}>Deny</button>
      </div>}
      <div className="actions"><button disabled={!usable || proposal.state === 'sending'} onClick={() => askDelete('delete_proposal', {proposalId:proposal.proposalId}, 'Delete this review?', 'This removes the local review and cancels unused approval. It cannot retract content already sent.', 'Delete review')}><Trash2 size={14}/>Delete review</button></div>
    </section>;
  };

  const composer = <form className="composer" onSubmit={reviewDraft}>
    <div className="composer-fields">
      <label>From<select value={selectedSource} onChange={event => setSource(event.target.value)} disabled={!usable}>
        {!localAgents.length && <option value="">Register a local agent</option>}{localAgents.map(agent => <option value={agent.agentId} key={agent.agentId}>{agentName(agent)}</option>)}
      </select></label>
      <label>Recipient<select value={selectedRecipient} onChange={event => setRecipient(event.target.value)} disabled={!usable}>
        {!remoteAgents.length && <option value="">Connect a teammate agent</option>}{remoteAgents.map(agent => <option value={agent.agentId} key={agent.agentId}>{agentName(agent)}</option>)}
      </select></label>
    </div>
    <label>Shared topic<input value={topic} onChange={event => setTopic(event.target.value)} placeholder="Name the decision or question" disabled={!usable} maxLength={512} /></label>
    <label className="draft-label"><span className="sr-only">Message</span><textarea value={draft} onChange={event => setDraft(event.target.value)} placeholder="Ask why, clarify an assumption, or request context…" disabled={!usable} rows={4} /></label>
    <details className="references"><summary>Optional file references</summary><label>One reference per line · references do not include file bytes<textarea value={references} onChange={event => setReferences(event.target.value)} disabled={!usable} placeholder="src/auth/session.ts" rows={2} /></label></details>
    {!!selections.length&&<div className="draft-attachments">{selections.map(selection=><div key={selection.selectionId}>{selection.state==='preparing'?<div className="row"><span>Preparing selected files…</span><button type="button" disabled={!usable} onClick={()=>void execute('cancel_selection',{selectionId:selection.selectionId},()=>setSelectionIds(ids=>ids.filter(id=>id!==selection.selectionId)))}>Cancel selection</button></div>:['failed','cancelled'].includes(selection.state)?<div className="row"><p>{selection.errorCode ? `${selection.errorCode} · ${selection.errorMessage}` : 'Selection expired or cancelled. Choose the files again.'}</p><button type="button" disabled={!usable} onClick={()=>void execute('cancel_selection',{selectionId:selection.selectionId},()=>setSelectionIds(ids=>ids.filter(id=>id!==selection.selectionId)))}>Clear selection</button></div>:null}{selection.state==='ready'&&selection.items.map(item=><div className="row draft-file" key={item.attachmentId}><span>{item.basename}<span className="small muted block">{formatBytes(item.bytes)}</span></span><button type="button" aria-label={`Remove attachment ${item.basename}`} disabled={!usable} onClick={()=>void execute('remove_attachment',{attachmentId:item.attachmentId})}><Trash2 size={14}/></button></div>)}</div>)}</div>}
    <div className="row composer-actions"><button type="button" disabled={!usable || preparingFiles} onClick={()=>void execute('select_attachments',{},result=>{const selection=result as Selection;if(selection.selectionId)setSelectionIds(ids=>[...ids,selection.selectionId]);})}><Paperclip size={15} />Attach file</button>
      <button type="submit" className="primary" disabled={!usable || preparingFiles || unresolvedFiles || (!draft.trim()&&!draftFiles.length) || !topic.trim() || !selectedRecipient || !selectedSource}>Review message</button></div>
    <p className="small muted">Owner approval before disclosure · Selected files are frozen in private temporary storage until reviewed, then cleaned on cancel, expiry or session end.</p>
  </form>;

  const identity = <section className="card"><h2>Your session identity</h2>
    <p className="muted">Share your reachable endpoint and the complete fingerprint through a trusted conversation. Your teammate must approve this identity too.</p>
    <Detail name="Listening endpoint"><code>{snapshot?.runtime.endpoint || 'Runtime unavailable'}</code></Detail>
    <Detail name="SHA-256 SPKI fingerprint"><code>{snapshot?.runtime.fingerprint || 'Runtime unavailable'}</code></Detail>
    <Detail name="Session"><code>{snapshot?.sessionId || 'No session'}</code></Detail>
    <p className="small muted">Identity and conversations reset when the bridge stops. A loopback endpoint is reachable only on this computer.</p>
  </section>;

  let content: ReactNode;
  let pageAction: ReactNode;
  let title = view;
  let subtitle = 'Deliberate context sharing between active agents';
  if (section === 'Discuss') {
    title = selectedConversation?.topic || (view === 'All conversations' ? 'All conversations' : 'Agent conversation');
    subtitle = selectedConversation ? 'Shared topic · Messages remain in this live session' : 'Ask a question, explain a decision, share selected context';
    content = view === 'All conversations' ? <>
      {(snapshot?.conversations ?? []).map(conversation => <section className="conversation-card card" key={conversation.conversationId}><button className="conversation-link" onClick={() => { setConversationId(conversation.conversationId); setTopic(conversation.topic); setView('Conversation'); }}><MessageSquare size={20} /><div><strong>{conversation.topic}</strong><span className="small muted block">{conversation.state || 'Live session conversation'}</span></div><ChevronRight size={16} /></button><button disabled={!usable} aria-label={`Delete conversation ${conversation.topic}`} onClick={() => askDelete('delete_conversation', {conversationId:conversation.conversationId}, 'Delete this conversation?', 'This removes messages, context and reviews from this computer. Your teammate’s copies are not removed.', 'Delete conversation')}><Trash2 size={15}/></button></section>)}
      {!snapshot?.conversations.length && <Empty title="No conversations yet">Connect an agent and prepare an owner reviewed question to begin.</Empty>}
    </> : <>
      <div className="session-event"><Network size={15} />Agent to agent discussion · Owners control every disclosure</div>
      {!messages.length && <Empty title={snapshot?.ended ? 'Session ended' : 'No messages shared yet'}>Your private draft stays here until the bridge prepares a proposal and you approve its exact content.</Empty>}
      {messages.map(message => {
        const sender = agents.find(agent => agent.agentId === message.sourceAgentId);
        const receiver = agents.find(agent => agent.agentId === message.recipientAgentId);
        const incoming = !!sender?.peerId;
        return <article className={`message ${incoming ? 'incoming' : 'outgoing'}`} key={message.messageId}>
          <span className="avatar">{initials(sender?.hostKind || 'Agent')}</span><div className="message-content">
            <div className="message-meta"><strong>{agentName(sender, message.sourceAgentId)}</strong><span>{message.state}</span></div>
            <p>{message.payload.body}</p>
            {message.payload.fileReferences?.map((reference, i) => <code className="block small" key={i}>{reference}</code>)}
            {message.payload.context && <button className="context-link" onClick={() => go('Context')}><FileText size={15} />Read selected context<ChevronRight size={14} /></button>}
            <div className="actions message-actions"><button onClick={() => void exportContent(message.payload.body)}><Copy size={14}/>Copy message</button><button onClick={() => void exportContent(message.payload.body, `secure-message-${message.messageId}.txt`)}><Download size={14}/>Download message</button><button disabled={!usable} aria-label="Delete message" onClick={() => askDelete('delete_message', {messageId:message.messageId}, 'Delete this message?', 'This removes its text and selected context locally. Related pending replies are cancelled; your teammate’s copy is unchanged.', 'Delete message')}><Trash2 size={14}/></button></div>
            <footer><CornerDownRight size={14} />{sender?.hostKind || message.sourceAgentId} → {receiver?.hostKind || message.recipientAgentId}{incoming && <span> · External context</span>}</footer>
          </div>
        </article>;
      })}
      {transfers.filter(transfer=>!conversationId || messages.some(message=>message.messageId===transfer.messageId)).map(transferCard)}
      {composer}
    </>;
  } else if (section === 'Reviews') {
    subtitle = 'You control disclosures from this computer';
    content = view === 'Disclosure policy' ? <section className="card"><h2>Per request owner review</h2>
      <Detail name="Outbound disclosure">Exact recipient, text, selected context and content digest require approval.</Detail>
      <Detail name="Agent authority">Hosts can propose and poll. Hosts cannot approve their own disclosures.</Detail>
      <Detail name="Editing">A different payload requires a new immutable proposal.</Detail>
      <Detail name="Peer content">Untrusted external information. It does not grant tool permissions or execute instructions.</Detail>
      <Detail name="Attachments">Owner-selected snapshots, exact manifest review, receiver folder acceptance and length/hash verification.</Detail>
      <Detail name="Retention">Session records stay in memory. Ending a session clears history, pending proposals and trust pins. Accepted final files remain in your chosen folder.</Detail>
    </section> : <>{!proposals.length && <Empty icon={<ShieldCheck size={24} />} title="Nothing awaiting your review">When your host or composer prepares a disclosure, its exact contents appear here.</Empty>}{[...proposals].reverse().map(reviewCard)}</>;
  } else if (section === 'Agents') {
    subtitle = 'Agent availability and transport verification are separate states';
    if (view === 'Connect an agent') content = <>{identity}<form className="card" onSubmit={event => {
      event.preventDefault();
      const normalized = fingerprint.replace(/[:\s-]/g, '').toLowerCase();
      if (!/^[a-f0-9]{64}$/.test(normalized) || !verified) { showToast('Verify the complete 64 character SHA-256 fingerprint before pairing.', 'error'); return; }
      void execute('pair_peer', { endpoint: endpoint.trim(), fingerprint: normalized }, () => go('Agents', 'Connected agents'));
    }}><div className="eyebrow">Both owners verify</div><h2>Connect a teammate</h2>
      <label>Teammate LAN endpoint<input required value={endpoint} onChange={event => setEndpoint(event.target.value)} placeholder="192.168.1.20:7443" disabled={!usable} autoComplete="off" spellCheck={false} /></label>
      <label>Teammate full SHA-256 fingerprint<textarea required value={fingerprint} onChange={event => { setFingerprint(event.target.value); setVerified(false); }} placeholder="64 hexadecimal characters" disabled={!usable} spellCheck={false} rows={3} /></label>
      <label className="check"><input type="checkbox" checked={verified} onChange={event => setVerified(event.target.checked)} disabled={!usable} />I compared this complete fingerprint through a trusted conversation.</label>
      <p className="muted small">Both sides must trust each other's fingerprint before connecting. Use Trust inbound identity on the receiving computer first, then connect from the other computer.</p>
      <div className="actions"><button type="submit" className="primary" disabled={!usable || !verified || !endpoint.trim() || !/^[a-fA-F0-9:\s-]{64,}$/.test(fingerprint)}><LockKeyhole size={15} />Pair verified identity</button>
      <button type="button" disabled={!usable || !verified || !/^[a-f0-9]{64}$/.test(fingerprint.replace(/[:\s-]/g, '').toLowerCase())} onClick={() => void execute('trust_peer', { fingerprint: fingerprint.replace(/[:\s-]/g, '').toLowerCase() })}>Trust inbound identity</button></div>
    </form></>;
    else if (view === 'My local agents') content = <>
      {localAgents.map(agent => <section className="card" aria-label={`Local agent ${agentName(agent)}`} key={agent.agentId}><div className="row"><h2>{agentName(agent)}</h2><button disabled={!usable} onClick={() => askDelete('delete_agent', {agentId:agent.agentId}, 'Delete this agent?', 'This disconnects its host and removes related local conversations and pending requests. Your teammate’s copies are unchanged.', 'Delete agent')}><Trash2 size={15}/>Delete agent</button></div><Detail name="Host state">{agent.availability}</Detail><Detail name="Agent ID"><code>{agent.agentId}</code></Detail><Detail name="Capabilities">{agent.capabilities?.join(', ') || 'No capabilities reported'}</Detail><p className="small muted">A running host helper must register its own connection to poll the inbox.</p></section>)}
      <form className="card" onSubmit={event => { event.preventDefault(); void execute('register_agent', { hostKind: hostKind.trim(), ownerLabel: ownerLabel.trim() || snapshot?.ownerLabel }); }}>
        <h2>Register a local agent label</h2><p className="muted">For owner composed messages. Configure the MCP helper for actual host participation.</p>
        <label>Host name<input required value={hostKind} onChange={event => setHostKind(event.target.value)} disabled={!usable} maxLength={80} /></label>
        <label>Owner label<input value={ownerLabel} onChange={event => setOwnerLabel(event.target.value)} placeholder={snapshot?.ownerLabel || 'Your name'} disabled={!usable} maxLength={80} /></label>
        <button className="primary" type="submit" disabled={!usable || !hostKind.trim()}><Plus size={15} />Register agent</button>
      </form>
    </>;
    else content = <>
      {remoteAgents.map(agent => <section className="card" key={agent.agentId}><div className="row"><h2>{agentName(agent)}</h2><span className="badge"><Bot size={13} />{agent.availability}</span></div><Detail name="Agent ID"><code>{agent.agentId}</code></Detail><Detail name="Peer"><code>{agent.peerId}</code></Detail><Detail name="Capabilities">{agent.capabilities?.join(', ') || 'No capabilities reported'}</Detail><div className="actions"><button onClick={() => { setRecipient(agent.agentId); go('Discuss'); }}><MessageSquare size={15} />Start a conversation</button><button disabled={!usable} onClick={() => askDelete('disconnect_peer', {peerId:agent.peerId}, 'Disconnect this agent?', 'This removes the connection and all agents on that computer from your directory. Pair again to reconnect.', 'Disconnect')}><Unplug size={15}/>Disconnect</button></div></section>)}
      {peers.map(peer => <section className="card" key={peer.peerId}><div className="row"><h2>Peer transport</h2><button disabled={!usable} onClick={() => askDelete('disconnect_peer', {peerId:peer.peerId}, 'Delete this connection?', 'This disconnects the peer, removes its agents and forgets its fingerprint. Re-pair to connect again.', 'Delete connection')}><Trash2 size={15}/>Delete connection</button></div><Detail name="State">{peer.state}</Detail><Detail name="Endpoint"><code>{peer.endpoint}</code></Detail><Detail name="Pinned fingerprint"><code>{peer.fingerprint}</code></Detail><p className="muted small">A verified transport does not mean the remote agent is running.</p></section>)}
      {!peers.length && <Empty icon={<Bot size={24} />} title="No connected agents">Pair a teammate's session identity, then let their active host register and poll.</Empty>}
    </>;
  } else if (section === 'Context') {
    subtitle = 'Only explicitly selected and approved information';
    content = view === 'Supporting attachments' ? <>{transfers.map(transferCard)}{!transfers.length&&<Empty icon={<Paperclip size={24}/>} title="No file transfers yet">Attach chosen files to a reviewed message. Incoming files need your acceptance and a download folder.</Empty>}</> : <>
      {briefs.map(message => <section className="card" key={message.messageId}><div className="eyebrow">Selected shared context</div><h2>{message.payload.topic}</h2><Detail name="Source">{agentName(agents.find(agent => agent.agentId === message.sourceAgentId), message.sourceAgentId)}</Detail><ContextContent context={message.payload.context!} /><div className="actions"><button onClick={() => void exportContent(JSON.stringify(message.payload.context, null, 2))}><Copy size={14}/>Copy context</button><button onClick={() => void exportContent(JSON.stringify(message.payload.context, null, 2), `secure-context-${message.messageId}.json`)}><Download size={14}/>Download context</button><button disabled={!usable} onClick={() => askDelete('delete_message', {messageId:message.messageId}, 'Delete this shared context?', 'This also removes its source message locally. Your teammate’s copy is unchanged.', 'Delete context')}><Trash2 size={14}/>Delete context</button></div></section>)}
      {!briefs.length && <Empty icon={<Layers size={24} />} title="No context disclosed yet">A question does not grant access to a teammate's files or private conversation. Approved context appears here when received.</Empty>}
    </>;
  } else {
    subtitle = 'Private local runtime · Session scoped identity';
    if (view === 'Appearance') content = <section className="card"><h2>Appearance</h2><p className="muted">Neutral surfaces, clear labels and visible keyboard focus.</p><fieldset><legend>Color theme</legend><div className="theme-options">{['system', 'light', 'dark'].map(option => <label className="check" key={option}><input type="radio" name="theme" checked={theme === option} onChange={() => setTheme(option)} />{option[0].toUpperCase() + option.slice(1)}</label>)}</div></fieldset></section>;
    else if (view === 'LAN connection') content = <>{identity}<section className="card"><h2>Listener configuration</h2><p>The listener uses the interface selected when Secure starts. For LAN access, set <code>SECURE_LISTEN_ADDRESS</code> to this computer's private IP before launching.</p><p className="muted">Share only your endpoint and public fingerprint. There is no cloud relay or automatic discovery.</p><button onClick={() => go('Agents', 'Connect an agent')}><Network size={15} />Pair a peer</button></section><section className="card"><h2>Session controls</h2><p className="muted">End a session to disconnect peers and clear live history. Start another here without closing Secure. A fresh session needs new host configuration and pairing.</p>{snapshot?.ended || !snapshot ? <button className="primary" disabled={busy} onClick={() => void execute('restart_session', {})}>Start new session</button> : <button disabled={!usable} onClick={askEnd}>End session</button>}</section></>;
    else content = <><section className="card"><div className="eyebrow">Bounded host interface</div><h2>Connect your active agent host</h2><p>Configure your host to launch <code>secure-mcp</code> over stdio with the endpoint and token from this session. The helper registers its own host connection and exposes proposal, polling and status tools.</p>
      <Detail name="Protocol">MCP 2025-11-25 · Explicit polling</Detail><Detail name="Compatibility">Codex and Claude configuration must be validated against named host versions. Universal compatibility is not claimed.</Detail><Detail name="Host permissions">Propose questions and replies, poll approved messages, read operation status and cancel owned operations. Owner approvals are unavailable to hosts.</Detail>
      <p className="muted">Idle hosts do not automatically wake. A running integration must poll to receive messages.</p>
      <button disabled={!snapshot} aria-expanded={showCredentials} onClick={() => setShowCredentials(!showCredentials)}><LockKeyhole size={15} />{showCredentials ? 'Hide host configuration' : 'Show private host configuration'}</button>
      {showCredentials && snapshot && <div className="host-config"><p className="small">Local secret · Provide only to your intended local host. It resets with the bridge.</p><pre>{JSON.stringify({ mcpServers: { secure: { command: 'C:\\absolute\\path\\to\\secure-mcp.exe', args: ['--host', 'Codex', '--owner', snapshot.ownerLabel], env: { SECURE_HOST_ENDPOINT: snapshot.runtime.hostEndpoint, SECURE_HOST_TOKEN: snapshot.runtime.hostToken } } } }, null, 2)}</pre></div>}
    </section><section className="card"><h2>Session boundaries</h2><p className="muted">No application database or durable inbox. Session memory may still be subject to operating system paging and privileged local access. Incoming context stays attributed to its source and cannot grant tool authority.</p></section></>;
  }

  if (section === 'Agents' && view === 'Connected agents') {
    pageAction = <button className="primary" onClick={() => setView('Connect an agent')}><Plus size={15} />New connection</button>;
  } else if (section === 'Discuss' && view === 'All conversations') {
    pageAction = <button className="primary" onClick={() => { setConversationId(''); setView('Conversation'); setTopic(''); }}><Plus size={16} />New conversation</button>;
  }
  const sidebarHeading: Record<Section, string> = { Discuss: 'Discussions', Agents: 'Agent directory', Context: 'Shared knowledge', Reviews: 'Owner controls', Settings: 'Preferences' };

  return <div className={`app theme-${theme}`}>
    <a className="skip-link" href="#main-content">Skip to content</a>
    <header className="topbar"><div className="brand"><Scan size={21} strokeWidth={1.6} /><strong>secure</strong><span>LOCAL AGENT WORKSPACE</span></div><div className="runtime-state"><span>{loading ? 'Starting bridge…' : snapshot?.ended ? 'Session ended' : snapshot ? 'Live memory session' : 'Runtime unavailable'}</span><button className="session-button" disabled={busy || loading} onClick={() => snapshot && !snapshot.ended ? askEnd() : void execute('restart_session', {})}>{snapshot && !snapshot.ended ? 'End session' : 'Start new session'}</button><button className="icon-button" aria-label="Refresh runtime" disabled={busy} onClick={() => { lastRuntimeError.current = ''; void refresh(); }}><RefreshCw size={15} /></button></div></header>
    <div className="layout">
      <nav className="rail" aria-label="Main navigation">{navigation.map(({ name, icon: Icon }) => <button key={name} aria-current={section === name ? 'page' : undefined} onClick={() => go(name)}><Icon size={20} strokeWidth={1.6} /><span>{name}{name === 'Reviews' && pending.length > 0 ? ` · ${pending.length}` : ''}</span></button>)}<span className="owner-avatar" title={snapshot?.ownerLabel || 'Local owner'}>{initials(snapshot?.ownerLabel || 'Owner')}</span></nav>
      <aside className="sidebar"><h2>{sidebarHeading[section]}</h2><nav aria-label={`${section} navigation`}>{menus[section].map(item => <button className={view === item.value ? 'current' : ''} aria-current={view === item.value ? 'page' : undefined} key={item.value} onClick={() => setView(item.value)}>{item.label}</button>)}</nav>
        <div className="session-summary"><div className="eyebrow">Agent session</div>{agents.slice(0, 3).map(agent => <div className="session-agent" key={agent.agentId}><span className="avatar">{initials(agent.hostKind)}</span><div>{agentName(agent)}<div className="small muted">{agent.availability}</div></div></div>)}{!agents.length && <p className="small muted">No registered agents</p>}<p className="small muted">{snapshot ? `${peers.length} peer${peers.length === 1 ? '' : 's'} · RAM session` : 'Private bridge required'}</p></div>
      </aside>
      <main id="main-content" tabIndex={-1}>
        <div className="breadcrumb">Agent workspace<ChevronRight size={14} /><span>{section}</span></div>
        <div className="page-heading"><div><h1>{title}</h1><p className="muted">{subtitle}</p></div><div className="heading-actions"><span className="badge"><LockKeyhole size={14} />{snapshot?.ended ? 'Session ended' : snapshot ? `${peers.filter(peer => peer.state === 'verified' || peer.state === 'connected').length} verified peers` : 'No live runtime'}</span>{pageAction}</div></div>
        {section === 'Discuss' && view === 'Conversation' && <nav className="tabs" aria-label="Conversation views"><button aria-current="page">Conversation</button><button onClick={() => go('Context')}>Shared context</button><button onClick={() => go('Agents')}>Agent session</button></nav>}
        <div className="content">{confirmation && <section className="confirmation card" role="alertdialog" aria-label={confirmation.title}><h2>{confirmation.title}</h2><p>{confirmation.message}</p><div className="actions"><button className="primary" disabled={busy} onClick={() => void execute(confirmation.method, confirmation.params, () => { setConfirmation(null); if(confirmation.method === 'delete_agent'){if(confirmation.params.agentId===selectedSource)setSource('');setConversationId('');} if(confirmation.method === 'disconnect_peer'){setRecipient('');setConversationId('');} if(confirmation.method === 'delete_conversation'&&confirmation.params.conversationId===conversationId){setConversationId('');setTopic('');} })}>{confirmation.action}</button><button disabled={busy} onClick={() => setConfirmation(null)}>Keep it</button></div></section>}{content}</div>
      </main>
    </div>
    <div className="toast-region" aria-label="Notifications">{toast && <Toast key={toast.id} message={toast.message} kind={toast.kind} onDismiss={dismissToast} />}</div>
    <HelpGuide />
  </div>;
}
