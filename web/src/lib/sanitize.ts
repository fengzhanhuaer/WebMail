// Email HTML sanitization for untrusted email bodies rendered inside a strictly
// sandboxed iframe (without allow-scripts or allow-same-origin).
// Uses code-split DOMPurify with KEEP_CONTENT: true rather than the default
// Document.parseHTML() allowlist, because real-world emails (Outlook/Word/QQ/163/
// Resilio) frequently wrap bodies in <center>, <font>, or legacy tags whose text
// content gets completely deleted by the default Sanitizer API allowlist.

import type { RemoteImageRule } from '../types/mail';

let domPurifyPromise: Promise<{ sanitize: (dirty: string, cfg?: Record<string, unknown>) => string }> | null = null;

function loadDOMPurify() {
  domPurifyPromise ??= import('dompurify').then((mod) => {
    const candidate = (mod.default ?? mod) as any;
    if (typeof candidate?.sanitize === 'function') {
      return candidate;
    }
    if (typeof candidate === 'function' && typeof window !== 'undefined') {
      return candidate(window);
    }
    throw new Error('DOMPurify unavailable');
  });
  return domPurifyPromise;
}

const REMOTE_IMG_PATTERN = /<img\b[^>]*\bsrc\s*=\s*["']?https?:\/\//i;
const REMOTE_CSS_URL_PATTERN = /url\(\s*["']?https?:\/\//i;
const REMOTE_CSS_URL_GLOBAL = /url\(\s*(?:"(https?:\/\/[^"]+)"|'(https?:\/\/[^']+)'|(https?:\/\/[^)\s"']+))\s*\)/gi;
const CSS_IMPORT_PATTERN = /@import\s+[^;]+;?/gi;

export function hasRemoteImages(html: string): boolean {
  if (!html) return false;
  return REMOTE_IMG_PATTERN.test(html) || REMOTE_CSS_URL_PATTERN.test(html);
}

export function normalizeDomain(raw: string): string {
  let s = (raw || '').trim().toLowerCase();
  if (!s) return '';
  if (s.includes('://')) {
    try {
      s = new URL(s).hostname.toLowerCase();
    } catch {
      return '';
    }
  } else if (s.includes('@')) {
    s = s.slice(s.indexOf('@') + 1);
  }
  s = s.split(/[/?#:]/)[0] || '';
  if (s.startsWith('*.')) s = s.slice(2);
  s = s.replace(/^\.+|\.+$/g, '');
  return s;
}

export function extractUrlHost(rawUrl: string): string {
  try {
    const u = new URL((rawUrl || '').trim());
    if (u.protocol !== 'http:' && u.protocol !== 'https:') return '';
    return normalizeDomain(u.hostname);
  } catch {
    return '';
  }
}

export function extractSenderDomain(email: string): string {
  if (!email || !email.includes('@')) return '';
  return normalizeDomain(email);
}

export function domainMatchesRule(host: string, ruleDomain: string): boolean {
  const h = normalizeDomain(host);
  const r = normalizeDomain(ruleDomain);
  if (!h || !r) return false;
  return h === r || h.endsWith(`.${r}`);
}

export function isRemoteImageUrlAllowed(
  rawUrl: string,
  senderEmail: string,
  rules: RemoteImageRule[]
): boolean {
  if (!rules.length) return false;
  const host = extractUrlHost(rawUrl);
  const senderDomain = extractSenderDomain(senderEmail);
  for (const rule of rules) {
    if (rule.kind === 'sender') {
      if (senderDomain && domainMatchesRule(senderDomain, rule.domain)) return true;
    } else if (host && domainMatchesRule(host, rule.domain)) {
      return true;
    }
  }
  return false;
}

export interface RemoteImageInfo {
  urls: string[];
  domains: string[];
}

/**
 * Extracts all deduplicated http(s) remote image URLs and their hostnames from an email's HTML
 * using an inert DOMParser document (never triggers network fetches).
 */
export function extractRemoteImageInfo(rawHtml: string): RemoteImageInfo {
  if (!rawHtml || !hasRemoteImages(rawHtml)) {
    return { urls: [], domains: [] };
  }
  const doc = new DOMParser().parseFromString(rawHtml, 'text/html');
  const urlSet = new Set<string>();
  const domainSet = new Set<string>();

  const record = (raw: string) => {
    const trimmed = (raw || '').trim();
    const host = extractUrlHost(trimmed);
    if (!host) return;
    urlSet.add(trimmed);
    domainSet.add(host);
  };

  doc.querySelectorAll('img[src]').forEach((img) => {
    const src = (img.getAttribute('src') || '').trim();
    if (/^https?:\/\//i.test(src)) {
      record(src);
    }
  });

  const scanCss = (css: string) => {
    REMOTE_CSS_URL_GLOBAL.lastIndex = 0;
    let m: RegExpExecArray | null;
    while ((m = REMOTE_CSS_URL_GLOBAL.exec(css)) !== null) {
      const candidate = m[1] || m[2] || m[3] || '';
      if (candidate) record(candidate);
    }
  };

  doc.querySelectorAll('style').forEach((styleEl) => {
    scanCss(styleEl.textContent || '');
  });
  doc.querySelectorAll('[style]').forEach((el) => {
    scanCss(el.getAttribute('style') || '');
  });

  return {
    urls: Array.from(urlSet),
    domains: Array.from(domainSet),
  };
}

/**
 * Checks whether sanitized HTML has any visible text or media elements.
 * If an email's HTML part sanitizes to empty/invisible markup, the caller
 * should fall back to rendering the plain-text body instead of a blank pane.
 */
export function hasVisibleHTMLContent(html: string): boolean {
  if (!html || !html.trim()) return false;
  const template = document.createElement('template');
  template.innerHTML = html;
  const clone = template.content.cloneNode(true) as DocumentFragment;
  clone.querySelectorAll('style, title, head, script, noscript').forEach((el) => el.remove());
  if ((clone.textContent || '').trim().length > 0) {
    return true;
  }
  return clone.querySelector('img, svg, hr, table, video, audio') !== null;
}

export interface SanitizeRemoteOptions {
  /**
   * Map from original remote http(s) URL -> locally cached WebMail URL
   * (e.g. "https://mail.example.com/api/remote-images/file/<hash>?t=<token>").
   * Any remote URL present here is rewritten to load from local storage;
   * any remote URL absent from this map remains blocked unless allowDirectFallback is set.
   */
  resolvedMap?: Record<string, string>;
  /** Optional legacy boolean fallback to allow direct remote loading when not cached. */
  allowDirectFallback?: boolean;
}

function rewriteOrBlockCssUrls(
  css: string,
  resolvedMap: Record<string, string>,
  allowDirectFallback: boolean
): string {
  return css.replace(REMOTE_CSS_URL_GLOBAL, (full, g1, g2, g3) => {
    const raw = (g1 || g2 || g3 || '').trim();
    const localUrl = resolvedMap[raw];
    if (localUrl) {
      return `url("${localUrl.replace(/"/g, '%22')}")`;
    }
    return allowDirectFallback ? full : 'none';
  });
}

/**
 * Sanitizes untrusted email HTML for safe rendering inside a sandboxed iframe.
 * Preserves legacy email formatting (<center>, <font>, inline styles, <style>)
 * while stripping executable content and rewriting allowed remote images to
 * locally cached WebMail URLs (blocking un-whitelisted remote images).
 */
export async function sanitizeEmailHTML(
  rawHtml: string,
  options: boolean | SanitizeRemoteOptions = false
): Promise<string> {
  if (!rawHtml || !rawHtml.trim()) return '';

  const opts: SanitizeRemoteOptions =
    typeof options === 'boolean' ? { allowDirectFallback: options } : options || {};
  const resolvedMap = opts.resolvedMap || {};
  const allowDirectFallback = Boolean(opts.allowDirectFallback);

  const DOMPurify = await loadDOMPurify();
  const cleaned = DOMPurify.sanitize(rawHtml, {
    USE_PROFILES: { html: true },
    FORCE_BODY: true,
    KEEP_CONTENT: true,
    ADD_TAGS: ['style', 'center', 'font', 'big', 'tt'],
    ADD_ATTR: ['target', 'bgcolor', 'color', 'face', 'size', 'align', 'valign', 'cellpadding', 'cellspacing', 'border', 'width', 'height'],
    FORBID_TAGS: ['script', 'iframe', 'object', 'embed', 'form', 'input', 'button', 'textarea', 'select', 'meta', 'base', 'link', 'applet'],
    FORBID_ATTR: ['onerror', 'onload', 'onclick', 'onmouseover', 'onfocus', 'onblur', 'srcdoc', 'formaction'],
    ALLOW_DATA_ATTR: false,
  });

  // Parse sanitized fragment in an inert DOM to enforce link targets and remote-image policy
  const template = document.createElement('template');
  template.innerHTML = cleaned;

  template.content.querySelectorAll('a').forEach((a) => {
    a.setAttribute('target', '_blank');
    a.setAttribute('rel', 'noopener noreferrer nofollow');
  });

  template.content.querySelectorAll('style').forEach((styleEl) => {
    let css = (styleEl.textContent || '').replace(CSS_IMPORT_PATTERN, '');
    if (REMOTE_CSS_URL_PATTERN.test(css)) {
      css = rewriteOrBlockCssUrls(css, resolvedMap, allowDirectFallback);
    }
    styleEl.textContent = css;
  });

  template.content.querySelectorAll('img').forEach((img) => {
    const src = (img.getAttribute('src') || '').trim();
    if (/^https?:\/\//i.test(src)) {
      const localUrl = resolvedMap[src];
      if (localUrl) {
        img.setAttribute('src', localUrl);
      } else if (!allowDirectFallback) {
        img.removeAttribute('src');
        img.setAttribute('alt', img.getAttribute('alt') || '[远程图片已拦截]');
        img.setAttribute('data-blocked-img', '1');
      }
    }
  });

  template.content.querySelectorAll('[style]').forEach((el) => {
    const style = el.getAttribute('style') || '';
    if (REMOTE_CSS_URL_PATTERN.test(style)) {
      el.setAttribute('style', rewriteOrBlockCssUrls(style, resolvedMap, allowDirectFallback));
    }
  });

  return template.innerHTML;
}

export function buildEmailIframeSrcDoc(sanitizedBody: string, darkMode: boolean): string {
  const bg = darkMode ? '#161d29' : '#ffffff';
  const fg = darkMode ? '#e6edf7' : '#1e293b';
  const link = darkMode ? '#60a5fa' : '#0b6ef3';
  const border = darkMode ? '#33435e' : '#cbd5e1';

  return `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width, initial-scale=1" />
<style>
  html, body {
    margin: 0;
    padding: 4px 2px 24px 2px;
    background: ${bg};
    color: ${fg};
    font-family: "Inter", "PingFang SC", "Microsoft YaHei", -apple-system, BlinkMacSystemFont, sans-serif;
    font-size: 14px;
    line-height: 1.65;
    word-wrap: break-word;
    overflow-wrap: anywhere;
  }
  a { color: ${link}; }
  img { max-width: 100%; height: auto; }
  img[data-blocked-img="1"] {
    display: inline-block;
    padding: 4px 8px;
    border: 1px dashed ${border};
    border-radius: 6px;
    font-size: 12px;
    color: #94a3b8;
    background: rgba(148,163,184,0.08);
  }
  table { max-width: 100%; border-collapse: collapse; }
  pre, code {
    font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
    background: rgba(148,163,184,0.12);
    border-radius: 4px;
    padding: 2px 5px;
    white-space: pre-wrap;
  }
  blockquote {
    margin: 8px 0;
    padding: 4px 12px;
    border-left: 3px solid ${border};
    opacity: 0.85;
  }
</style>
</head>
<body>${sanitizedBody}</body>
</html>`;
}
