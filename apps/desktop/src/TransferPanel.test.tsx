import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import TransferPanel from './TransferPanel';
import type { Transfer } from './types';
const offer:Transfer={transferId:'t',messageId:'m',peerId:'p',direction:'incoming',state:'receiver_review',items:[{attachmentId:'a',basename:'notes.txt',bytes:100,sha256:'a'.repeat(64)}],totalBytes:100,bytesAcknowledged:0,rateBytesPerSecond:0};
describe('real attachment controls',()=>{
  it('requires owner acceptance and never supplies a destination path from the renderer',async()=>{
    const user=userEvent.setup();const action=vi.fn();render(<TransferPanel transfer={offer} busy={false} onAction={action} onDelete={()=>{}}/>);
    expect(screen.getByText('notes.txt')).toBeVisible();
    await user.click(screen.getByRole('button',{name:'Accept & download'}));
    expect(action).toHaveBeenCalledWith('accept_transfer',{transferId:'t'});
    expect(screen.queryByRole('button',{name:'Save a copy'})).not.toBeInTheDocument();
  });
  it('shows actual acknowledged progress and exposes cancellation',async()=>{
    const user=userEvent.setup();const action=vi.fn();render(<TransferPanel transfer={{...offer,state:'streaming',bytesAcknowledged:50,rateBytesPerSecond:10,etaSeconds:5}} busy={false} onAction={action} onDelete={()=>{}}/>);
    expect(screen.getByRole('progressbar')).toHaveAttribute('value','50');
    expect(screen.getByText(/5 seconds remaining/)).toBeVisible();
    await user.click(screen.getByRole('button',{name:'Cancel transfer'}));
    expect(action).toHaveBeenCalledWith('cancel_transfer',{transferId:'t'});
  });
  it('enables save only for verified incoming completion',()=>{
    render(<TransferPanel transfer={{...offer,state:'complete',bytesAcknowledged:100}} busy={false} onAction={()=>{}} onDelete={()=>{}}/>);
    expect(screen.getByRole('button',{name:'Save a copy'})).toBeVisible();
    expect(screen.getByText(/Verified and downloaded/)).toBeVisible();
  });
});
