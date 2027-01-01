// Tests for static/js/pages.js (the answers bridge of task pages), run with
// Node against the real file with a stubbed window, document and fetch:
//   node internal/page/bridge_test.js
// bridge_node_test.go runs it as part of `go test` when node exists. It lives
// here, not under static/, so it is not served to browsers.
'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const src = fs.readFileSync(process.env.PAGES_JS || path.join(__dirname, '..', '..', 'static', 'js', 'pages.js'), 'utf8');

const ok = () => ({ ok: true, status: 200, headers: { get: () => null } });
const refused = (why) => ({ ok: false, status: 422, headers: { get: (h) => (h === 'X-Error' ? encodeURIComponent(why) : null) } });
const tick = () => new Promise((r) => setImmediate(r));

// harness loads pages.js into a fresh sandbox with one page frame. reply(field, value, n)
// decides each POST's answer (a response object, or a promise of one).
function harness(reply, dataset, answers) {
  const line = { textContent: '', dataset: {}, setAttribute(k, v) { this.attrs[k] = v; }, attrs: {} };
  const win = {};
  const frame = {
    contentWindow: win,
    dataset: { taskKey: 'HERO-1', pageId: 'aaaaaaaaaaaaaaaaaaaaaaaa', ...dataset },
    parentElement: { querySelector: () => line },
  };
  const posts = [];
  const log = []; // every request to the hub, in order
  const sent = []; // what the page gets
  win.postMessage = (m) => sent.push(m);
  let handler;
  const docListeners = {};
  const ajax = [];
  const sandbox = {
    window: { addEventListener: (type, fn) => { if (type === 'message') handler = fn; }, htmx: { ajax: (...a) => ajax.push(a) } },
    document: { querySelectorAll: () => [frame], addEventListener: (type, fn) => { docListeners[type] = fn; } },
    fetch: (url, opts) => {
      log.push([(opts && opts.method) || 'GET', url, opts && opts.body && JSON.parse(opts.body)]);
      if (/\/fields$/.test(url)) return Promise.resolve(reply ? reply('fields') : ok());
      if (!opts || opts.method !== 'POST') return Promise.resolve({ ok: true, status: 200, headers: { get: () => null }, json: async () => ({ answers: answers || {} }) });
      const body = JSON.parse(opts.body);
      posts.push(body);
      return Promise.resolve(reply(body.field, body.value, posts.length));
    },
    setTimeout, clearTimeout, Promise, TextEncoder, Date, Map, encodeURIComponent, decodeURIComponent, console,
  };
  vm.runInNewContext(src, sandbox);
  return {
    line, posts, log, sent, win, docListeners, ajax,
    send(data, source = win, origin = 'null') { handler({ source, origin, data }); },
    answer(field, value) { this.send({ type: 'iamhero.answer', field, value }); },
    async settle() { for (let i = 0; i < 20000 && (await tick(), true); i++) { const n = posts.length; await tick(); await tick(); if (posts.length === n && !this.busy()) break; } },
    busy() { return /^saving/.test(line.textContent); },
  };
}

const tests = [];
const test = (name, fn) => tests.push([name, fn]);

// panelStub is the #task-pages element with a given number of open page rows.
function panelStub(open) {
  return { id: 'task-pages', dataset: {}, getAttribute: () => '/tasks/x/pages', querySelector: (sel) => (sel === 'details.t-file[open]' && open.n > 0 ? {} : null) };
}

test('a live refresh of the panel is held while a page row is open, and runs once it closes', async () => {
  const h = harness(() => ok());
  const open = { n: 1 };
  const panel = panelStub(open);
  let prevented = false;
  h.docListeners['htmx:beforeRequest']({ detail: { elt: panel }, preventDefault: () => { prevented = true; } });
  assert.equal(prevented, true);
  assert.equal(panel.dataset.refreshHeld, '1');
  // The row closes: nothing else is open, so the held refresh runs once.
  open.n = 0;
  const row = { tagName: 'DETAILS', open: false, closest: () => panel };
  h.docListeners.toggle({ target: row });
  h.docListeners.toggle({ target: row });
  assert.equal(h.ajax.length, 1);
  assert.equal(panel.dataset.refreshHeld, undefined);
});

test('a refresh with no open row and other requests are never held', async () => {
  const h = harness(() => ok());
  let prevented = false;
  h.docListeners['htmx:beforeRequest']({ detail: { elt: panelStub({ n: 0 }) }, preventDefault: () => { prevented = true; } });
  h.docListeners['htmx:beforeRequest']({ detail: { elt: { id: 'other', querySelector: () => ({}) } }, preventDefault: () => { prevented = true; } });
  assert.equal(prevented, false);
  // Opening a row (toggle to open) never refreshes.
  h.docListeners.toggle({ target: { tagName: 'DETAILS', open: true, closest: () => null } });
  assert.equal(h.ajax.length, 0);
});

test('a burst of 206 distinct fields before the first POST completes saves all 206', async () => {
  const h = harness(() => ok());
  for (let i = 0; i < 206; i++) h.answer('f' + i, 'v' + i);
  await h.settle();
  assert.equal(h.posts.length, 206);
  assert.deepEqual(new Set(h.posts.map((p) => p.field)), new Set(Array.from({ length: 206 }, (_, i) => 'f' + i)));
  assert.match(h.line.textContent, /^saved /);
  assert.equal(h.line.dataset.state, 'ok');
});

test('the line never says saved while fields wait or a request is in flight', async () => {
  let release;
  const gate = new Promise((r) => { release = r; });
  const h = harness((f, v, n) => (n === 1 ? gate.then(ok) : ok()));
  h.answer('a', '1'); h.answer('b', '2'); h.answer('c', '3');
  await tick();
  assert.match(h.line.textContent, /^saving/, 'in flight: ' + h.line.textContent);
  release();
  await h.settle();
  assert.match(h.line.textContent, /^saved /);
});

test('one failed POST stays reported: a later success does not erase it', async () => {
  const h = harness((f) => (f === 'f5' ? refused('value too big') : ok()));
  for (let i = 0; i < 30; i++) h.answer('f' + i, 'v' + i);
  await h.settle();
  assert.equal(h.posts.length, 30);
  assert.match(h.line.textContent, /^not saved: f5: value too big/);
  assert.equal(h.line.dataset.state, 'error');
  assert.equal(h.line.attrs['aria-live'], 'assertive');
  h.answer('other', 'x'); // a success for another field
  await h.settle();
  assert.match(h.line.textContent, /^not saved: f5: value too big/, 'still reported after a success elsewhere');
});

test('editing the failed field again retries it and clears the report on success', async () => {
  let failFirst = true;
  const h = harness((f) => { if (f === 'f5' && failFirst) { failFirst = false; return refused('down'); } return ok(); });
  h.answer('f5', 'a');
  await h.settle();
  assert.match(h.line.textContent, /^not saved: f5/);
  h.answer('f5', 'b');
  await h.settle();
  assert.match(h.line.textContent, /^saved /);
  assert.equal(h.posts.at(-1).value, 'b');
});

test('a network error is reported per field', async () => {
  const h = harness(() => Promise.reject(new Error('offline')));
  h.answer('a', '1');
  await h.settle();
  assert.match(h.line.textContent, /^not saved: a: no connection/);
});

test('several failures are counted', async () => {
  const h = harness(() => refused('nope'));
  h.answer('a', '1'); h.answer('b', '2'); h.answer('c', '3');
  await h.settle();
  assert.match(h.line.textContent, /^not saved: 3 answers \(a: nope, …\)/);
});

test('the latest value of a field wins and a flood on one field costs two requests', async () => {
  const h = harness(() => ok());
  for (let i = 0; i < 1000; i++) h.answer('x', 'v' + i);
  await h.settle();
  assert.ok(h.posts.length <= 2, 'posts: ' + h.posts.length);
  assert.equal(h.posts.at(-1).value, 'v999');
});

test('answers the page sent that cannot be saved are reported, not silently dropped', async () => {
  const h = harness(() => ok());
  h.answer('$set', 'x');
  assert.match(h.line.textContent, /^not saved: \(invalid id\): the page sent an invalid field id/);
  assert.equal(h.posts.length, 0);
  const h2 = harness(() => ok());
  h2.answer('big', 'я'.repeat(3000));
  assert.match(h2.line.textContent, /^not saved: big: value over 4096 bytes/);
  const h3 = harness(() => ok());
  h3.answer('n', 5);
  assert.match(h3.line.textContent, /^not saved: n: the page sent a value that is not text/);
  assert.equal(h3.posts.length + h2.posts.length, 0);
});

test('the field cap is explicit: the 2001st field is refused and the rest are saved', async () => {
  const h = harness(() => ok());
  for (let i = 0; i < 2001; i++) h.answer('f' + i, 'v');
  await h.settle();
  assert.equal(h.posts.length, 2000);
  assert.match(h.line.textContent, /^not saved: f2000: too many fields on this page/);
});

test('every refusal stays tracked: after 50 of 51 are fixed the last one still blocks saved', async () => {
  const h = harness(() => ok());
  const big = 'x'.repeat(4097);
  for (let i = 0; i <= 50; i++) h.answer('f' + i, big);
  await h.settle();
  assert.equal(h.posts.length, 0);
  assert.match(h.line.textContent, /^not saved: 51 answers/);
  for (let i = 0; i < 50; i++) h.answer('f' + i, 'ok');
  await h.settle();
  assert.equal(h.posts.length, 50);
  assert.match(h.line.textContent, /^not saved: f50: value over 4096 bytes/);
  assert.equal(h.line.dataset.state, 'error');
  h.answer('f50', 'fixed');
  await h.settle();
  assert.equal(h.posts.length, 51);
  assert.match(h.line.textContent, /^saved /);
});

test('invalid ids and floods of refusals share entries instead of growing the list', async () => {
  const h = harness(() => ok());
  for (let i = 0; i < 3000; i++) h.answer('bad id ' + i, 'v');
  assert.match(h.line.textContent, /^not saved: \(invalid id\): the page sent an invalid field id/);
  const big = 'x'.repeat(4097);
  for (let i = 0; i < 2500; i++) h.answer('g' + i, big);
  assert.match(h.line.textContent, /^not saved: 2001 answers/); // 2000 fields + the over-cap entry, invalid id included
});

test('messages from any other window, wrong origin or unknown type do nothing', async () => {
  const h = harness(() => ok());
  h.send({ type: 'iamhero.answer', field: 'a', value: '1' }, {});
  h.send({ type: 'iamhero.answer', field: 'a', value: '1' }, null);
  h.send({ type: 'iamhero.answer', field: 'a', value: '1' }, h.win, 'https://evil.example');
  h.send({ type: 'other', field: 'a', value: '1' });
  h.send('text');
  await h.settle();
  assert.equal(h.posts.length, 0);
  assert.equal(h.line.textContent, '');
});

const base = '/t/HERO-1/pages/aaaaaaaaaaaaaaaaaaaaaaaa/';
const requests = (h) => h.log.map((r) => r[0] + ' ' + r[1].replace(base, ''));

test('the field ids are reported once each before the answers are read', async () => {
  const h = harness(() => ok(), { pageVersion: '2' });
  h.send({ type: 'iamhero.ready', fields: ['a', 'b', 'a', '$bad', 5] });
  await h.settle();
  assert.deepEqual(requests(h), ['POST fields', 'GET answers']);
  assert.equal(JSON.stringify(h.log[0][2]), '{"version":2,"fields":["a","b"]}');
  assert.equal(h.sent.length, 1);
});

test('a page gets its answers without a report and when the report fails', async () => {
  for (const [fields, reply, want] of [
    [undefined, () => ok(), ['GET answers']],
    [[], () => ok(), ['GET answers']],
    [Array.from({ length: 2001 }, (_, i) => 'f' + i), () => ok(), ['GET answers']],
    [['a'], () => Promise.reject(new Error('offline')), ['POST fields', 'GET answers']],
    [['a'], () => refused('no'), ['POST fields', 'GET answers']],
  ]) {
    const h = harness(reply);
    h.send({ type: 'iamhero.ready', fields });
    await h.settle();
    assert.deepEqual(requests(h), want);
    assert.equal(h.sent.length, 1);
  }
});

test('a report that comes late is followed by a second read', async () => {
  let done;
  const h = harness(() => new Promise((r) => { done = () => r(ok()); }));
  h.send({ type: 'iamhero.ready', fields: ['a'] });
  await new Promise((r) => setTimeout(r, 1100));
  done();
  await h.settle();
  assert.deepEqual(requests(h), ['POST fields', 'GET answers', 'GET answers']);
  assert.equal(h.sent.length, 2);
});

// Every message to the page is checked: a later one without the answer does not take it back.
for (const [name, report, wait] of [
  ['slow', () => new Promise((r) => { setTimeout(() => r(ok()), 1350); }), 1500],
  ['hanging', () => new Promise(() => {}), 1100],
  ['refused', () => ({ ok: false, status: 500, headers: { get: () => null } }), 0],
  ['lost', () => Promise.reject(new Error('offline')), 0],
]) {
  test('no message holds the answer of a removed field when the report is ' + name, async () => {
    const h = harness(report, {}, { title: 'Spring', budget: '50' });
    h.send({ type: 'iamhero.ready', fields: ['title'] });
    await new Promise((r) => setTimeout(r, wait));
    await h.settle();
    assert.ok(h.sent.length > 0);
    for (const m of h.sent) assert.equal(JSON.stringify(m.answers), '{"title":"Spring"}');
  });
}

test('a page whose fields come later gets no answers before it names them', async () => {
  const h = harness(() => ok(), {}, { title: 'Spring', budget: '50' });
  h.send({ type: 'iamhero.ready', fields: [] });
  await h.settle();
  h.send({ type: 'iamhero.ready', fields: ['title'] });
  await new Promise((r) => setTimeout(r, 1100));
  await h.settle();
  assert.equal(JSON.stringify(h.sent.map((m) => m.answers)), '[{},{"title":"Spring"}]');
});

test('a page that names no fields gets every answer', async () => {
  const h = harness(() => ok(), {}, { title: 'Spring', budget: '50' });
  h.send({ type: 'iamhero.ready' });
  await h.settle();
  assert.equal(JSON.stringify(h.sent[0].answers), '{"title":"Spring","budget":"50"}');
});

test('ready is answered once a second, and the last one of a second is not lost', async () => {
  const h = harness(() => ok());
  h.send({ type: 'iamhero.ready', fields: ['a'] });
  for (let i = 0; i < 50; i++) h.send({ type: 'iamhero.ready', fields: ['a', 'b' + i] });
  await h.settle();
  assert.equal(h.sent.length, 1);
  await new Promise((r) => setTimeout(r, 1100));
  await h.settle();
  assert.equal(h.sent.length, 2);
  assert.deepEqual(requests(h), ['POST fields', 'GET answers', 'POST fields', 'GET answers']);
  assert.equal(JSON.stringify(h.log[2][2].fields), '["a","b49"]');
});

test('a report without an answer holds the answers for a second at most', async () => {
  const h = harness(() => new Promise(() => {}));
  h.send({ type: 'iamhero.ready', fields: ['a'] });
  await new Promise((r) => setTimeout(r, 1100));
  await h.settle();
  assert.deepEqual(requests(h), ['POST fields', 'GET answers']);
  assert.equal(h.sent.length, 1);
});

test('an old version shows its own answers, reports nothing and saves nothing', async () => {
  const h = harness(() => ok(), { pageVersion: '1', pageOld: '' });
  h.send({ type: 'iamhero.ready', fields: ['a'] });
  h.answer('a', 'x');
  await h.settle();
  assert.deepEqual(requests(h), ['GET answers?v=1']);
  assert.match(h.line.textContent, /^not saved: this view is read-only/);
});

(async () => {
  let failed = 0;
  for (const [name, fn] of tests) {
    try { await fn(); console.log('ok   ' + name); } catch (e) { failed++; console.log('FAIL ' + name + '\n' + e.stack); }
  }
  if (failed) { console.log(failed + ' failed'); process.exit(1); }
  console.log('all ' + tests.length + ' passed');
})();
