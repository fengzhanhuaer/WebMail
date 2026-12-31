// Email HTML sanitization for untrusted email bodies rendered inside a strictly
// sandboxed iframe (without allow-scripts or allow-same-origin).
// Uses code-split DOMPurify with WHOLE_DOCUMENT: true & KEEP_CONTENT: true so
// real-world stationery/rich emails (Foxmail/Outlook/Thunderbird/NetEase/QQ) keep
// their <head><style> blocks, <body background/bgcolor/style>, inline cid: images,
// and legacy tags (<center>, <font>) while strictly stripping scripts and blocking
// un-whitelisted remote images.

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
const REMOTE_BG_ATTR_PATTERN = /\bbackground\s*=\s*["']?https?:\/\//i;
const REMOTE_CSS_URL_PATTERN = /url\(\s*["']?https?:\/\//i;
const REMOTE_CSS_URL_GLOBAL = /url\(\s*(?:"(https?:\/\/[^"]+)"|'(https?:\/\/[^']+)'|(https?:\/\/[^)\s"']+))\s*\)/gi;
const LOCAL_API_CSS_URL_GLOBAL = /url\(\s*(?:"(\/api\/[^"]+)"|'(\/api\/[^']+)'|(\/api\/[^)\s"']+))\s*\)/gi;
const CSS_IMPORT_PATTERN = /@import\s+[^;]+;?/gi;

export function hasRemoteImages(html: string): boolean {
  if (!html) return false;
  return (
    REMOTE_IMG_PATTERN.test(html) ||
    REMOTE_BG_ATTR_PATTERN.test(html) ||
    REMOTE_CSS_URL_PATTERN.test(html)
  );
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

  doc.querySelectorAll('[background]').forEach((el) => {
    const bg = (el.getAttribute('background') || '').trim();
    if (/^https?:\/\//i.test(bg)) {
      record(bg);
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

export interface SanitizedEmailDocument {
  headStyles: string[];
  bodyAttrs: Record<string, string>;
  bodyHtml: string;
  hasExplicitBackground: boolean;
}

/**
 * Checks whether sanitized email HTML has any visible text or media elements.
 */
export function hasVisibleHTMLContent(htmlOrDoc: string | SanitizedEmailDocument): boolean {
  const html = typeof htmlOrDoc === 'string' ? htmlOrDoc : htmlOrDoc.bodyHtml;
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
   * Any remote URL present here is rewritten to load from local storage.
   */
  resolvedMap?: Record<string, string>;
  /**
   * Remote http(s) URLs explicitly allowed by whitelist or "Show once".
   * If a URL is in allowedUrls but not yet cached locally (e.g. still downloading
   * or server cannot reach that CDN), the browser loads it directly with no-referrer
   * instead of falsely displaying "[远程图片已拦截]".
   */
  allowedUrls?: string[] | Set<string>;
  /** Optional legacy boolean fallback to allow direct remote loading when not cached. */
  allowDirectFallback?: boolean;
}

function toAbsoluteLocalApiUrl(rawPath: string): string {
  const trimmed = (rawPath || '').trim();
  if (!trimmed.startsWith('/api/')) return trimmed;
  if (typeof window === 'undefined' || !window.location?.origin) return trimmed;
  try {
    return new URL(trimmed, window.location.origin).toString();
  } catch {
    return trimmed;
  }
}

function rewriteCssUrls(
  css: string,
  resolvedMap: Record<string, string>,
  allowedSet: Set<string>,
  allowDirectFallback: boolean
): string {
  let out = css.replace(CSS_IMPORT_PATTERN, '');
  if (REMOTE_CSS_URL_PATTERN.test(out)) {
    out = out.replace(REMOTE_CSS_URL_GLOBAL, (full, g1, g2, g3) => {
      const raw = (g1 || g2 || g3 || '').trim();
      const localUrl = resolvedMap[raw];
      if (localUrl) {
        return `url("${localUrl.replace(/"/g, '%22')}")`;
      }
      if (allowDirectFallback || allowedSet.has(raw)) {
        return full;
      }
      return 'none';
    });
  }
  out = out.replace(LOCAL_API_CSS_URL_GLOBAL, (_full, g1, g2, g3) => {
    const raw = (g1 || g2 || g3 || '').trim();
    const abs = toAbsoluteLocalApiUrl(raw);
    return `url("${abs.replace(/"/g, '%22')}")`;
  });
  return out;
}

function rewriteImageResourceUrl(
  raw: string,
  resolvedMap: Record<string, string>,
  allowedSet: Set<string>,
  allowDirectFallback: boolean
): { url: string; blocked: boolean } {
  const trimmed = (raw || '').trim();
  if (!trimmed) return { url: '', blocked: false };
  if (/^https?:\/\//i.test(trimmed)) {
    const localUrl = resolvedMap[trimmed];
    if (localUrl) return { url: localUrl, blocked: false };
    if (allowDirectFallback || allowedSet.has(trimmed)) return { url: trimmed, blocked: false };
    return { url: '', blocked: true };
  }
  if (trimmed.startsWith('/api/')) {
    return { url: toAbsoluteLocalApiUrl(trimmed), blocked: false };
  }
  if (/^data:image\/(png|jpe?g|gif|webp|bmp|avif);base64,/i.test(trimmed)) {
    return { url: trimmed, blocked: false };
  }
  return { url: '', blocked: false };
}

const PRESERVED_BODY_ATTRS = ['style', 'background', 'bgcolor', 'text', 'link', 'class', 'dir', 'lang'];

/**
 * Sanitizes untrusted email HTML into a structured document preserving <head><style>,
 * <body background/bgcolor/style>, inline cid: images (resolved to absolute signed URLs),
 * and whitelisted remote images (rewritten to locally cached URLs).
 */
export async function sanitizeEmailDocument(
  rawHtml: string,
  options: boolean | SanitizeRemoteOptions = false
): Promise<SanitizedEmailDocument> {
  if (!rawHtml || !rawHtml.trim()) {
    return { headStyles: [], bodyAttrs: {}, bodyHtml: '', hasExplicitBackground: false };
  }

  const opts: SanitizeRemoteOptions =
    typeof options === 'boolean' ? { allowDirectFallback: options } : options || {};
  const resolvedMap = opts.resolvedMap || {};
  const allowedSet =
    opts.allowedUrls instanceof Set
      ? opts.allowedUrls
      : new Set<string>(opts.allowedUrls || []);
  const allowDirectFallback = Boolean(opts.allowDirectFallback);

  const DOMPurify = await loadDOMPurify();
  const cleaned = DOMPurify.sanitize(rawHtml, {
    USE_PROFILES: { html: true },
    WHOLE_DOCUMENT: true,
    KEEP_CONTENT: true,
    ADD_TAGS: ['style', 'center', 'font', 'big', 'tt'],
    ADD_ATTR: [
      'target',
      'background',
      'bgcolor',
      'color',
      'face',
      'size',
      'align',
      'valign',
      'cellpadding',
      'cellspacing',
      'border',
      'width',
      'height',
      'text',
      'link',
      'vlink',
      'alink',
      'dir',
      'lang',
      'class',
    ],
    FORBID_TAGS: [
      'script',
      'iframe',
      'object',
      'embed',
      'form',
      'input',
      'button',
      'textarea',
      'select',
      'meta',
      'base',
      'link',
      'applet',
    ],
    FORBID_ATTR: [
      'onerror',
      'onload',
      'onclick',
      'onmouseover',
      'onfocus',
      'onblur',
      'srcdoc',
      'formaction',
    ],
    ALLOW_DATA_ATTR: false,
  });

  const doc = new DOMParser().parseFromString(cleaned, 'text/html');

  // 1. Collect & sanitize <style> elements from <head>
  const headStyles: string[] = [];
  let hasExplicitBackground = false;

  const detectExplicitBgInCss = (css: string) => {
    if (/\bbackground(?:-image|-color)?\s*:/i.test(css) && /url\(/i.test(css)) {
      hasExplicitBackground = true;
    } else if (/\bbody\b[^{]*\{[^}]*\bbackground(?:-color|-image)?\s*:/i.test(css)) {
      hasExplicitBackground = true;
    }
  };

  doc.head?.querySelectorAll('style').forEach((styleEl) => {
    const css = rewriteCssUrls(styleEl.textContent || '', resolvedMap, allowedSet, allowDirectFallback).trim();
    if (css) {
      detectExplicitBgInCss(css);
      headStyles.push(css);
    }
  });

  const body = doc.body;
  if (!body) {
    return { headStyles, bodyAttrs: {}, bodyHtml: '', hasExplicitBackground };
  }

  // 2. Sanitize links, styles, images, and [background] inside body
  body.querySelectorAll('a').forEach((a) => {
    a.setAttribute('target', '_blank');
    a.setAttribute('rel', 'noopener noreferrer nofollow');
  });

  body.querySelectorAll('style').forEach((styleEl) => {
    const css = rewriteCssUrls(styleEl.textContent || '', resolvedMap, allowedSet, allowDirectFallback);
    detectExplicitBgInCss(css);
    styleEl.textContent = css;
  });

  body.querySelectorAll('img').forEach((img) => {
    const src = (img.getAttribute('src') || '').trim();
    if (/^https?:\/\//i.test(src)) {
      const res = rewriteImageResourceUrl(src, resolvedMap, allowedSet, allowDirectFallback);
      if (res.url) {
        img.setAttribute('src', res.url);
        img.setAttribute('referrerpolicy', 'no-referrer');
      } else if (res.blocked) {
        img.removeAttribute('src');
        img.setAttribute('alt', img.getAttribute('alt') || '[远程图片已拦截]');
        img.setAttribute('data-blocked-img', '1');
      }
    } else if (src.startsWith('/api/')) {
      img.setAttribute('src', toAbsoluteLocalApiUrl(src));
    }
  });

  body.querySelectorAll('[background]').forEach((el) => {
    const rawBg = (el.getAttribute('background') || '').trim();
    const res = rewriteImageResourceUrl(rawBg, resolvedMap, allowedSet, allowDirectFallback);
    if (res.url) {
      el.setAttribute('background', res.url);
      hasExplicitBackground = true;
    } else {
      el.removeAttribute('background');
    }
  });

  body.querySelectorAll('[style]').forEach((el) => {
    const style = el.getAttribute('style') || '';
    const updated = rewriteCssUrls(style, resolvedMap, allowedSet, allowDirectFallback);
    if (updated !== style) {
      el.setAttribute('style', updated);
    }
  });

  // 3. Extract & sanitize <body> attributes (stationery backgrounds, bgcolor, inline typography)
  const bodyAttrs: Record<string, string> = {};
  for (const attr of PRESERVED_BODY_ATTRS) {
    const val = body.getAttribute(attr);
    if (val === null || val === '') continue;
    if (attr === 'background') {
      const res = rewriteImageResourceUrl(val, resolvedMap, allowedSet, allowDirectFallback);
      if (res.url) {
        bodyAttrs.background = res.url;
        hasExplicitBackground = true;
      }
    } else if (attr === 'style') {
      const updated = rewriteCssUrls(val, resolvedMap, allowedSet, allowDirectFallback).trim();
      if (updated) {
        bodyAttrs.style = updated;
        if (/\bbackground(?:-color|-image)?\s*:/i.test(updated)) {
          hasExplicitBackground = true;
        }
      }
    } else {
      bodyAttrs[attr] = val;
      if (attr === 'bgcolor') {
        hasExplicitBackground = true;
      }
    }
  }

  // Mirror legacy <body background="..."> into inline CSS background-image so it always tiles cleanly
  if (bodyAttrs.background) {
    const bgDecl = `background-image: url("${bodyAttrs.background.replace(/"/g, '%22')}"); background-repeat: repeat;`;
    if (!bodyAttrs.style) {
      bodyAttrs.style = bgDecl;
    } else if (!/\bbackground-image\s*:/i.test(bodyAttrs.style)) {
      bodyAttrs.style = `${bgDecl} ${bodyAttrs.style}`;
    }
  }

  return {
    headStyles,
    bodyAttrs,
    bodyHtml: body.innerHTML,
    hasExplicitBackground,
  };
}

/** Backwards-compatible wrapper returning sanitized body HTML string. */
export async function sanitizeEmailHTML(
  rawHtml: string,
  options: boolean | SanitizeRemoteOptions = false
): Promise<string> {
  const doc = await sanitizeEmailDocument(rawHtml, options);
  return doc.bodyHtml;
}

function escapeHtmlAttr(v: string): string {
  return v
    .replace(/&/g, '&amp;')
    .replace(/"/g, '&quot;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;');
}

export function buildEmailIframeSrcDoc(
  sanitized: string | SanitizedEmailDocument,
  darkMode: boolean
): string {
  const doc: SanitizedEmailDocument =
    typeof sanitized === 'string'
      ? { headStyles: [], bodyAttrs: {}, bodyHtml: sanitized, hasExplicitBackground: false }
      : sanitized;

  // When an email brings its own stationery background / bgcolor (e.g. Foxmail/NetEase paper),
  // keep crisp dark ink on the email's paper background so text never becomes unreadable in dark mode.
  const useDarkPaper = darkMode && !doc.hasExplicitBackground;
  const bg = useDarkPaper ? '#161d29' : '#ffffff';
  const fg = useDarkPaper ? '#e6edf7' : '#1e293b';
  const link = useDarkPaper ? '#60a5fa' : '#0b6ef3';
  const border = useDarkPaper ? '#33435e' : '#cbd5e1';

  const emailStylesHtml = doc.headStyles
    .map((css) => `<style>${css.replace(/<\/style/gi, '<\\/style')}</style>`)
    .join('\n');

  const bodyAttrStr = Object.entries(doc.bodyAttrs)
    .map(([k, v]) => ` ${k}="${escapeHtmlAttr(v)}"`)
    .join('');

  return `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width, initial-scale=1" />
<meta name="referrer" content="no-referrer" />
<style>
  html {
    height: 100%;
    margin: 0;
    padding: 0;
  }
  body {
    min-height: 100%;
    margin: 0;
    padding: 18px 24px 32px 24px;
    box-sizing: border-box;
    background-color: ${bg};
    color: ${fg};
    font-family: "Inter", "PingFang SC", "Microsoft YaHei", -apple-system, BlinkMacSystemFont, sans-serif;
    font-size: 14px;
    line-height: 1.65;
    word-wrap: break-word;
    overflow-wrap: anywhere;
  }
  @media (max-width: 640px) {
    body {
      padding: 12px 14px 28px 14px;
    }
    body > table {
      width: 100% !important;
      max-width: 100% !important;
      table-layout: fixed;
    }
    td, th, p, div, span, a {
      overflow-wrap: anywhere;
      word-break: break-word;
    }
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
    background-color: rgba(148,163,184,0.08);
  }
  table { max-width: 100%; }
  pre, code {
    font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
    background-color: rgba(148,163,184,0.12);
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
${emailStylesHtml}
</head>
<body${bodyAttrStr}>${doc.bodyHtml}</body>
</html>`;
}
