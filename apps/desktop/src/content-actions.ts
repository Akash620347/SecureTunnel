export async function copyContent(text: string): Promise<void> {
  if (!navigator.clipboard?.writeText) throw new Error('Copy is unavailable in this window. Download the content instead.');
  await navigator.clipboard.writeText(text);
}

export function downloadContent(text: string, filename: string, type: string): void {
  const url = URL.createObjectURL(new Blob([text], { type }));
  const link = document.createElement('a');
  link.href = url; link.download = filename.replace(/[^a-zA-Z0-9._-]/g, '_');
  document.body.appendChild(link);
  try { link.click(); } finally { link.remove(); window.setTimeout(() => URL.revokeObjectURL(url), 1000); }
}
