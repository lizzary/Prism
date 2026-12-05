import test from 'node:test';
import assert from 'node:assert/strict';
import { ApiError } from '../src/data/api/http.js';
import en from '../src/i18n/en.js';
import zh from '../src/i18n/zh-CN.js';

test('HTTP errors follow the current page language and retain server details', t => {
  const document = { documentElement: { lang: 'zh-CN' } };
  globalThis.document = document;
  t.after(() => { delete globalThis.document; });
  for (const [language, dict] of [['zh-CN', zh], ['en', en]]) {
    document.documentElement.lang = language;
    for (const code of ['noSource', 'gpuUnavailable', 'libraryUnavailable', 'wrongPassword', 'confirmLast']) {
      assert.equal(new ApiError(409, { code }).message, dict.tasks.errors[code]);
    }
    const limited = new ApiError(429, { code: 'rateLimited', retryIn: 12 });
    assert.equal(limited.message, dict.login.retryIn.replace('{n}', '12'));
    assert.equal(limited.retryIn, 12);
    const invalid = new ApiError(400, { code: 'invalid', field: 'template', problems: ['invalidKey', 'reserved'] });
    assert.equal(invalid.message, ['template', dict.export.errors.invalidKey, dict.export.errors.reserved].join(' · '));
    const detail = 'cover.jpg is in use';
    assert.ok(new ApiError(409, { code: 'conflict', message: detail }).message.includes(detail));
    assert.equal(new ApiError(409, { code: 'newCode', message: detail }).message, detail);
    assert.ok(new ApiError(503, null).message.includes('503'));
  }
});
