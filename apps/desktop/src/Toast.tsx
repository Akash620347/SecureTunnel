import { useEffect, useRef, useState } from 'react';
import { Check, CircleHelp, Info, X } from 'lucide-react';

export type ToastKind = 'error' | 'success' | 'info';

export default function Toast({ message, kind, onDismiss }: { message: string; kind: ToastKind; onDismiss: () => void }) {
  const [hovered, setHovered] = useState(false);
  const [focused, setFocused] = useState(false);
  const remaining = useRef(4000);
  const paused = hovered || focused;

  useEffect(() => {
    if (paused) return;
    const started = Date.now();
    const timer = window.setTimeout(onDismiss, remaining.current);
    return () => {
      window.clearTimeout(timer);
      remaining.current = Math.max(0, remaining.current - (Date.now() - started));
    };
  }, [paused, onDismiss]);

  const Icon = kind === 'error' ? CircleHelp : kind === 'success' ? Check : Info;
  return <div className={`toast toast-${kind}`} role={kind === 'error' ? 'alert' : 'status'}
    onMouseEnter={() => setHovered(true)} onMouseLeave={() => setHovered(false)}
    onFocusCapture={() => setFocused(true)} onBlurCapture={event => {
      if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setFocused(false);
    }}>
    <Icon size={19} aria-hidden="true" /><div className="toast-message">{message}</div>
    <button className="icon-button" aria-label="Dismiss notification" onClick={onDismiss}><X size={17} /></button>
  </div>;
}
