import { action, get } from './http.js';
import { NONE } from '../domain/arrange.js';
import {
  STORAGE_PARTS, SIZE_BUCKETS, ACTIVITY_METRICS, ACTIVITY_RANGES, DEFAULT_RANGE,
  dayOf, addDays, daysBetween, weekdayOf, movingAverage, metricOf, usedOn,
} from '../domain/stats.js';

function scopeParams({ groupId, configId, colorId } = {}) {
  return { group: groupId, config: configId, color: colorId };
}

export const stats = {
  PARTS: STORAGE_PARTS, BUCKETS: SIZE_BUCKETS, METRICS: ACTIVITY_METRICS,
  RANGES: ACTIVITY_RANGES, DEFAULT_RANGE, NONE,
  rules: { dayOf, addDays, daysBetween, weekdayOf, movingAverage, metricOf, usedOn },
  storage: () => get('stats/storage'),
  scope: scope => get('stats/scope', scopeParams(scope)),
  files({ bucket, type, text, limit, ...scope } = {}) {
    return get('stats/files', { ...scopeParams(scope), bucket, type, q: text, limit });
  },
  activity: () => get('stats/activity'),
  day: day => get('stats/days/' + encodeURIComponent(day)),
  present: seconds => action('stats/presence', 'POST', { seconds: Math.min(90, Math.round(seconds)) }),
};
