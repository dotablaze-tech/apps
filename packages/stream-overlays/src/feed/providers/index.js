// A provider owns one kind of feed item. It reads its starting value from the StreamElements
// session, turns the events it cares about into a new item, and says how long the matching
// alert plays so the feed can wait for the alert before it updates.
//
// Provider shape:
//   type          unique key; also the item's type and its slot in cfg.order
//   fromSession   (sessionData, cfg) => item | null
//   onEvent       (listener, event, cfg, currentItem) => item | null
//   alertMs       (event) => milliseconds the alert box shows this event
//
// Item shape: { type, icon, word, name, extra, progress, quiet }
//   word      'latest' | 'new' | 'gifted' | 'giftbomb' (picks the label; goals ignore it)
//   progress  { n, max } for goal items
//   quiet     true when an event changed the item but should not interrupt the rotation
import { follower, cheer, tip, raid } from './latest.js';
import { subscriber } from './subscriber.js';
import { subGoal, followerGoal } from './goals.js';

export const PROVIDERS = {
  follower,
  subscriber,
  cheer,
  tip,
  raid,
  subGoal,
  followerGoal,
};

export const DEFAULT_ORDER = Object.keys(PROVIDERS);
