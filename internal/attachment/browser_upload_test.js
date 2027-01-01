const assert = require('node:assert/strict');
const fs = require('node:fs');
const test = require('node:test');
const vm = require('node:vm');

const app = fs.readFileSync('../../static/js/app.js', 'utf8');
const start = app.indexOf('async function attachmentUploadError(');
const end = app.indexOf("document.addEventListener('change'", start);
assert.ok(start >= 0 && end > start);

const named = (name, text = 'file content') => Object.defineProperty(new Blob([text]), 'name', {value: name});
const input = named('notes.txt');
const ok = body => ({ok: true, json: async () => body, text: async () => '<section>'});
const refused = message => ({ok: false, status: 422, json: async () => ({error: {message}})});
const offline = () => { throw new TypeError('Failed to fetch'); };

// element is as much of a DOM node as the upload code uses.
function element(parent) {
  const node = {
    className: '', textContent: '', attrs: {}, children: [],
    setAttribute(name, value) { node.attrs[name] = value; },
    getAttribute: name => node.attrs[name],
    remove() { parent().children = parent().children.filter(c => c !== node); },
    appendChild(child) { node.children.push(child); return child; },
    insertBefore(child) { node.children.unshift(child); return child; },
    contains: () => false,
    querySelector: q => node.children.find(c => q.match(/\[([\w-]+)\]/)[1] in c.attrs) || null,
  };
  return node;
}

// page runs the upload code. answers maps "METHOD url" to an answer or a
// function; everything else succeeds. A swap replaces the panel, as htmx does.
function page(answers = {}) {
  const requests = [], steps = [];
  const guards = new Set(); // the beforeunload handlers in force
  let current;
  const swap = () => {
    current = element(() => current);
    current.attrs['data-attach-url'] = '/attachments';
    Object.defineProperty(current, 'outerHTML', {set: swap});
  };
  swap();
  const defaults = {
    'POST /attachments/direct': ok({put_url: 'https://storage.example/put', complete_url: '/complete', status_url: '/status'}),
    'POST /complete': ok({state: 'ready'}),
  };
  const status = {set textContent(text) { steps.push(text); }};
  const picked = [];
  const context = vm.createContext({
    WeakMap, Date, renderPickedFiles: input => picked.push(input),
    FormData, Promise, AbortSignal,
    window: {addEventListener: (_, f) => guards.add(f), removeEventListener: (_, f) => guards.delete(f)},
    setTimeout: run => setImmediate(run),
    document: {
      addEventListener() {},
      activeElement: null,
      getElementById: id => id === 'task-attachments' ? current : status,
      createElement: () => element(() => current),
    },
    htmx: {process() {}},
    fetch: async (url, options = {}) => {
      const key = (options.method || 'GET') + ' ' + url;
      requests.push(key);
      const answer = answers[key] ?? defaults[key] ?? ok({});
      return typeof answer === 'function' ? answer(options) : answer;
    },
  });
  vm.runInContext(app.slice(start, end), context);
  return {
    requests, steps, swap, guards, picked,
    hold: input => context.holdFiles(input),
    // a swap as htmx reports it: the new panel first, then the event
    swapped: () => { swap(); context.restoreUploads(); },
    leave: () => { current = null; context.restoreUploads(); },
    step: () => current.querySelector('[data-att-step]')?.textContent,
    upload: (files, url = '/attachments') => context.uploadAttachmentsDirect(url, files),
    role: () => current.querySelector('[data-att-errors]').children[0].attrs.role,
    errors: () => (current.querySelector('[data-att-errors]')?.children[0].children || []).map(c => c.textContent),
  };
}

test('a file goes to the storage and is checked, the hub gets no bytes', async () => {
  const p = page();
  await p.upload([input]);
  assert.deepEqual(p.requests, ['POST /attachments/direct', 'PUT https://storage.example/put', 'POST /complete', 'GET /attachments']);
  assert.deepEqual(p.steps, ['uploading notes.txt…', 'checking notes.txt…', '', 'File added']);
  assert.deepEqual(p.errors(), []);
});

test('failed direct PUT falls back to multipart without completing the staged link', async () => {
  for (const put of [offline, {ok: false}]) {
    const p = page({
      'PUT https://storage.example/put': put,
      'POST /attachments': async options => {
        assert.equal(await options.body.get('file').text(), 'file content');
        return ok({});
      },
    });
    await p.upload([input]);
    assert.deepEqual(p.requests, ['POST /attachments/direct', 'PUT https://storage.example/put', 'POST /attachments', 'GET /attachments']);
    assert.deepEqual(p.errors(), []);
  }
});

test('refusals and lost connections name the file and say what to do', async () => {
  const cases = [
    [{'POST /attachments/direct': refused('a file must be 5 MB or smaller')}, 'notes.txt: a file must be 5 MB or smaller'],
    [{'POST /attachments/direct': offline}, 'notes.txt: no connection to the server; try again'],
    [{'PUT https://storage.example/put': {ok: false}, 'POST /attachments': refused('unsupported file type')}, 'notes.txt: unsupported file type'],
    [{'POST /complete': ok({state: 'failed', error: 'wrong type'})}, 'notes.txt: wrong type'],
    [{'POST /complete': ok({state: 'pending'}), 'GET /status': offline}, 'notes.txt: the connection was lost; reload the page to see if the file was added'],
    [{'POST /complete': offline}, 'notes.txt: the connection was lost; reload the page to see if the file was added'],
    [{'GET /attachments': {ok: true, text: async () => offline()}}, 'The file was added, but the list could not be loaded. Reload the page to see it.'],
    [{'GET /attachments': offline}, 'The file was added, but the list could not be loaded. Reload the page to see it.'],
  ];
  for (const [answers, want] of cases) {
    const p = page(answers);
    await p.upload([input]);
    assert.deepEqual(p.errors(), [want]);
  }
});

test('a refused file does not stop the others of its batch', async () => {
  let n = 0;
  const direct = ok({put_url: 'https://storage.example/put', complete_url: '/complete'});
  const p = page({'POST /attachments/direct': () => ++n === 2 ? refused('file rejected') : direct});
  await p.upload([input, named('second.txt'), named('third.txt')]);
  assert.deepEqual(p.errors(), ['second.txt: file rejected']);
  assert.ok(p.steps.includes('checking third.txt (3 of 3)…'));
  assert.equal(p.steps.at(-1), '2 files added');
});

test('a second upload waits for the first and keeps its error, also when the panel is swapped', async () => {
  let n = 0;
  const p = page({'POST /complete': () => {
    p.swap(); // the person deletes another file meanwhile
    return ok(++n === 1 ? {state: 'failed', error: 'wrong type'} : {state: 'ready'});
  }});
  p.upload([input]);
  await p.upload([named('second.txt')]);
  assert.deepEqual(p.errors(), ['notes.txt: wrong type']);
  assert.ok(p.steps.indexOf('uploading second.txt…') > p.steps.indexOf('checking notes.txt…'));
  await p.upload([named('third.txt')]);
  assert.deepEqual(p.errors(), [], 'a new upload starts clean');
});

test('an unexpected failure does not stop the uploads behind it', async () => {
  let n = 0;
  const p = page({'GET /attachments': () => {
    if (++n > 1) return ok({});
    return {ok: true, text: () => { throw new Error('broken'); }};
  }});
  p.upload([input]);
  await p.upload([named('second.txt')]);
  assert.deepEqual(p.errors(), ['Something went wrong. Reload the page to see which files were added.']);
  assert.equal(p.requests.filter(r => r === 'POST /complete').length, 2);
  assert.equal(p.steps.at(-1), 'File added');
});

test('a delete that answers after the last refusal keeps the refusal', async () => {
  const p = page({'POST /attachments/direct': refused('wrong type')});
  await p.upload([named('bad.exe')]);
  assert.equal(p.role(), 'alert');
  p.swapped();
  p.swapped();
  assert.deepEqual(p.errors(), ['bad.exe: wrong type']);
  assert.equal(p.role(), undefined, 'a screen reader hears it once');
});

test('a delete during an upload keeps the step and the earlier refusal', async () => {
  let n = 0, seen;
  const p = page({'POST /complete': () => {
    if (++n === 1) return ok({state: 'failed', error: 'wrong type'});
    p.swapped();
    seen = [p.step(), p.errors()];
    return ok({state: 'ready'});
  }});
  p.upload([input]);
  await p.upload([named('second.txt')]);
  assert.deepEqual(seen, ['uploading second.txt…', ['notes.txt: wrong type']]);
});

test('a refusal that was seen does not come back on a later visit', async () => {
  const p = page({'POST /attachments/direct': refused('wrong type')});
  await p.upload([input]);
  p.leave();
  p.swapped();
  assert.deepEqual(p.errors(), []);
});

test('an upload on another page keeps a refusal nobody has seen', async () => {
  const p = page({'POST /attachments/direct': () => { p.leave(); return refused('wrong type'); }});
  await p.upload([input]);
  await p.upload([named('other.txt')], '/elsewhere');
  p.swapped();
  assert.deepEqual(p.errors(), ['notes.txt: wrong type']);
});

test('leaving the page is asked about until the last queued upload ends', async () => {
  const during = [];
  const p = page({'POST /complete': () => { during.push(p.guards.size); return ok({state: 'ready'}); }});
  p.upload([input]);
  await p.upload([named('second.txt')]);
  assert.deepEqual(during, [1, 1]);
  assert.equal(p.guards.size, 0);
});

const picker = (files, dataset = {}) => ({files, dataset: {holdUrl: '/attachments/direct', ...dataset}, getAttribute: () => 'hint'});
const heldAnswer = token => ok({put_url: 'https://storage.example/put', complete_url: '/complete', status_url: '/status', token});

const plain = tokens => JSON.parse(JSON.stringify(tokens));

test('the files of a form go ahead of it; after a refusal only the new one is sent', async () => {
  let n = 0;
  const p = page({'POST /attachments/direct': () => ++n === 2 ? refused('wrong type') : heldAnswer('t' + n)});
  await assert.rejects(p.hold(picker([input, named('bad.exe')])), {message: 'bad.exe was not attached: wrong type'});
  assert.deepEqual(plain(await p.hold(picker([input, named('second.txt')]))), ['t1', 't3']);
  assert.ok(p.steps.includes('uploading second.txt (2 of 2)…'));
  assert.equal(p.requests.filter(r => r.startsWith('PUT')).length, 2);
  await p.hold(picker([input]));
  assert.equal(n, 4, 'a token that went out with a form is not used again');
  assert.equal(p.guards.size, 0);
});

test('a file added while the others are sent goes too, one taken out does not', async () => {
  let n = 0;
  const third = named('third.txt');
  const form = picker([input, named('second.txt')]);
  const p = page({'POST /attachments/direct': () => { if (++n === 2) form.files = [input, third]; return heldAnswer('t' + n); }});
  assert.deepEqual(plain(await p.hold(form)), ['t1', 't3']);
});

test('a refused file of a form is named with the reason', async () => {
  const p = page({'POST /complete': ok({state: 'failed', error: 'wrong type'})});
  await assert.rejects(p.hold(picker([input])), {message: 'notes.txt was not attached: wrong type'});
  assert.equal(p.guards.size, 0);
});

test('a file the storage did not take stops the form and is named; the next try sends only it', async () => {
  let n = 0, puts = 0;
  const p = page({'POST /attachments/direct': () => heldAnswer('t' + ++n), 'PUT https://storage.example/put': () => ++puts === 2 ? offline() : ok({})});
  const form = picker([input, named('second.txt')]);
  await assert.rejects(p.hold(form), {message: /^second\.txt was not attached: it did not reach the file storage; try again/});
  assert.deepEqual(plain(await p.hold(form)), ['t1', 't3']);
  assert.equal(puts, 3);
});

test('limits of a form are checked before anything is sent', async () => {
  const p = page();
  await assert.rejects(p.hold(picker([input, input], {maxFiles: '1'})), {message: 'attach at most 1 files'});
  await assert.rejects(p.hold(picker([input], {maxTotal: '3'})), /in total/);
  await assert.rejects(p.hold(picker([named('empty.txt', '')])), {message: 'empty.txt was not attached: the file is empty'});
  assert.deepEqual(p.requests, []);
});
