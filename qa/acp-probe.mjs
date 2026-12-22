import { spawn } from 'node:child_process';

const [, , cmd, ...args] = process.argv;
if (!cmd) { console.error('usage: node acp-probe.mjs <command> [args...]'); process.exit(2); }
const child = spawn(cmd, args, { stdio: ['pipe', 'pipe', 'pipe'], shell: process.platform === 'win32' });
let buf = '';
let done = false;
const timer = setTimeout(() => { if (!done) { console.log('TIMEOUT'); child.kill(); } }, 25000);
child.stderr.on('data', d => process.stderr.write('[stderr] ' + d));
child.stdout.on('data', d => {
  buf += d.toString();
  let i;
  while ((i = buf.indexOf('\n')) >= 0) {
    const line = buf.slice(0, i).trim(); buf = buf.slice(i + 1);
    if (!line) continue;
    console.log('[out] ' + line);
    try {
      const msg = JSON.parse(line);
      if (msg.id === 1) {
        child.stdin.write(JSON.stringify({ jsonrpc: '2.0', method: 'notifications/initialized', params: {} }) + '\n');
        console.log('INIT_OK protocolVersion=' + (msg.result?.protocolVersion ?? '?'));
        done = true; clearTimeout(timer); child.kill(); process.exit(0);
      }
    } catch {}
  }
});
child.on('error', e => { console.log('SPAWN_ERROR ' + e.message); clearTimeout(timer); process.exit(1); });
child.on('exit', (code, sig) => { if (!done) { console.log('EXIT code=' + code + ' sig=' + sig); clearTimeout(timer); process.exit(0); } });
child.stdin.write(JSON.stringify({ jsonrpc: '2.0', id: 1, method: 'initialize', params: { protocolVersion: 1, clientInfo: { name: 'agenthub-probe', version: '1.0' }, capabilities: {} } }) + '\n');
