// Fakes StreamElements for dist/feed/demo.html. Any widget field can be set from the query
// string (?preset=irl&rotateSeconds=6), and ?events=sub@3,follower@9 fires events at those
// seconds. ?bg=1 adds a backdrop. Field values the query leaves out keep their defaults.
(function () {
  const q = new URLSearchParams(location.search);
  const parse = (v) =>
    v === 'true'
      ? true
      : v === 'false'
        ? false
        : v !== '' && !isNaN(v)
          ? Number(v)
          : v;
  const fieldData = { eventTiming: 'immediate' };
  for (const key of FIELD_KEYS)
    if (q.has(key)) fieldData[key] = parse(q.get(key));
  if (q.get('bg') === '1') document.body.classList.add('backdrop');

  const session = {
    'follower-latest': { name: 'TheIsaiahIG' },
    'subscriber-latest': { name: 'Sh8dowR3alm', amount: 1 },
    'cheer-latest': { name: 'XtinaNugget', amount: 600 },
    'tip-latest': { name: '', amount: 0 },
    'raid-latest': { name: 'Foxy1in', amount: 2 },
    'subscriber-total': { count: 18 },
    'follower-total': { count: 87 },
  };

  const EVENTS = {
    follower: ['follower-latest', { name: 'SnowyNugget' }],
    sub: ['subscriber-latest', { name: 'FrostByte', amount: 10 }],
    gift: [
      'subscriber-latest',
      { name: 'TinselTina', gifted: true, sender: 'CocoaKai', amount: 1 },
    ],
    giftbomb: [
      'subscriber-latest',
      { name: 'CocoaKai', sender: 'CocoaKai', bulkGifted: true, amount: 5 },
    ],
    cheer: ['cheer-latest', { name: 'JingleJax', amount: 500 }],
    tip: ['tip-latest', { name: 'CocoaKai', amount: 5 }],
    raid: ['raid-latest', { name: 'PolarPixel', amount: 24 }],
    test: ['follower-latest', { name: 'TestName', isTest: true }],
  };

  const fire = (listener, event) =>
    window.dispatchEvent(
      new CustomEvent('onEventReceived', { detail: { listener, event } }),
    );

  window.dispatchEvent(
    new CustomEvent('onWidgetLoad', {
      detail: { fieldData, session: { data: session } },
    }),
  );
  (q.get('events') || '')
    .split(',')
    .filter(Boolean)
    .forEach((spec) => {
      const [name, at] = spec.split('@');
      const ev = EVENTS[name];
      if (ev)
        setTimeout(() => fire(ev[0], { ...ev[1] }), Number(at || 0) * 1000);
    });
  window.feedDemo = {
    fire: (name) =>
      EVENTS[name] && fire(EVENTS[name][0], { ...EVENTS[name][1] }),
  };
})();
