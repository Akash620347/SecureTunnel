export interface Agent {
  agentId: string; hostKind: string; ownerLabel: string;
  availability: string; peerId?: string; capabilities: string[];
}
export interface Peer { peerId: string; endpoint: string; fingerprint: string; state: string }
export interface ContextBrief {
  explanation?: string; assumptions?: string[]; evidenceReferences?: string[];
  constraints?: string[]; unknowns?: string[]; [key: string]: unknown;
}
export interface Proposal {
  proposalId: string; requester: string; recipientAgentId: string; topic: string;
  body: string; kind: string; conversationId: string; replyTo?: string;
  fileReferences: string[]; context?: ContextBrief; digest: string; state: string; expiresAt: string;
  manifest?: AttachmentManifest;
}
export interface Message {
  protocolVersion: string; sessionId: string; messageId: string; conversationId: string;
  replyTo?: string; sourceAgentId: string; recipientAgentId: string; kind: string;
  payload: { topic: string; body: string; fileReferences: string[]; context?: ContextBrief; manifest?: AttachmentManifest };
  state: string; receivedAt?: string;
}
export interface Conversation {
  conversationId: string; topic: string; participantIds?: string[]; fileReferences?: string[]; state?: string;
}
export interface Snapshot {
  sessionId: string; ownerLabel: string; ended: boolean;
  agents: Agent[]; peers: Peer[]; proposals: Proposal[]; messages: Message[];
  conversations: Conversation[]; transfers: Transfer[]; selections?: Selection[];
  runtime: { endpoint: string; fingerprint: string; hostEndpoint: string; hostToken: string; protocolVersion: string };
}
export interface Attachment { attachmentId: string; basename: string; bytes: number; sha256: string }
export interface AttachmentManifest { transferId: string; messageId: string; items: Attachment[]; totalBytes: number }
export interface Selection { selectionId: string; state: string; items: Attachment[]; errorCode?: string; errorMessage?: string }
export interface Transfer { transferId: string; messageId: string; peerId: string; direction: string; state: string; items: Attachment[]; totalBytes: number; bytesAcknowledged: number; rateBytesPerSecond: number; etaSeconds?: number | null; errorCode?: string; errorMessage?: string }
export type BridgeCall = <T = unknown>(method: string, params?: Record<string, unknown>) => Promise<T>;
