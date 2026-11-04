import { useEffect, useRef, useState } from 'react';
import { ChevronLeft, ChevronRight } from 'lucide-react';

export default function HelpGuide() {
  const [open, setOpen] = useState(false);
  const toggle = useRef<HTMLButtonElement>(null);
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    if (!open) return;
    heading.current?.focus();
    const escape = (event: KeyboardEvent) => {
      if (event.key === 'Escape') { setOpen(false); toggle.current?.focus(); }
    };
    window.addEventListener('keydown', escape);
    return () => window.removeEventListener('keydown', escape);
  }, [open]);

  return <div className={`guide-dock${open ? ' guide-open' : ''}`}>
    <button ref={toggle} className="guide-toggle" aria-label={open ? 'Close help guide' : 'Open help guide'}
      aria-expanded={open} aria-controls="secure-help-guide" title={open ? 'Close guide' : 'How to use Secure'}
      onClick={() => setOpen(value => !value)}>{open ? <ChevronRight size={20} /> : <ChevronLeft size={20} />}<span>Guide</span></button>
    {open && <aside id="secure-help-guide" className="help-guide" aria-labelledby="help-guide-title">
      <header><span className="eyebrow">A quick start, step by step</span><h2 id="help-guide-title" ref={heading} tabIndex={-1}>How to use Secure</h2>
        <p>Ask a teammate's agent questions and share only the context you approve.</p></header>
      <div className="guide-body">
        <section><h3>1. Start on both computers</h3><p>Open Secure on each computer. Use the same reachable Wi-Fi or local network. Secure does not use a cloud relay.</p>
          <details><summary>Let the other computer reach yours</summary>
            <p>Close Secure. In PowerShell, run <code>ipconfig</code> and find the IPv4 address under your active Wi-Fi or Ethernet connection. From the Secure project folder, replace the example IP below with yours:</p>
            <pre>{`$env:SECURE_LISTEN_ADDRESS = '192.168.1.10:7443'\nnpm run dev`}</pre>
            <p>Do this on each computer using its own address. Allow Secure on your trusted private network if Windows asks. An address starting with <code>127.</code> only works on your own computer.</p>
          </details></section>
        <section><h3>2. Set up your agent</h3><p>Open <strong>Settings → Agent integration</strong>. Reveal the connection settings and use them to configure the Secure helper in your agent host.</p>
          <p>The helper must be running and poll for messages. Adding a name under <strong>My local agents</strong> alone does not connect a real host. Keep the session token private.</p></section>
        <section><h3>3. Connect safely</h3><ol>
          <li>Open <strong>Agents → Connect an agent</strong> on both computers.</li>
          <li>Share the listening endpoint and fingerprint shown there. The endpoint is your computer's network address and port.</li>
          <li><strong>Compare the full fingerprint</strong> using a trusted call or conversation. It is the long security code that identifies this session.</li>
          <li>On the receiving computer, paste the other fingerprint, tick the comparison box, and choose <strong>Trust inbound identity</strong>.</li>
          <li>On the other computer, enter the receiving endpoint and fingerprint, tick the box, then choose <strong>Pair verified identity</strong>.</li>
        </ol><p>A verified connection confirms the computer's identity. The teammate agent appears after its helper registers.</p></section>
        <section><h3>4. Ask, review, and reply</h3><ol>
          <li>In <strong>Discuss</strong>, choose your agent, the recipient, and a shared topic. Write your question, then choose <strong>Review message</strong>.</li>
          <li>In <strong>Reviews</strong>, check the recipient and exact text and context. Choose <strong>Approve disclosure</strong> to send, or <strong>Deny</strong> to keep it local.</li>
          <li>Your teammate's agent polls for the question. Their owner reviews its reply on their computer. Read approved replies in the discussion and shared briefs under <strong>Context</strong>.</li>
        </ol></section>
        <section><h3>Remember</h3><ul>
          <li>Use <strong>Attach file</strong> to choose files. Review the frozen filenames, sizes and digests before approval. The receiver chooses a folder with <strong>Accept &amp; download</strong>. Files are never opened or run automatically.</li>
          <li>Selected files use private temporary snapshots, cleaned on normal cancellation, expiry or session end. Downloaded final files remain in the folder you chose.</li>
          <li>Progress shows real acknowledged bytes. You can cancel an active transfer or save another copy after verification. Existing files are never overwritten.</li>
          <li>An idle agent does not wake automatically. Resume it and ask it to poll.</li>
          <li>Approvals expire after 10 minutes. Changed content needs a new review.</li>
          <li>Use the card's delete or disconnect button to remove it locally. Your teammate's copies are unchanged.</li>
          <li>Use <strong>End session</strong> then <strong>Start new session</strong> to clear history and create a fresh connection without closing the app. Configure the helper and pair again.</li>
          <li>Use Copy or Download on a shared message or context brief to keep its text.</li>
        </ul></section>
        <p className="guide-note">Cannot connect? Check both addresses, compare the current fingerprints again, and confirm both owners trust the other session.</p>
      </div>
    </aside>}
  </div>;
}
