const path = require('node:path');
const { spawnSync } = require('node:child_process');
const root = path.join(__dirname, '..');
const build = spawnSync(process.execPath, [path.join(__dirname, 'build-bridge.cjs')], { cwd: root, stdio: 'inherit', windowsHide: true });
if (build.status !== 0) process.exit(build.status || 1);
const cli = path.join(root, 'apps', 'desktop', 'node_modules', '@tauri-apps', 'cli', 'tauri.js');
const result = spawnSync(process.execPath, [cli, ...process.argv.slice(2)], { cwd: path.join(root, 'apps', 'desktop'), stdio: 'inherit', windowsHide: true });
process.exit(result.status ?? 1);
