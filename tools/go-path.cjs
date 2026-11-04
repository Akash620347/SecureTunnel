const fs = require('node:fs');
const path = require('node:path');
module.exports = function goPath() {
  const local = path.join(__dirname, '..', '.tools', 'go', 'bin', process.platform === 'win32' ? 'go.exe' : 'go');
  return process.env.SECURE_GO || (fs.existsSync(local) ? local : 'go');
};
