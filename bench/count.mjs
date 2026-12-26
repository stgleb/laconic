// stdin: JSON {name: [paths...]}; stdout: JSON {name: {o200k, cl100k, bytes}}
// or stdin: a JSON array of strings; stdout: the o200k tokens of each
import fs from 'node:fs';
import * as o200k from 'gpt-tokenizer/encoding/o200k_base';
import * as cl100k from 'gpt-tokenizer/encoding/cl100k_base';
const sets = JSON.parse(fs.readFileSync(0, 'utf8'));
if (Array.isArray(sets)) {
  console.log(JSON.stringify(sets.map(t => o200k.encode(t, { allowedSpecial: 'all' }).length)));
  process.exit(0);
}
const out = {};
for (const [name, paths] of Object.entries(sets)) {
  let a = 0, b = 0, n = 0;
  for (const p of paths) {
    const t = fs.readFileSync(p, 'utf8');
    n += Buffer.byteLength(t);
    a += o200k.encode(t, { allowedSpecial: 'all' }).length;
    b += cl100k.encode(t, { allowedSpecial: 'all' }).length;
  }
  out[name] = { o200k: a, cl100k: b, bytes: n };
}
console.log(JSON.stringify(out));
