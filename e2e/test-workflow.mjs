// Minimal n8n stand-in: runs the workflow JSON against PGlite with mocked UniFi and Slack.
import fs from 'node:fs';
import assert from 'node:assert/strict';
import { PGlite } from '@electric-sql/pglite';
import { DateTime } from 'luxon';

const wf = JSON.parse(fs.readFileSync(process.argv[2], 'utf8'));
const orig = process.argv[3] ? JSON.parse(fs.readFileSync(process.argv[3], 'utf8')) : null;
const nodes = Object.fromEntries(wf.nodes.map((n) => [n.name, n]));
const db = new PGlite();
const calls = []; // {node, url, body}
let mock = () => ({ ok: true });
let onWait = async () => {};

function expr(value, ctx) {
  if (typeof value !== 'string' || !value.startsWith('=')) return value;
  const src = value.slice(1);
  const run = (code) => new Function('$', '$json', 'DateTime', `return (${code});`)(ctx.$, ctx.$json, DateTime);
  const whole = src.match(/^\{\{([\s\S]*)\}\}$/);
  if (whole && !whole[1].includes('}}')) return run(whole[1]);
  return src.replace(/\{\{([\s\S]*?)\}\}/g, (_, code) => String(run(code)));
}

async function execute(trigger, body) {
  const done = {}; // name -> items of the last run
  let response;
  const $ = (name) => ({
    isExecuted: name in done,
    first: () => { assert(name in done, `$('${name}') referenced but not executed`); return done[name][0]; },
  });
  const queue = [[trigger, [{ json: { body } }]]];
  while (queue.length) {
    const [name, input] = queue.shift();
    const node = nodes[name];
    const p = node.parameters;
    const outputs = [[], []];
    const type = node.type.split('.').pop();
    const each = async (fn) => { for (const item of input) await fn(item, { $, $json: item.json }); };
    if (['webhook', 'scheduleTrigger', 'manualTrigger', 'wait'].includes(type)) {
      if (type === 'wait') { assert.equal(typeof p.amount, 'number'); await onWait(); }
      outputs[0] = input;
    } else if (type === 'set') {
      outputs[0] = [{ json: Object.fromEntries(p.assignments.assignments.map((a) => [a.name, a.value])) }];
    } else if (type === 'switch') {
      const i = expr(p.output, { $, $json: input[0].json });
      for (let k = 0; k <= i; k++) outputs[k] = k === i ? input : [];
    } else if (type === 'code') {
      const $input = { first: () => input[0], all: () => input };
      const out = await new Function('$', '$input', 'DateTime', `return (async () => {${p.jsCode}\n})();`)($, $input, DateTime);
      for (const o of out) assert(o && typeof o.json === 'object', `${name}: code must return {json}`);
      outputs[0] = out;
    } else if (type === 'if') {
      await each(async (item, ctx) => {
        const v = expr(p.conditions.conditions[0].leftValue, ctx);
        assert.equal(typeof v, 'boolean', `${name}: strict boolean expected, got ${v}`);
        outputs[v ? 0 : 1].push(item);
      });
    } else if (type === 'postgres') {
      await each(async (item, ctx) => {
        const params = p.options?.queryReplacement ? expr(p.options.queryReplacement, ctx) : null;
        if (params) {
          assert(Array.isArray(params), `${name}: replacement must be an array`);
          for (const v of params) assert(v !== undefined, `${name}: undefined query parameter`);
          const res = await db.query(p.query, params);
          outputs[0].push(...res.rows.map((json) => ({ json })));
        } else if (/^\s*(CREATE|ALTER)/i.test(p.query)) {
          await db.exec(p.query);
          outputs[0].push({ json: {} });
        } else {
          outputs[0].push(...(await db.query(p.query)).rows.map((json) => ({ json })));
        }
      });
    } else if (type === 'httpRequest') {
      await each(async (item, ctx) => {
        const url = expr(p.url, ctx);
        const sent = p.sendBody ? JSON.parse(expr(p.jsonBody, ctx)) : undefined;
        assert(!/undefined|\[object/.test(url), `${name}: bad url ${url}`);
        calls.push({ node: name, url, body: sent });
        try {
          outputs[0].push({ json: await mock(name, url, sent) });
        } catch (err) {
          if (node.onError === 'continueErrorOutput') outputs[1].push({ json: { error: err.message } });
          else if (node.onError === 'continueRegularOutput') outputs[0].push({ json: { error: err.message } });
          else throw err;
        }
      });
    } else if (type === 'respondToWebhook') {
      await each(async (item, ctx) => {
        assert.equal(response, undefined, 'second response in one execution');
        response = p.respondWith === 'noData' ? null : JSON.parse(expr(p.responseBody, ctx));
      });
      outputs[0] = input;
    } else throw new Error(`unknown node type ${type}`);
    done[name] = outputs.flat();
    (wf.connections[name]?.main || []).forEach((targets, i) => {
      if (outputs[i]?.length) for (const t of targets) queue.push([t.node, outputs[i]]);
    });
  }
  return { response, ran: Object.keys(done) };
}

// ------------------------------------------------------------------ fixtures
const GUEST = '10.9.9.';
nodes.Config.parameters.assignments.assignments.forEach((a) => {
  a.value = { unifi: 'https://unifi.test/api', siteId: 'site1', channel: 'C1', guestPrefix: GUEST }[a.name];
});
const clients = {}; // ip -> client
let tsCounter = 100;
let unifiFails = false;
let unifiRebooting = false; // answers every call with its web page
mock = (node, url, body) => {
  if (unifiRebooting && node.startsWith('UniFi')) return { data: '<!doctype html><title>UniFi OS</title>' };
  if (node === 'UniFi clients' || node === 'UniFi lookup') {
    const ip = decodeURIComponent(url).match(/ipAddress\.eq\('([^']*)'\)/)[1];
    return { data: clients[ip] ? [clients[ip]] : [] };
  }
  if (node.startsWith('UniFi')) {
    if (unifiFails) throw new Error('HTTP 500');
    const c = Object.values(clients).find((x) => url.includes(`/clients/${x.id}/actions`));
    assert(c, `no client for ${url}`);
    c.access.authorized = body.action === 'AUTHORIZE_GUEST_ACCESS';
    return {};
  }
  assert(url.startsWith('https://slack.com/api/'), url);
  assert.equal(body.channel, 'C1');
  return { ok: true, ts: String(++tsCounter) };
};
const device = (n) => {
  clients[GUEST + n] = { id: `cid${n}`, ipAddress: GUEST + n, macAddress: `aa:bb:cc:00:00:0${n}`, name: `phone${n}`,
    access: { type: 'GUEST', authorized: false } };
  return GUEST + n;
};
const request = (ip, name) => execute('Request', { ip, name }).then((r) => r.response);
const status = (ip, hello) => execute('Status', hello ? { ip, hello: true } : { ip }).then((r) => r.response);
const action = (choice, requestId, userName, messageTs) => execute('Action', { choice, requestId, userName, messageTs, userId: 'U1' });
const cron = () => execute('Every minute', {});
const one = async (sql, params) => (await db.query(sql, params)).rows[0];
const lastId = async (ip) => (await one('SELECT id FROM gastwifi.requests WHERE ip = $1 ORDER BY created DESC LIMIT 1', [ip])).id;
const slack = (method) => calls.filter((c) => c.url.endsWith(method)).at(-1);
const age = (ip, minutes) => db.query(
  `UPDATE gastwifi.requests SET created = created - make_interval(mins => $2::int) WHERE ip = $1`, [ip, minutes]);
let step = 0;
const ok = (what) => console.log(`ok ${++step} ${what}`);

// ------------------------------------------------------------------ scenarios
// 1. old schema first, then the new setup twice: the migration must be idempotent
if (orig) await db.exec(orig.nodes.find((n) => n.name === 'Create table').parameters.query);
await execute('Setup (run once)', {});
await execute('Setup (run once)', {});
ok('setup on top of the old schema, twice');

// 2. first request
const ip1 = device(1);
assert.deepEqual(await status(ip1, true), { state: 'unknown', by: null, until: null, name: null, auto: false });
assert.deepEqual(await request(ip1, 'Jan'), { state: 'pending' });
let post = slack('chat.postMessage');
assert.match(post.body.blocks[0].text.text, /Naam \(door gast ingevuld\): Jan\nToestel: phone1\nNieuw toestel\nMAC/);
assert.equal(post.body.blocks[1].elements.length, 4);
const id1 = await lastId(ip1);
assert.equal(post.body.blocks[1].elements[0].value, id1);
let s = await status(ip1);
assert.equal(s.state, 'pending');
assert(s.left > 890 && s.left <= 900 && s.retry > 590, JSON.stringify(s));
assert.deepEqual(await request(ip1, 'Jan'), { state: 'pending' }); // no second Slack message
assert.equal(calls.filter((c) => c.url.endsWith('chat.postMessage')).length, 1);
ok('request, pending status with time left, no duplicate');

// 3. approve: announce -> wait (guest sees approving) -> authorize -> approved message with revoke button
let during;
onWait = async () => { during = await status(ip1); assert.equal(clients[ip1].access.authorized, false); };
let r = await action('12h', id1, 'Sam <@U9>*', '101');
assert.equal(r.response, null);
assert.deepEqual({ state: during.state, by: during.by }, { state: 'approving', by: 'Sam @U9' });
assert.equal(clients[ip1].access.authorized, true);
const announce = calls.find((c) => c.node === 'Announce approval');
assert.match(announce.body.text, /^⏳ Jan wordt toegelaten door Sam @U9…$/);
assert.equal(announce.body.blocks[1].elements[3].value, id1);
let upd = slack('chat.update');
assert.match(upd.body.text, /^✅ Jan toegelaten door Sam @U9 tot \d\d\/\d\d \d\d:\d\d$/);
assert.equal(upd.body.ts, '101');
assert.equal(upd.body.blocks[1].elements[0].action_id, 'guest_revoke');
assert.equal(upd.body.blocks[1].elements[0].value, id1);
assert(upd.body.blocks[1].elements[0].confirm.confirm.text);
s = await status(ip1);
assert.equal(s.state, 'approved');
assert.equal(s.by, 'Sam @U9');
assert.match(s.until, /^\d\d\/\d\d \d\d:\d\d$/);
assert.equal((await one('SELECT name FROM gastwifi.devices WHERE mac = $1', [clients[ip1].macAddress])).name, 'Jan');
onWait = async () => {};
ok('approve: approving shown before authorize, approver and until on page and in Slack');

// 4. double click on an approve button does nothing
let before = calls.length;
r = await action('7d', id1, 'Sam', '101');
assert.equal(calls.length, before);
ok('second approve click is ignored');

// 5. revoke fails -> back to approved, thread message; then succeeds
unifiFails = true;
await action('revoke', id1, 'Sam', '101');
assert.equal((await status(ip1)).state, 'approved');
assert.match(slack('chat.postMessage').body.text, /Intrekken mislukt/);
assert.equal(slack('chat.postMessage').body.thread_ts, '101');
unifiFails = false;
await action('revoke', id1, 'Alex', '101');
assert.equal(clients[ip1].access.authorized, false);
upd = slack('chat.update');
assert.equal(upd.body.text, '🚫 Toegang van Jan ingetrokken door Alex');
assert.equal(upd.body.blocks.length, 1);
assert.equal((await status(ip1)).state, 'revoked');
assert.equal(await one('SELECT name FROM gastwifi.devices WHERE mac = $1', [clients[ip1].macAddress]), undefined);
before = calls.length;
await action('revoke', id1, 'Alex', '101');
assert.equal(calls.length, before);
ok('revoke: failure restores, success unauthorizes and forgets the device, repeat is ignored');

// 6. authorize failure puts the request back, a later click works; approver falls back when the name is empty
const ip2 = device(2);
await request(ip2, 'Piet');
const id2 = await lastId(ip2);
unifiFails = true;
await action('tomorrow', id2, '', null);
assert.equal((await status(ip2)).state, 'pending');
assert.match(slack('chat.postMessage').body.text, /Toelaten mislukt/);
unifiFails = false;
await action('tomorrow', id2, '', null);
upd = slack('chat.update');
assert.match(upd.body.text, /^✅ Piet toegelaten door een bewoner tot \d\d\/\d\d 23:00$/);
assert.equal(upd.body.ts, (await one('SELECT ts FROM gastwifi.requests WHERE id = $1', [id2])).ts);
assert(upd.body.ts);
ok('authorize failure -> pending again -> second click approves (ts taken from the database)');

// 7. approval ends: message loses its button, device is remembered, hello gives the name and one auto request
await db.query(`UPDATE gastwifi.requests SET until = now() - interval '1 minute', created = created - interval '13 hours' WHERE id = $1`, [id2]);
clients[ip2].access.authorized = false;
before = calls.length;
await cron();
upd = slack('chat.update');
assert.equal(calls.length, before + 1);
assert.equal(upd.body.text, '⌛ Toegang van Piet afgelopen');
assert.equal(upd.body.blocks.length, 1);
before = calls.length;
await cron();
assert.equal(calls.length, before); // only once
assert.equal((await status(ip2)).state, 'unknown');
assert.deepEqual(await status(ip2, true), { state: 'unknown', by: null, until: null, name: 'Piet', auto: true });
assert.deepEqual(await status(ip2, true), { state: 'unknown', by: null, until: null, name: 'Piet', auto: false });
assert.deepEqual(await request(ip2, 'Piet'), { state: 'pending' });
post = slack('chat.postMessage');
assert.match(post.body.blocks[0].text.text, /\nBekend toestel: op \d\d\/\d\d toegelaten als Piet\n/);
ok('ended approval, remembered device: prefill, one automatic request per 12 h, Slack says known');

// 8. deny forgets the device and tells the guest when to retry, without naming who denied
const id2b = await lastId(ip2);
await action('deny', id2b, 'Sam', null);
assert.equal(slack('chat.update').body.text, '⛔ Piet geweigerd door Sam');
s = await status(ip2);
assert.deepEqual({ state: s.state, by: s.by }, { state: 'denied', by: null });
assert(s.retry > 500);
assert.deepEqual(await status(ip2, true), s.state === 'denied' ? await status(ip2) : null); // hello ignored unless unknown
assert.equal(await one('SELECT name FROM gastwifi.devices WHERE mac = $1', [clients[ip2].macAddress]), undefined);
assert.deepEqual(await request(ip2, 'Piet'), { state: 'denied' }); // within ten minutes
ok('deny: device forgotten, retry time reported, no new request within ten minutes');

// 9. pending request expires
const ip3 = device(3);
await request(ip3, 'Els');
await age(ip3, 16);
assert.equal((await status(ip3)).state, 'expired');
await cron();
assert.equal(slack('chat.update').body.text, '⌛ Aanvraag van Els verlopen');
assert.deepEqual(await request(ip3, 'Els'), { state: 'pending' });
ok('expiry and a fresh request afterwards');

// 10. a device UniFi already lets through: no request needed, and its automatic request is not used up
const ip4 = device(4);
clients[ip4].access.authorized = true;
assert.deepEqual(await status(ip4, true), { state: 'approved', by: null, until: null, name: null, auto: false });
assert.deepEqual(await request(ip4, 'Tom'), { state: 'approved' });
ok('already authorized device');

// 11. hostile input never reaches UniFi or the database as code
before = calls.length;
assert.deepEqual(await status(`1.2.3.4') or id.ne('`, true), { state: 'unknown', left: null, retry: null, by: null, until: null });
assert.deepEqual(await status('198.51.100.5', true), { state: 'unknown', left: null, retry: null, by: null, until: null });
assert.deepEqual(await request(`${GUEST}9'`, 'x'), { state: 'unknown' });
assert.equal(calls.length, before);
r = await action('nonsense', id1, 'x', null);
assert.equal(r.response, null);
r = await action('revoke', "x' OR 1=1 --", 'x', null);
assert.equal(calls.length, before);
ok('bad ip, foreign subnet, unknown choice and odd ids are dropped');

// 12. open-request limit still holds
for (let n = 5; n <= 9; n++) await request(device(n), `g${n}`);
const states = (await db.query(`SELECT count(*)::int AS n FROM gastwifi.requests WHERE state = 'pending'`)).rows[0].n;
assert.equal(states, 5);
clients[GUEST + '10'] = { id: 'cid10', ipAddress: GUEST + '10', macAddress: 'aa:bb:cc:00:00:10', name: 'p', access: { type: 'GUEST', authorized: false } };
assert.deepEqual(await request(GUEST + '10', 'late'), { state: 'busy' });
ok('at most five open requests');
// 13. access removed (Slack or UniFi UI) right after approval: a new request must reach Slack at once
const freshPost = async (n, how) => {
  const ip = device(n);
  await request(ip, 'Wim');
  const id = await lastId(ip);
  await action('12h', id, 'Alex', '900');
  if (how === 'slack') await action('revoke', id, 'Alex', '900');
  else {
    clients[ip].access.authorized = false;
    await db.query(`UPDATE gastwifi.requests SET claimed = now() - interval '2 minutes', created = created - interval '2 minutes' WHERE id = $1`, [id]);
    assert.equal((await status(ip, true)).state, 'unknown');
  }
  const n0 = calls.filter((c) => c.url.endsWith('chat.postMessage')).length;
  assert.deepEqual(await request(ip, 'Wim'), { state: 'pending' });
  assert.equal(calls.filter((c) => c.url.endsWith('chat.postMessage')).length, n0 + 1);
};
await db.query('DELETE FROM gastwifi.requests');
await freshPost(20, 'slack');
await freshPost(21, 'unifi');
ok('revoked access: a new request is posted immediately');
// 14. UniFi rebooting (web page instead of data): no crash, no false success, works again afterwards
await db.query('DELETE FROM gastwifi.requests');
const ip30 = device(30);
unifiRebooting = true;
assert.deepEqual(await request(ip30, 'Els'), { state: 'unknown' });
assert.equal((await status(ip30, true)).state, 'unknown');
unifiRebooting = false;
assert.deepEqual(await request(ip30, 'Els'), { state: 'pending' });
ok('UniFi rebooting: request and lookup answer unknown, the next try works');
console.log('all scenarios passed');
