const path = require('node:path');
const { spawnSync } = require('node:child_process');
const root = path.join(__dirname, '..');
const checks = [
  [require('./go-path.cjs')(), ['test', './...'], root],
  [require('./go-path.cjs')(), ['vet', './...'], root],
  [process.execPath, [path.join(root, 'apps/desktop/node_modules/vitest/vitest.mjs'), 'run'], path.join(root, 'apps/desktop')],
  [process.execPath, [path.join(root, 'apps/desktop/node_modules/typescript/bin/tsc'), '-b'], path.join(root, 'apps/desktop')],
];
for (const [command, args, cwd] of checks) {
  const result = spawnSync(command, args, { cwd, stdio: 'inherit', windowsHide: true });
  if (result.error || result.status !== 0) process.exit(result.status || 1);
}
