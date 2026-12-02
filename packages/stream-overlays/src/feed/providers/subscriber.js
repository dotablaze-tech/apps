// Subs come in three shapes on the subscriber-latest listener:
//   - a plain sub or resub: name is the subscriber, amount is months
//   - a single gift: gifted is set, name is the recipient
//   - a community gift: one bulkGifted event (name/sender is the gifter, amount is the count),
//     followed by one isCommunityGift event per recipient
// Recipient events are skipped so a 20-sub gift bomb shows once, not 20 times.
const LISTENER = 'subscriber-latest';

function months(entry) {
  const n = Number(entry.amount);
  return n > 1 ? `${n} MO` : '';
}

function fromEvent(event) {
  if (!event || !event.name) return null;
  if (event.bulkGifted) {
    const count = Number(event.amount) || 0;
    return {
      type: 'subscriber',
      icon: 'gift',
      word: 'giftbomb',
      name: String(event.sender || event.name),
      extra: count > 1 ? `×${count}` : '',
    };
  }
  if (event.isCommunityGift) return null;
  if (event.gifted) {
    return {
      type: 'subscriber',
      icon: 'gift',
      word: 'gifted',
      name: String(event.name),
      extra: '',
    };
  }
  return {
    type: 'subscriber',
    icon: 'subscriber',
    word: 'new',
    name: String(event.name),
    extra: months(event),
  };
}

export const subscriber = {
  type: 'subscriber',
  fromSession(data) {
    const entry = data[LISTENER];
    if (!entry || !entry.name) return null;
    return {
      type: 'subscriber',
      icon: 'subscriber',
      word: 'latest',
      name: String(entry.name),
      extra: months(entry),
    };
  },
  onEvent: (listener, event) =>
    listener === LISTENER ? fromEvent(event) : null,
  alertMs: (event) =>
    event && (event.bulkGifted || event.gifted) ? 8000 : 7000,
};
