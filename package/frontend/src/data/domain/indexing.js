export const INDEX_KINDS = ['tagging', 'embedding', 'metadata'];
export const RULE_LIMITS = { count: [1, 9999], hours: [1, 8760] };

/** Interval shown beside the backlog setting while the user edits it. */
export const remindStep = (count) => Math.max(5, count);
