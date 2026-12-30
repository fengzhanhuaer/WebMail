// Email HTML sanitization for untrusted email bodies rendered inside a strictly
// sandboxed iframe (without allow-scripts or allow-same-origin).
// Uses code-split DOMPurify with KEEP_CONTENT: true rather than the default
// Document.parseHTML() allowlist, because real-world emails (Outlook/Word/QQ/163/
// Resilio) frequently wrap bodies in <center>, <font>, or legacy tags whose text
// content gets completely deleted by the default Sanitizer API allowlist.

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
const CSS_IMPORT_PATTERN = /@import\s+[^;]+;?/gi;

export function hasRemoteImages(html: string): boolean {
  if (!html) return false;
  return REMOTE_IMG_PATTERN.test(html) || REMOTE_CSS_URL_PATTERN.test(html);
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

/**
 * Sanitizes untrusted email HTML for safe rendering inside a sandboxed iframe.
 * Preserves legacy email formatting (<center>, <font>, inline styles, <style>)
 * while stripping executable content and optionally blocking external http(s) images.
 */
export async function sanitizeEmailHTML(rawHtml: string, allowRemoteImages: boolean): Promise<string> {
  if (!rawHtml || !rawHtml.trim()) return '';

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

  // Parse sanitized fragment in an inert DOM to enforce link targets and optional remote-image blocking
  const template = document.createElement('template');
  template.innerHTML = cleaned;

  template.content.querySelectorAll('a').forEach((a) => {
    a.setAttribute('target', '_blank');
    a.setAttribute('rel', 'noopener noreferrer nofollow');
  });

  template.content.querySelectorAll('style').forEach((styleEl) => {
    let css = (styleEl.textContent || '').replace(CSS_IMPORT_PATTERN, '');
    if (!allowRemoteImages && REMOTE_CSS_URL_PATTERN.test(css)) {
      css = css.replace(/url\(\s*["']?https?:\/\/[^)]+\)/gi, 'none');
    }
    styleEl.textContent = css;
  });

  if (!allowRemoteImages) {
    template.content.querySelectorAll('img').forEach((img) => {
      const src = (img.getAttribute('src') || '').trim();
      if (/^https?:\/\//i.test(src)) {
        img.removeAttribute('src');
        img.setAttribute('alt', img.getAttribute('alt') || '[远程图片已拦截]');
        img.setAttribute('data-blocked-img', '1');
      }
    });
    template.content.querySelectorAll('[style]').forEach((el) => {
      const style = el.getAttribute('style') || '';
      if (REMOTE_CSS_URL_PATTERN.test(style)) {
        el.setAttribute('style', style.replace(/url\(\s*["']?https?:\/\/[^)]+\)/gi, 'none'));
      }
    });
  }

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
