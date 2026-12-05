// The app pauses its painting while a dialog covers the page; the landing page has no such layers, so nothing ever
// covers it. Kept as the same small interface the painting expects.
export const pageCover = {
  active: () => false,
  subscribe: () => () => {},
};
