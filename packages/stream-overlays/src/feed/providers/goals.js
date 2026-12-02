// Goal providers count towards a target set in the widget fields. They start from the
// session's running total and add one per counted event without interrupting the rotation.
function makeGoal({ type, totalKey, listener, counts, target }) {
  const item = (n, cfg) => ({
    type,
    icon: 'goal',
    word: 'latest',
    name: '',
    extra: '',
    progress: { n, max: Math.max(1, Number(target(cfg)) || 1) },
  });
  return {
    type,
    fromSession: (data, cfg) =>
      item(Number(data[totalKey] && data[totalKey].count) || 0, cfg),
    onEvent(l, event, cfg, current) {
      if (l !== listener || !counts(event)) return null;
      const n = (current && current.progress ? current.progress.n : 0) + 1;
      return { ...item(n, cfg), quiet: true };
    },
    alertMs: () => 0,
  };
}

export const subGoal = makeGoal({
  type: 'subGoal',
  totalKey: 'subscriber-total',
  listener: 'subscriber-latest',
  // The bulk event announces the gift bomb; each recipient's own event is the one that counts.
  counts: (event) => !!event && !event.bulkGifted,
  target: (cfg) => cfg.goals.subscriber,
});

export const followerGoal = makeGoal({
  type: 'followerGoal',
  totalKey: 'follower-total',
  listener: 'follower-latest',
  counts: (event) => !!event,
  target: (cfg) => cfg.goals.follower,
});
