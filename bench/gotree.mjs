// gotree.mjs counts tokens in the tree gotree.sh mirrors; gotree.sh --tokens
// runs it.
//
//   node gotree.mjs <dir>/tree
//
// For every Go file under src/, outside testdata, it counts the original
// and the mirror copy as Claude Code's Read returns a file: each line with
// its number and a tab in front. Tokens are o200k_base, which is not what
// Claude counts; README.md says how the two compared.
import fs from 'node:fs';
import path from 'node:path';
import * as o200k from 'gpt-tokenizer/encoding/o200k_base';

const root = process.argv[2];
if (!root) {
  console.error('usage: node gotree.mjs <tree>');
  process.exit(2);
}
// The largest copy the plugin serves: maxWhole in internal/hook.
const maxWhole = 40 << 10;

const tokens = t => o200k.encode(t, { allowedSpecial: 'all' }).length;
const asRead = t => t.replace(/\n$/, '').split('\n').map((l, i) => `${i + 1}\t${l}`).join('\n');

function* goFiles(dir) {
  for (const e of fs.readdirSync(path.join(root, dir), { withFileTypes: true })) {
    const p = `${dir}/${e.name}`;
    if (e.isDirectory()) {
      if (e.name !== 'testdata') yield* goFiles(p);
    } else if (e.name.endsWith('.go')) {
      yield p;
    }
  }
}

// The rows of the table, in the order they are printed.
const groups = new Map([
  'all', 'standard library', 'runtime', 'cmd', 'vendored', 'other than test files', 'test files',
  'copy served', 'copy over the limit', 'as the plugin serves them',
].map(name => [name, { files: 0, bytes: 0, copyBytes: 0, tokens: 0, copyTokens: 0 }]));
function add(name, f) {
  const g = groups.get(name);
  g.files++;
  g.bytes += f.bytes;
  g.copyBytes += f.copyBytes;
  g.tokens += f.tokens;
  g.copyTokens += f.copyTokens;
}

function part(p) {
  if (p.startsWith('src/cmd/vendor/') || p.startsWith('src/vendor/')) return 'vendored';
  if (p.startsWith('src/runtime/')) return 'runtime';
  if (p.startsWith('src/cmd/')) return 'cmd';
  return 'standard library';
}

for (const p of goFiles('src')) {
  const text = fs.readFileSync(path.join(root, p), 'utf8');
  let copy = text;
  try {
    copy = fs.readFileSync(path.join(root, '.laconic/mirror', p), 'utf8');
  } catch {
    // Not mirrored: the file is served as it is.
  }
  const f = {
    bytes: Buffer.byteLength(text),
    copyBytes: Buffer.byteLength(copy),
    tokens: tokens(asRead(text)),
    copyTokens: tokens(asRead(copy)),
  };
  add('all', f);
  add(part(p), f);
  add(p.endsWith('_test.go') ? 'test files' : 'other than test files', f);
  if (f.copyBytes <= maxWhole) {
    add('copy served', f);
    add('as the plugin serves them', f);
  } else {
    add('copy over the limit', f);
    add('as the plugin serves them', { ...f, copyBytes: f.bytes, copyTokens: f.tokens });
  }
}

const saved = (a, b) => `${(100 * (1 - b / a)).toFixed(1)}%`;
console.log('| | Files | Bytes | Bytes saved | Tokens | Tokens, mirror | Tokens saved |');
console.log('| --- | --- | --- | --- | --- | --- | --- |');
for (const [name, g] of groups) {
  const n = x => x.toLocaleString('en-US');
  console.log(`| ${name} | ${n(g.files)} | ${n(g.bytes)} | ${saved(g.bytes, g.copyBytes)} | ${n(g.tokens)} | ${n(g.copyTokens)} | ${saved(g.tokens, g.copyTokens)} |`);
}
