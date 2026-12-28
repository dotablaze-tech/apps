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

test('reduce ignores payloads without kind === KIND', () => {
  const before = emptyState();
  const result = reduce(before, { type: 'claim', place: 1, podium: [] });
  assert.equal(result, before);
  const result2 = reduce(before, {
    kind: 'other-kind',
    type: 'claim',
    place: 1,
    podium: [],
  });
  assert.equal(result2, before);
});

test('reduce with repeated places (last one wins)', () => {
  const s = reduce(
    emptyState(),
    claim(1, [
      { place: 1, user: { login: 'first', display: 'First' } },
      { place: 1, user: { login: 'second', display: 'Second' } },
    ]),
  );
  assert.equal(s[1].login, 'second');
  assert.equal(s[1].display, 'Second');
});

test('a claim with an empty podium clears the state', () => {
  const s = reduce(
    {
      1: { login: 'ana', display: 'Ana', avatar: 'https://x/a.png' },
      2: null,
      3: null,
    },
    claim(1, []),
  );
  assert.equal(isEmpty(s), true);
});

test('rows with mixed taken and open places', () => {
  const s = reduce(emptyState(), claim(3, [{ place: 3, user: ana }]));
  const r = rows(s);
  assert.equal(r[0].user, null);
  assert.equal(r[1].user, null);
  assert.equal(r[2].user.display, 'Ana');
});

test('reduce filters out users with blank display', () => {
  const s = reduce(
    emptyState(),
    claim(1, [{ place: 1, user: { display: '  ' } }]),
  );
  assert.equal(isEmpty(s), true);
});

test('reduce sets avatar to empty string for non-string avatar', () => {
  const s = reduce(
    emptyState(),
    claim(1, [{ place: 1, user: { display: 'Ana', avatar: 5 } }]),
  );
  assert.equal(s[1].avatar, '');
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

test('rows shows XSS name as text character for character', () => {
  const xss = '<img src=x onerror=alert(1)>';
  const s = reduce(
    emptyState(),
    claim(1, [{ place: 1, user: { display: xss } }]),
  );
  const r = rows(s);
  assert.equal(r[0].user.display, xss);
});
