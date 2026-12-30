// Parity test: the checks the Node portal passed, against the Go binary (PORTAL_BIN), plus the hardening.
// A mock n8n answers the webhooks; the page itself is driven in jsdom.
import fs from 'node:fs';
import http from 'node:http';
import https from 'node:https';
import net from 'node:net';
import tls from 'node:tls';
import assert from 'node:assert/strict';
import { spawn, execFileSync } from 'node:child_process';
import { JSDOM, VirtualConsole } from 'jsdom';

const dir = new URL('.', import.meta.url).pathname;
fs.mkdirSync(`${dir}tls`, { recursive: true });
if (!fs.existsSync(`${dir}tls/tls.crt`)) {
  execFileSync('openssl', ['req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-days', '1', '-subj', '/CN=localhost',
    '-keyout', `${dir}tls/tls.key`, '-out', `${dir}tls/tls.crt`], { stdio: 'ignore' });
}
const HOST = 'portal.example.test';

// ---- mock n8n
const seen = [];
let answer = () => ({ state: 'unknown' });
const n8n = http.createServer((req, res) => {
  let data = '';
  req.on('data', (c) => { data += c; });
  req.on('end', () => {
    const body = JSON.parse(data);
    seen.push({ path: req.url, secret: req.headers['x-guest-secret'], body });
    const out = answer(req.url, body);
    if (out === null) { res.writeHead(500); return res.end(); }
    res.writeHead(200, { 'content-type': 'application/json' });
    res.end(JSON.stringify(out));
  });
});
await new Promise((r) => n8n.listen(15678, '127.0.0.1', r));

const child = spawn(process.env.PORTAL_BIN || `${dir}bin/guest-portal`, [], {
  env: { PORTAL_HOST: HOST, N8N_URL: 'http://127.0.0.1:15678/webhook', SHARED_SECRET: 's3',
    HTTP_PORT: '18080', HTTPS_PORT: '18443', LISTEN_ADDR: '127.0.0.1', TLS_DIR: `${dir}tls` },
  stdio: ['ignore', 'inherit', 'pipe'],
});
let stderr = '';
child.stderr.on('data', (c) => { stderr += c; });
await new Promise((r) => setTimeout(r, 600));

const agent = new https.Agent({ rejectUnauthorized: false });
function get(path, opts = {}) {
  return new Promise((resolve, reject) => {
    const req = https.request({ host: '127.0.0.1', port: 18443, path, method: opts.method || 'GET', agent,
      headers: { host: HOST, ...opts.headers } }, (res) => {
      let data = '';
      res.on('data', (c) => { data += c; });
      res.on('end', () => resolve({ code: res.statusCode, headers: res.headers, text: data,
        json: () => JSON.parse(data) }));
    });
    req.on('error', reject);
    req.end(opts.body);
  });
}
const post = (name) => get('/request', { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ name }) });
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
let step = 0;
const ok = (what) => console.log(`ok ${++step} ${what}`);

try {
  // :80 only redirects, whatever the path (UniFi's sign-in redirect or a stray connectivity probe)
  for (const path of ['/guest/s/default/?id=aa:bb&url=http://x', '/generate_204', '/hotspot-detect.html']) {
    const res = await new Promise((resolve) => http.get({ host: '127.0.0.1', port: 18080, path }, resolve));
    assert.equal(res.statusCode, 302);
    assert.equal(res.headers.location, 'https://portal.example.test/');
    res.resume();
  }
  ok(':80 redirects everything to the https page');

  let page = await get('/guest/s/default/?id=aa');
  assert.equal(page.code, 200);
  const csp = page.headers['content-security-policy'];
  const nonce = csp.match(/script-src 'nonce-([^']+)'/)[1];
  assert(csp.startsWith("default-src 'none'") && csp.includes("connect-src 'self'"));
  assert.equal(page.headers['cache-control'], 'no-store');
  assert(page.text.includes(`<script nonce="${nonce}">`) && page.text.includes(`<style nonce="${nonce}">`));
  assert(!/https?:\/\//.test(page.text), 'no external references in the page');
  assert(!/ style=| on[a-z]+=/.test(page.text), 'no inline handlers or style attributes (CSP)');
  ok('page: CSP with nonce, no-store, nothing external, nothing inline');

  // hello is passed once, then spaced out; n8n answers are filtered
  answer = (path, body) => ({ state: 'unknown', name: 'Piet<b>*', auto: true, extra: 'x', by: { a: 1 }, left: 'NaN' });
  let r = (await get('/status?hello=1')).json();
  assert.deepEqual(r, { state: 'unknown', left: 0, retry: 0, by: '', until: '', name: 'Pietb', auto: true });
  assert.deepEqual(seen.at(-1), { path: '/webhook/guest-status', secret: 's3', body: { ip: '127.0.0.1', hello: true } });
  await sleep(2100);
  await get('/status?hello=1');
  assert.deepEqual(seen.at(-1).body, { ip: '127.0.0.1' });
  answer = () => ({ state: 'hacked', left: 1e12, until: 'x'.repeat(99) });
  await sleep(2100);
  r = (await get('/status')).json();
  assert.deepEqual({ state: r.state, left: r.left, len: r.until.length }, { state: 'unknown', left: 86400, len: 20 });
  ok('status: hello spaced out, fields from n8n bounded and cleaned');

  // status is cached for 2 s per ip
  let n = seen.length;
  await Promise.all([get('/status'), get('/status'), get('/status')]);
  assert.equal(seen.length, n);
  ok('status cache');

  // request: validation, then pending; a second POST does not reach n8n
  assert.equal((await get('/request', { method: 'POST', body: '{}' })).code, 415);
  assert.equal((await post('<>')).code, 400);
  answer = (path) => (path.endsWith('guest-request') ? { state: 'pending' } : { state: 'pending', left: 880, retry: 580 });
  n = seen.length;
  r = (await post(' An*na ')).json();
  assert.equal(r.state, 'pending');
  assert.deepEqual(seen.at(-1).body, { ip: '127.0.0.1', name: 'Anna' });
  r = (await post('Anna')).json();
  assert.equal(seen.length, n + 1);
  await sleep(2100);
  r = (await get('/status')).json();
  assert.deepEqual({ state: r.state, left: r.left }, { state: 'pending', left: 880 });
  ok('request: validation, cleaned name, no duplicate, time left reported');

  // n8n down: the guest gets an error state with 502, the portal keeps running
  answer = () => null;
  await sleep(2100);
  r = await get('/status');
  assert.equal(r.code, 502);
  assert.deepEqual(r.json(), { state: 'error' });
  assert.equal((await get('/nope', { method: 'DELETE' })).code, 404);
  ok('n8n failure -> 502 error state');

  // ---- hardening that the Node version did not have
  for (const h of ['strict-transport-security', 'x-frame-options', 'referrer-policy', 'x-content-type-options']) {
    assert(page.headers[h], `${h} on the page`);
    assert(r.headers[h], `${h} on the API`);
  }
  assert(!page.headers['strict-transport-security'].includes('includeSubDomains'), 'HSTS must not reach the other names under the wildcard');
  for (const host of ['127.0.0.1:18443', 'evil.example']) {
    assert.equal((await get('/', { headers: { host } })).code, 421);
    assert.equal((await get('/status', { headers: { host } })).code, 421);
  }
  n = seen.length;
  const json = { 'content-type': 'application/json' };
  for (const extra of [{ origin: 'https://evil.example' }, { origin: `http://${HOST}` }, { 'sec-fetch-site': 'cross-site' }]) {
    assert.equal((await get('/request', { method: 'POST', headers: { ...json, ...extra }, body: '{"name":"Eve"}' })).code, 403);
  }
  assert.equal((await get('/request', { method: 'POST', headers: json, body: JSON.stringify({ name: 'x'.repeat(1001) }) })).code, 413);
  assert.equal((await get('/request', { method: 'POST', headers: json, body: '{' })).code, 400);
  assert.equal(seen.length, n, 'none of the refused requests reached n8n');
  ok('hardening: security headers, Host check (421), Origin check (403), body limit (413), bad JSON (400)');

  const hello = (opts) => new Promise((resolve) => {
    const s = tls.connect({ host: '127.0.0.1', port: 18443, rejectUnauthorized: false, ...opts });
    s.on('secureConnect', () => { resolve(s.getProtocol()); s.destroy(); });
    s.on('error', () => resolve('refused'));
  });
  assert.equal(await hello({ minVersion: 'TLSv1', maxVersion: 'TLSv1.1', ciphers: 'DEFAULT@SECLEVEL=0' }), 'refused');
  assert.equal(await hello({ maxVersion: 'TLSv1.2' }), 'TLSv1.2');
  assert.equal(await hello({}), 'TLSv1.3');
  assert.equal(await hello({ maxVersion: 'TLSv1.2', ciphers: 'ECDHE-RSA-AES128-SHA:AES128-GCM-SHA256' }), 'refused');
  ok('TLS: 1.0/1.1 and non-AEAD suites refused, 1.2 and 1.3 accepted');

  // one address gets 8 connections over both ports; the 9th is closed before a byte is answered
  await sleep(200);
  const socks = [];
  for (let i = 0; i < 8; i++) socks.push(await new Promise((resolve) => { const s = net.connect(i % 2 ? 18080 : 18443, '127.0.0.1', () => resolve(s)); }));
  const ninth = await new Promise((resolve) => {
    const s = net.connect(18080, '127.0.0.1');
    let data = '';
    s.on('connect', () => s.write('GET / HTTP/1.1\r\nHost: x\r\n\r\n'));
    s.on('data', (c) => { data += c; });
    s.on('error', () => resolve('closed'));
    s.on('close', () => resolve(data ? 'answered' : 'closed'));
  });
  assert.equal(ninth, 'closed');
  socks[1].write('GET / HTTP/1.1\r\nHost: x\r\n\r\n');
  assert.match(await new Promise((resolve) => socks[1].once('data', (c) => resolve(String(c)))), /^HTTP\/1\.1 302 /);
  for (const s of socks) s.destroy();
  await sleep(200);
  assert.equal((await get('/status')).code, 502); // slots are free again (n8n is still down in this part of the test)
  ok('connection limit per address');

  // ---- the page itself, in jsdom with timers 20x faster and a scripted fetch
  const html = (await get('/')).text;
  function open(script, url = '/') {
    const log = { fetched: [], navigated: 0, errors: [] };
    const vc = new VirtualConsole();
    vc.on('jsdomError', (e) => { if (/navigation/i.test(e.message)) log.navigated++; else log.errors.push(e.message); });
    const dom = new JSDOM(html, { url: `https://portal.example.test${url}`, runScripts: 'dangerously',
      pretendToBeVisual: true, virtualConsole: vc,
      beforeParse(w) {
        const st = w.setTimeout.bind(w), si = w.setInterval.bind(w);
        w.setTimeout = (f, ms) => st(f, ms / 20);
        w.setInterval = (f, ms) => si(f, ms / 20);
        w.fetch = async (u, o = {}) => {
          log.fetched.push(o.method === 'POST' ? `POST ${u} ${o.body}` : u);
          const out = script(u, o, log);
          if (out === null) throw new Error('offline');
          return { json: async () => out };
        };
      } });
    const d = dom.window.document;
    return { d, log, w: dom.window,
      shown: () => ['f', 'w', 'd', 'e'].filter((id) => !d.getElementById(id).hidden).join(''),
      vis: (id) => !d.getElementById(id).hidden,
      text: (id) => d.getElementById(id).textContent,
      done() { dom.window.close(); assert.deepEqual(log.errors, []); } };
  }

  // a) nothing asked yet
  let p = open(() => ({ state: 'unknown', name: '', auto: false }));
  await sleep(50);
  assert.equal(p.shown(), 'f');
  assert.equal(p.vis('hi'), false);
  assert.deepEqual(p.log.fetched, ['/status?hello=1']);
  p.done();
  ok('page: form on first load');

  // b) known device: prefilled, automatic request after the countdown, then the waiting view
  let st = { state: 'unknown', name: 'Piet', auto: true };
  p = open((u, o) => { if (o.method === 'POST') { st = { state: 'pending', left: 600, retry: 300 }; return { state: 'pending' }; } return st; });
  await sleep(50);
  assert.equal(p.d.getElementById('n').value, 'Piet');
  assert.equal(p.text('hi'), 'Welkom terug, Piet.');
  assert.equal(p.vis('au'), true);
  await sleep(100);
  assert.match(p.text('at'), /^Je aanvraag wordt over \d s vanzelf verstuurd\. $/);
  await sleep(350);
  assert(p.log.fetched.includes('POST /request {"name":"Piet"}'), p.log.fetched.join());
  assert.equal(p.shown(), 'w');
  assert.equal(p.text('wt'), 'Wachten op goedkeuring');
  await sleep(250);
  assert.match(p.text('wl'), /^Je aanvraag blijft nog 9:\d\d geldig\.$/);
  assert(p.d.getElementById('pb').value < 600 && p.d.getElementById('pb').value > 580);
  assert(p.log.fetched.filter((u) => u === '/status').length >= 1);
  p.done();
  ok('page: known device -> prefill, automatic request, waiting view with countdown and polling');

  // c) the automatic request can be stopped
  p = open(() => ({ state: 'unknown', name: 'Piet', auto: true }));
  await sleep(50);
  p.d.getElementById('ax').click();
  await sleep(450);
  assert.equal(p.vis('au'), false);
  assert.equal(p.log.fetched.length, 1);
  p.done();
  ok('page: "Niet versturen" stops the automatic request');

  // d) pending -> wifi drops -> approving -> approved -> one reload so the OS rechecks
  let seq = [{ state: 'pending', left: 800 }, null, null, { state: 'approving', by: 'Sam' }, null,
    { state: 'approved', by: 'Sam', until: '31/12 23:00' }];
  p = open(() => (seq.length > 1 ? seq.shift() : seq[0]));
  await sleep(50);
  assert.equal(p.shown(), 'w');
  await sleep(330); // two failed polls
  assert.equal(p.shown(), 'w');
  assert.match(p.text('s'), /Even geen verbinding/);
  await sleep(170);
  assert.equal(p.text('wt'), 'Goedgekeurd door Sam');
  assert.deepEqual([p.vis('wp'), p.vis('wa')], [false, true]);
  assert.equal(p.text('s'), '');
  await sleep(300);
  assert.equal(p.shown(), 'd');
  assert.equal(p.text('dt'), 'Goedgekeurd door Sam, geldig tot 31/12 23:00.');
  await sleep(200);
  assert.equal(p.log.navigated, 1);
  await sleep(300);
  assert.equal(p.log.navigated, 1);
  p.done();
  ok('page: failed polls keep waiting, "Goedgekeurd door", approved text, exactly one reload');

  // e) the reloaded page shows the result and does not reload again; approval without details
  p = open(() => ({ state: 'approved', by: '', until: '' }), '/?ok');
  await sleep(300);
  assert.equal(p.shown(), 'd');
  assert.equal(p.text('dt'), 'Dit toestel heeft al toegang.');
  assert.equal(p.log.navigated, 0);
  p.done();
  ok('page: after the reload no second reload');

  // f) denied: retry only after the wait
  p = open(() => ({ state: 'denied', retry: 4 }));
  await sleep(50);
  assert.equal(p.shown(), 'e');
  assert.equal(p.text('et'), 'De aanvraag is geweigerd.');
  assert.match(p.text('ec'), /^Opnieuw vragen kan over 0:0\d\.$/);
  assert.equal(p.d.getElementById('rb').disabled, true);
  await sleep(300);
  assert.equal(p.d.getElementById('rb').disabled, false);
  assert.equal(p.text('ec'), '');
  p.d.getElementById('rb').click();
  assert.equal(p.shown(), 'f');
  p.done();
  ok('page: denied with retry countdown, then the form again');

  // g) expired and revoked, h) errors, i) approving falling back to pending
  for (const [state, head] of [['expired', 'Geen antwoord'], ['revoked', 'Toegang ingetrokken'], ['busy', 'Even druk']]) {
    p = open(() => ({ state }));
    await sleep(50);
    assert.equal(p.shown(), 'e');
    assert.equal(p.text('eh'), head);
    assert.equal(p.d.getElementById('rb').disabled, false);
    p.done();
  }
  p = open(() => null);
  await sleep(50);
  assert.equal(p.shown(), 'f'); // status unreachable on first load: still let the guest ask
  p.d.getElementById('n').value = 'Els';
  p.d.getElementById('f').dispatchEvent(new p.w.Event('submit', { cancelable: true }));
  await sleep(50);
  assert.equal(p.shown(), 'e');
  assert.equal(p.text('et'), 'Er ging iets mis. Probeer het opnieuw.');
  p.done();
  seq = [{ state: 'approving', by: 'Sam' }, { state: 'pending', left: 500 }];
  p = open(() => (seq.length > 1 ? seq.shift() : seq[0]));
  await sleep(50);
  assert.equal(p.text('wt'), 'Goedgekeurd door Sam');
  await sleep(150);
  assert.equal(p.text('wt'), 'Wachten op goedkeuring');
  assert.deepEqual([p.vis('wp'), p.vis('wa')], [true, false]);
  p.done();
  // markup in a name is shown as text
  p = open(() => ({ state: 'approving', by: '<img src=x onerror=1>' }));
  await sleep(50);
  assert.equal(p.d.querySelectorAll('img[src="x"], img[onerror]').length, 0);
  p.done();
  ok('page: expired, revoked, busy, errors, approving -> pending, names rendered as text');
} finally {
  child.kill('SIGTERM');
  n8n.close();
}
if (stderr.trim()) console.log(`portal stderr (expected for the 502 test): ${stderr.trim().split('\n').slice(0, 3).join(' | ')}`);
