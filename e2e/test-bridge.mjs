// Parity test: the checks the Node bridge passed, against the Go binary (BRIDGE_BIN), with a mock Slack
// (connections.open + Socket Mode) and a mock n8n.
import http from 'node:http';
import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { WebSocketServer } from 'ws';

const dir = new URL('.', import.meta.url).pathname;

const got = [];
const acks = [];
let socket;
const api = http.createServer((req, res) => {
  let data = '';
  req.on('data', (c) => { data += c; });
  req.on('end', () => {
    if (req.url === '/open') {
      assert.equal(req.headers.authorization, 'Bearer xapp-test');
      return res.end(JSON.stringify({ ok: true, url: 'ws://127.0.0.1:15702/' }));
    }
    got.push({ secret: req.headers['x-guest-secret'], body: JSON.parse(data) });
    res.end('{}');
  });
});
await new Promise((r) => api.listen(15701, '127.0.0.1', r));
const wss = new WebSocketServer({ host: '127.0.0.1', port: 15702 });
wss.on('connection', (ws) => {
  socket = ws;
  ws.on('message', (m) => acks.push(JSON.parse(m).envelope_id));
  ws.send(JSON.stringify({ type: 'hello' }));
});
const child = spawn(process.env.BRIDGE_BIN || `${dir}bin/slack-bridge`, [], {
  env: { SLACK_OPEN_URL: 'http://127.0.0.1:15701/open', SLACK_APP_TOKEN: 'xapp-test', SLACK_TEAM_ID: 'T1', SLACK_CHANNEL_ID: 'C1',
    SLACK_ALLOWED_USERS: 'U1:Sam, U2 ,U3:<@U9> *x*', N8N_URL: 'http://127.0.0.1:15701/hook', SHARED_SECRET: 'b1' },
  stdio: ['ignore', 'pipe', 'pipe'],
});
let out = '';
child.stdout.on('data', (c) => { out += c; });
child.stderr.on('data', (c) => { out += c; });
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
let n = 0;
const click = (user, action_id, over = {}) => socket.send(JSON.stringify({ envelope_id: `e${++n}`, type: 'interactive',
  payload: { type: 'block_actions', team: { id: 'T1' }, channel: { id: 'C1' }, user, message: { ts: '5.5' },
    actions: [{ action_id, value: 'req1' }], ...over } }));
try {
  await sleep(500);
  assert(socket, 'bridge connected');
  click({ id: 'U1', name: 'k.handle' }, 'guest_12h');
  click({ id: 'U2', username: 'jan.peeters_x', name: 'jan.peeters_x' }, 'guest_revoke');
  click({ id: 'U3', name: 'x' }, 'guest_deny');
  click({ id: 'U4', name: 'stranger' }, 'guest_12h');
  click({ id: 'U1', name: 'k' }, 'guest_12h', { channel: { id: 'C2' } });
  click({ id: 'U1', name: 'k' }, 'something_else');
  await sleep(500);
  assert.deepEqual(acks, ['e1', 'e2', 'e3', 'e4', 'e5', 'e6']);
  // the Go bridge forwards clicks side by side, so the order in which n8n sees three clicks sent within a
  // millisecond is not fixed
  got.sort((a, b) => a.body.userId.localeCompare(b.body.userId));
  assert.deepEqual(got, [
    { secret: 'b1', body: { choice: '12h', requestId: 'req1', userId: 'U1', userName: 'Sam', messageTs: '5.5' } },
    { secret: 'b1', body: { choice: 'revoke', requestId: 'req1', userId: 'U2', userName: 'jan peeters x', messageTs: '5.5' } },
    { secret: 'b1', body: { choice: 'deny', requestId: 'req1', userId: 'U3', userName: '@U9 x', messageTs: '5.5' } },
  ]);
  assert.equal((out.match(/refused click/g) || []).length, 2);
  assert(!out.includes('xapp-test') && !out.includes('b1'), 'no secrets in the log');
  console.log('ok bridge: ack, mapped name, handle fallback, cleaned name, revoke choice, strangers and other channels refused');
} finally {
  child.kill('SIGTERM');
  wss.close();
  api.close();
}
