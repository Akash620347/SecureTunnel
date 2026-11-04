import { Download, Trash2, X } from 'lucide-react';
import type { Transfer } from './types';

export const formatBytes = (bytes: number) => bytes >= 1024 ** 3 ? `${(bytes / 1024 ** 3).toFixed(2)} GiB` : bytes >= 1024 ** 2 ? `${(bytes / 1024 ** 2).toFixed(1)} MiB` : bytes >= 1024 ? `${(bytes / 1024).toFixed(1)} KiB` : `${bytes} bytes`;
const terminal = new Set(['complete','declined','cancelled','failed','session_ended']);

export default function TransferPanel({transfer,busy,onAction,onDelete}:{transfer:Transfer;busy:boolean;onAction:(method:string,params:Record<string,unknown>)=>void;onDelete:()=>void}){
  const incoming=transfer.direction==='incoming';
  const awaiting=incoming && ['offered','receiver_review'].includes(transfer.state);
  const complete=transfer.state==='complete';
  const percent=transfer.totalBytes ? Math.min(100, Math.max(0, transfer.bytesAcknowledged / transfer.totalBytes * 100)) : complete ? 100 : 0;
  return <section className="card transfer-card" aria-label={`File transfer ${transfer.items.map(item=>item.basename).join(', ')}`}>
    <div className="row"><div><div className="eyebrow">{incoming?'Incoming files':transfer.direction==='local'?'Local saved copy':'Outgoing files'}</div><h2>{awaiting?'Files awaiting your acceptance':complete?(incoming?'Verified and downloaded':transfer.direction==='local'?'Verified copy saved':'Verified by receiver'):transfer.state.replaceAll('_',' ')}</h2></div><span className="badge">{transfer.state}</span></div>
    <ul className="transfer-files">{transfer.items.map(item=><li key={item.attachmentId}><div><strong>{item.basename}</strong><span className="muted small block">{formatBytes(item.bytes)} · {item.bytes.toLocaleString()} bytes</span><code className="small block">SHA-256 {item.sha256}</code></div>{incoming&&complete&&<button disabled={busy} onClick={()=>onAction('save_received_file',{transferId:transfer.transferId,attachmentId:item.attachmentId,basename:item.basename})}><Download size={14}/>Save a copy</button>}</li>)}</ul>
    {!awaiting&&<><progress aria-label="Acknowledged file bytes" max="100" value={percent}/><p className="small muted">{formatBytes(transfer.bytesAcknowledged)} / {formatBytes(transfer.totalBytes)} · {percent.toFixed(0)}%{!terminal.has(transfer.state)&&<> · {Number.isFinite(transfer.rateBytesPerSecond)&&transfer.rateBytesPerSecond>0?`${formatBytes(transfer.rateBytesPerSecond)}/s`:'Calculating rate…'}{Number.isFinite(transfer.etaSeconds)&&Number(transfer.etaSeconds)>0?` · ${Math.ceil(Number(transfer.etaSeconds))} seconds remaining`:''}</>}</p></>}
    {awaiting&&<p className="muted small">Choose a local folder to accept and download this exact manifest. Files are never opened, run or overwritten automatically.</p>}
    {transfer.errorCode&&<p className="transfer-error">{transfer.errorCode} · {transfer.errorMessage || 'The transfer could not finish.'}</p>}
    <div className="actions">{awaiting?<><button className="primary" disabled={busy} onClick={()=>onAction('accept_transfer',{transferId:transfer.transferId})}><Download size={15}/>Accept &amp; download</button><button disabled={busy} onClick={()=>onAction('decline_transfer',{transferId:transfer.transferId})}>Decline</button></>:!terminal.has(transfer.state)&&<button disabled={busy} onClick={()=>onAction('cancel_transfer',{transferId:transfer.transferId})}><X size={15}/>Cancel transfer</button>}<button disabled={busy} onClick={onDelete}><Trash2 size={15}/>Delete transfer record</button></div>
    {complete&&<p className="muted small">{incoming||transfer.direction==='local'?'Saved to the folder you chose after length and SHA-256 verification. Deleting this record does not delete saved files.':'The receiver verified the complete length and SHA-256 digest. Your original files are unchanged.'}</p>}
  </section>;
}
