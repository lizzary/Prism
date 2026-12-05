import { ApiError, get, request } from './http.js';
import { media } from './gallery.js';
import { tagIndex } from './files.js';

export const search = {
  capabilities: () => get('search/capabilities'),
  query({ text, domains, image }) {
    return request('/api/search', { method: 'POST', body: { text, domains, image: image || undefined } });
  },
  async queryImage(source, signal) {
    if (!(source instanceof Blob)) {
      return { token: source.id, url: media.url(source, 'low'), name: source.name };
    }
    if (source.size > 50 * 1024 * 1024) {
      throw new ApiError(400, { code: 'invalid', field: 'size', message: 'Query image exceeds 50 MiB' });
    }
    const params = new URLSearchParams({ name: source.name || 'image' });
    const { token, preview, name } = await request('/api/search/images?' + params, {
      method: 'POST', body: source, signal,
    });
    return { token, url: preview, name };
  },
};

export const tags = {
  index: tagIndex,
  samples(key, n = 6) {
    // A browser resolves "." and ".." before sending the URL. Tag normalization
    // trims spaces, so a leading encoded space preserves these two literal keys.
    const segment = key === '.' || key === '..' ? ' ' + key : key;
    return get('tags/' + encodeURIComponent(segment) + '/samples', { n });
  },
};
