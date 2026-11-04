const fs = require('node:fs');
const path = require('node:path');
const { spawnSync } = require('node:child_process');
const root = path.join(__dirname, '..');
const go = require('./go-path.cjs')();
function run(args) {
  const result = spawnSync(go, args, { cwd: root, stdio: 'inherit', windowsHide: true });
  if (result.error || result.status !== 0) process.exit(result.status || 1);
}
const bin = path.join(root, 'bin');
fs.mkdirSync(bin, { recursive: true });
const extension = process.platform === 'win32' ? '.exe' : '';
for (const name of ['secure-bridge', 'secure-mcp']) {
  run(['build', '-trimpath', '-o', path.join(bin, name + extension), './cmd/' + name]);
}
const rust = spawnSync('rustc', ['-vV'], { encoding: 'utf8', windowsHide: true });
const triple = rust.stdout?.match(/^host: (.+)$/m)?.[1];
if (triple) {
  const sidecars = path.join(root, 'apps', 'desktop', 'src-tauri', 'binaries');
  fs.mkdirSync(sidecars, { recursive: true });
  fs.copyFileSync(path.join(bin, 'secure-bridge' + extension), path.join(sidecars, `secure-bridge-${triple}${extension}`));
}
console.log('Built Secure bridge and MCP helper in bin/.');
