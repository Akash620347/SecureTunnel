import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import App from './App';
import type { BridgeCall, Snapshot } from './types';

const session = (): Snapshot => ({ sessionId: 'old-session', ownerLabel: 'Owner', ended: false,
  agents: [{agentId:'local',hostKind:'Codex',ownerLabel:'Owner',availability:'polling',capabilities:[]}],
  peers:[],proposals:[],messages:[{protocolVersion:'secure-lan/1',sessionId:'old-session',messageId:'message-1',conversationId:'c',sourceAgentId:'local',recipientAgentId:'remote',kind:'question',payload:{topic:'Decision',body:'Exact shared content.\nSecond line.',fileReferences:[],context:{explanation:'Selected explanation'}},state:'sent'}],
  conversations:[{conversationId:'c',topic:'Decision'}],transfers:[],runtime:{endpoint:'127.0.0.1:1',fingerprint:'a'.repeat(64),hostEndpoint:'127.0.0.1:2',hostToken:'test-token',protocolVersion:'secure-lan/1'}});

describe('owner lifecycle controls',()=>{
  it('preserves a draft while adding/removing files and reviews the exact selected manifest',async()=>{
    const user=userEvent.setup();const state=session();state.messages=[];state.conversations=[];
    state.agents.push({agentId:'remote',hostKind:'Claude',ownerLabel:'Peer',availability:'polling',peerId:'peer',capabilities:[]});
    const item={attachmentId:'file-1',basename:'notes.txt',bytes:100,sha256:'d'.repeat(64)};
    const client:BridgeCall=async<T,>(method:string,params:Record<string,unknown>={})=>{
      if(method==='snapshot')return structuredClone(state) as T;
      if(method==='select_attachments'){state.selections=[{selectionId:'selection',state:'ready',items:[item]}];return state.selections[0] as T;}
      if(method==='remove_attachment'){state.selections![0].items=[];return {state:'deleted'} as T;}
      if(method==='propose_question'){
        expect(params.attachmentIds).toEqual(['file-1']);expect(params.paths).toBeUndefined();
        state.proposals=[{proposalId:'review',requester:'local',recipientAgentId:'remote',conversationId:'c',topic:String(params.topic),body:String(params.body),kind:'question',fileReferences:[],digest:'e'.repeat(64),state:'awaiting_owner',expiresAt:'2099-01-01T00:00:00Z',manifest:{transferId:'transfer',messageId:'message',items:[item],totalBytes:100}}];
        return state.proposals[0] as T;
      }
      throw new Error('Unexpected operation');
    };
    render(<App client={client}/>);await screen.findByText('Live memory session');
    await user.type(screen.getByRole('textbox',{name:'Shared topic'}),'Review files');
    await user.type(screen.getByRole('textbox',{name:'Message'}),'Keep my draft.');
    await user.click(screen.getByRole('button',{name:'Attach file'}));await screen.findByText('notes.txt');
    await user.click(screen.getByRole('button',{name:'Remove attachment notes.txt'}));
    expect(screen.getByRole('textbox',{name:'Message'})).toHaveValue('Keep my draft.');
    await user.click(screen.getByRole('button',{name:'Attach file'}));await screen.findByText('notes.txt');
    await user.click(screen.getByRole('button',{name:'Review message'}));
    const manifest=await screen.findByRole('region',{name:'Exact file manifest'});
    expect(manifest).toHaveTextContent('notes.txt');expect(manifest).toHaveTextContent('100 bytes');expect(manifest).toHaveTextContent('d'.repeat(64));
  });
  it('deletes a local agent only after confirmation and refreshes the actual result',async()=>{
    const user=userEvent.setup();const state=session();
    const client:BridgeCall=async<T,>(method: string,params: Record<string, unknown>={})=>{
      if(method==='snapshot')return structuredClone(state) as T;
      if(method==='delete_agent'&&params.agentId==='local'){state.agents=[];state.messages=[];state.conversations=[];return {state:'deleted'} as T;}
      throw new Error('Unexpected operation');
    };
    render(<App client={client}/>);
    await user.click(screen.getByRole('button',{name:'Agents'}));await user.click(screen.getByRole('button',{name:'My local agents'}));
    const card=await screen.findByRole('region',{name:'Local agent Codex · Owner'});
    await user.click(within(card).getByRole('button',{name:'Delete agent'}));
    expect(state.agents).toHaveLength(1);
    await user.click(within(screen.getByRole('alertdialog')).getByRole('button',{name:'Delete agent'}));
    expect(await screen.findByText('Agent deleted from this session.')).toBeVisible();
    expect(screen.queryByRole('region',{name:'Local agent Codex · Owner'})).not.toBeInTheDocument();
  });

  it('starts a fresh session from an ended session without reloading the page',async()=>{
    const user=userEvent.setup();let state=session();state.ended=true;state.agents=[];state.messages=[];state.conversations=[];
    const client:BridgeCall=async<T,>(method: string)=>{
      if(method==='restart_session'){state={...session(),sessionId:'new-session',messages:[],conversations:[],agents:[]};return state as T;}
      return structuredClone(state) as T;
    };
    render(<App client={client}/>);
    await user.click(await screen.findByRole('button',{name:'Start new session'}));
    expect(await screen.findByText('Fresh session started. Set up your host helper and pair again.')).toBeVisible();
    expect(screen.getByText('Live memory session')).toBeVisible();
    expect(state.sessionId).toBe('new-session');
  });

  it('copies the exact shared message and exposes real export actions',async()=>{
    const user=userEvent.setup();const write=vi.spyOn(navigator.clipboard,'writeText').mockResolvedValue();
    const state=session();const client:BridgeCall=async<T,>()=>structuredClone(state) as T;
    render(<App client={client}/>);
    await user.click(await screen.findByRole('button',{name:'Copy message'}));
    expect(write).toHaveBeenCalledWith('Exact shared content.\nSecond line.');
    expect(screen.getByRole('button',{name:'Download message'})).toBeVisible();
    await user.click(screen.getByRole('button',{name:'Context'}));
    expect(screen.getByRole('button',{name:'Copy context'})).toBeVisible();
    expect(screen.getByRole('button',{name:'Download context'})).toBeVisible();
  });
});
