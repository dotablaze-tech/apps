import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  emptyState,
  isEmpty,
  reduce,
  rows,
  unwrap,
} from '../overlay/podium-core.js';

const claim = (place, podium) => ({
  kind: 'dz.podium',
  type: 'claim',
  place,
  podium,
});
const ana = { login: 'ana', display: 'Ana', avatar: 'https://x/a.png' };
const bo = { login: 'bo', display: 'Bo' };

test('unwrap accepts the General.Custom envelope, JSON strings and nesting', () => {
  const p = claim(1, []);
  assert.deepEqual(
    unwrap({ event: { source: 'General', type: 'Custom' }, data: p }),
    p,
  );
  assert.deepEqual(
    unwrap({
      event: { source: 'General', type: 'Custom' },
      data: JSON.stringify(p),
    }),
    p,
  );
  assert.deepEqual(unwrap({ data: { data: p } }), p);
});

test('unwrap ignores other broadcasts and bad JSON', () => {
  assert.equal(
    unwrap({
      event: { source: 'General', type: 'Custom' },
      data: { kind: 'dz.clip' },
    }),
    null,
  );
  assert.equal(unwrap({ data: '{not json' }), null);
  assert.equal(unwrap(null), null);
  assert.equal(unwrap({ id: 'dz-podium-fetch', status: 'ok' }), null);
});

test('a claim replaces the state with the podium it carries', () => {
  const s = reduce(
    emptyState(),
    claim(2, [
      { place: 1, user: ana },
      { place: 2, user: bo },
    ]),
  );
  assert.equal(s[1].display, 'Ana');
  assert.equal(s[1].avatar, 'https://x/a.png');
  assert.equal(s[2].display, 'Bo');
  assert.equal(s[2].avatar, '');
  assert.equal(s[3], null);
});

test('state and reset messages', () => {
  const full = reduce(emptyState(), {
    kind: 'dz.podium',
    type: 'state',
    podium: [{ place: 3, user: bo }],
  });
  assert.equal(full[3].login, 'bo');
  assert.equal(isEmpty(full), false);
  const cleared = reduce(full, { kind: 'dz.podium', type: 'reset' });
  assert.equal(isEmpty(cleared), true);
});

test('unknown places, users without a name and unknown types are ignored', () => {
  const before = emptyState();
  const s = reduce(
    before,
    claim(9, [
      { place: 9, user: ana },
      { place: 1, user: { login: '' } },
      null,
    ]),
  );
  assert.equal(isEmpty(s), true);
  assert.equal(reduce(before, { kind: 'dz.podium', type: 'other' }), before);
  assert.equal(reduce(before, { kind: 'dz.clip', type: 'reset' }), before);
});

test('rows lists 1st, 2nd and 3rd in order with open places as null', () => {
  const r = rows(reduce(emptyState(), claim(1, [{ place: 1, user: ana }])));
  assert.deepEqual(
    r.map((x) => x.label),
    ['1st', '2nd', '3rd'],
  );
  assert.equal(r[0].user.display, 'Ana');
  assert.equal(r[1].user, null);
});
