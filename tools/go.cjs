const { spawnSync } = require('node:child_process');
const path = require('node:path');
const result = spawnSync(require('./go-path.cjs')(), process.argv.slice(2), {
  cwd: path.join(__dirname, '..'), stdio: 'inherit', windowsHide: true,
});
if (result.error) console.error('Go could not start. Install Go 1.25+ or set SECURE_GO.');
process.exit(result.status ?? 1);
