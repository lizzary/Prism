import en from './en.js';
import zh from './zh-CN.js';

// HTTP errors can reach the existing views through Error.message, before the
// translation provider mounts (startup) or after the user changes language.
export function apiErrorMessage(status, detail, language) {
  const dict = language === 'zh-CN' ? zh : en;
  const { code, message, field, problems, retryIn } = detail ?? {};
  if (code === 'rateLimited' && Number.isFinite(retryIn)) {
    return dict.login.retryIn.replace('{n}', retryIn);
  }
  if (code === 'invalid' && Array.isArray(problems) && problems.length) {
    // The server returns the offending field and an ordered list of template problems.
    const reasons = problems.map(key => Object.hasOwn(dict.export.errors, key) ? dict.export.errors[key] : key);
    return [field, ...reasons].filter(Boolean).join(' · ');
  }
  const labels = dict.tasks.errors;
  const label = Object.hasOwn(labels, code) ? labels[code] : labels.httpError;
  if (!message || message === code) {
    const context = field || (!Object.hasOwn(labels, code) && code) || (!code && `HTTP ${status}`);
    return context ? `${label} (${context})` : label;
  }
  if (!Object.hasOwn(labels, code)) return message;
  // These codes each describe one failure. Broader codes can include a file
  // name, path or validation detail, which must also reach the user.
  if (['internal', 'unauthorized', 'switching', 'wrongPassword', 'confirmLast'].includes(code)) return label;
  return dict === en ? message : `${label} (${message})`;
}
