import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import { deepMerge } from '../src/utils/deepMerge';

test('deepMerge merges nested objects and overrides scalars', () => {
  const src = {
    keep: 'origin',
    override: 'old',
    nested: { a: 1, b: 2, inner: { x: 'x1' } },
    arr: [1, 2],
  };
  const target = {
    override: 'new',
    added: true,
    nested: { b: 20, c: 30, inner: { y: 'y2' } },
    arr: [3],
  };
  const result = deepMerge(src, target);
  assert.equal(result, src, 'mutates and returns src');
  assert.deepEqual(result, {
    keep: 'origin',
    override: 'new',
    added: true,
    nested: { a: 1, b: 20, c: 30, inner: { x: 'x1', y: 'y2' } },
    arr: [3],
  });
});

test('deepMerge replaces non-object src with target value', () => {
  const result = deepMerge({ a: 1 }, { a: { d: 3 } });
  assert.deepEqual(result, { a: { d: 3 } });
});

test('deepMerge supports default parameters', () => {
  assert.deepEqual(deepMerge(undefined, undefined), {});
  assert.deepEqual(deepMerge(undefined, { a: 1 }), { a: 1 });
  assert.deepEqual(deepMerge({ a: 1 }, undefined), { a: 1 });
});

test('utils/index.ts re-exports deepMerge and axios imports from deepMerge module', () => {
  const indexSource = readFileSync(new URL('../src/utils/index.ts', import.meta.url), 'utf-8');
  assert.match(indexSource, /import \{ deepMerge \} from '\.\/deepMerge';/);
  assert.match(indexSource, /export \{ deepMerge \};/);
  const axiosSource = readFileSync(new URL('../src/utils/http/axios/index.ts', import.meta.url), 'utf-8');
  assert.match(axiosSource, /import \{ deepMerge \} from '@\/utils\/deepMerge';/);
});
