// Runs the listener of static/js/handlers.js that swaps a marked 409, taken out of the file.
const assert = require('node:assert');
const fs = require('node:fs');

const source = fs.readFileSync('../../../../static/js/handlers.js', 'utf8');
const found = source.match(/\/\/ A 409 that carries its form again[\s\S]*?\n}\);\n/);
assert(found, 'the listener is in handlers.js');

let listener;
new Function('document', found[0])({ addEventListener: (name, fn) => { if (name === 'htmx:beforeSwap') listener = fn; } });

const answer = (status, marker) => {
  const detail = { shouldSwap: false, isError: true, xhr: { status, getResponseHeader: (h) => (h === 'X-Confirm-Form' ? marker : null) } };
  listener({ detail });
  return [detail.shouldSwap, detail.isError];
};

assert.deepStrictEqual(answer(409, '1'), [true, false], 'the form is shown and no error is reported');
assert.deepStrictEqual(answer(409, null), [false, true], 'any other conflict stays an error');
assert.deepStrictEqual(answer(422, '1'), [false, true]);
