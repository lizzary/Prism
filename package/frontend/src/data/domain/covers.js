// Edit the server's current cover list (file IDs, main cover first).

export const MAX_COVERS = 8;

export const coverEdits = {
  /** `id` joins at the end. → the new list, or null when there is no room left */
  add: (ids, id) => (ids.includes(id) ? ids : ids.length >= MAX_COVERS ? null : [...ids, id]),
  remove: (ids, id) => ids.filter((x) => x !== id),
  /** `id` becomes the main cover; one that was not a cover yet joins, and if the covers are full the last makes way. */
  main: (ids, id) => [id, ...ids.filter((x) => x !== id)].slice(0, MAX_COVERS),
  /** A cover leaves; any other picture joins at the end. → the new list, or null when there is no room left */
  toggle: (ids, id) => (ids.includes(id) ? ids.filter((x) => x !== id) : coverEdits.add(ids, id)),
  /** `id` moves to `index` among the others. */
  move: (ids, id, index) => {
    const rest = ids.filter((x) => x !== id);
    rest.splice(Math.max(0, Math.min(index, rest.length)), 0, id);
    return rest;
  },
};
