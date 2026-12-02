import { test } from 'node:test';
import assert from 'node:assert/strict';
import { mkdtempSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import vm from 'node:vm';
import { bundle, parseModule } from '../tools/bundle.mjs';

function project(files) {
  const dir = mkdtempSync(join(tmpdir(), 'bundle-'));
  for (const [name, body] of Object.entries(files))
    writeFileSync(join(dir, name), body);
  return dir;
}

test('bundles named imports in dependency order and runs', () => {
  const dir = project({
    'a.js': "import { twice } from './b.js';\nglobalThis.result = twice(21);\n",
    'b.js':
      "import { one } from './c.js';\nexport function twice(n) { return n * 2 * one; }\n",
    'c.js': 'export const one = 1;\n',
  });
  const ctx = {};
  vm.runInNewContext(bundle(join(dir, 'a.js')), ctx);
  assert.equal(ctx.result, 42);
});

test('modules keep separate scopes', () => {
  const dir = project({
    'a.js':
      "import { b } from './b.js';\nconst x = 'a';\nglobalThis.result = x + b;\n",
    'b.js': "const x = 'b';\nexport const b = x;\n",
  });
  const ctx = {};
  vm.runInNewContext(bundle(join(dir, 'a.js')), ctx);
  assert.equal(ctx.result, 'ab');
});

test('rejects syntax it cannot bundle', () => {
  assert.throws(
    () => parseModule("import x from './x.js';\n", 'm.js'),
    /unsupported module syntax/,
  );
  assert.throws(
    () => parseModule('export default 1;\n', 'm.js'),
    /unsupported module syntax/,
  );
  assert.throws(
    () => parseModule("import { a } from 'pkg';\n", 'm.js'),
    /only relative imports/,
  );
  assert.throws(
    () => parseModule("import { a as b } from './x.js';\n", 'm.js'),
    /renamed imports/,
  );
  assert.throws(
    () => parseModule('export let n = 1;\n', 'm.js'),
    /unsupported module syntax/,
  );
});

test('reports a missing export and an import cycle', () => {
  const missing = project({
    'a.js': "import { nope } from './b.js';\n",
    'b.js': 'export const yes = 1;\n',
  });
  assert.throws(() => bundle(join(missing, 'a.js')), /does not export nope/);
  const cycle = project({
    'a.js': "import { b } from './b.js';\nexport const a = 1;\n",
    'b.js': "import { a } from './a.js';\nexport const b = 1;\n",
  });
  assert.throws(() => bundle(join(cycle, 'a.js')), /import cycle/);
});
