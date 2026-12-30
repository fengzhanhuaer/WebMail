// Email HTML sanitization using native Sanitizer API when available,
// with code-split DOMPurify fallback per Modern Web Guidance.

let domPurifyPromise: Promise<typeof import('dompurify').default> | null = null;

function loadDOMPurify() {
  domPurifyPromise ??= import('dompurify').then((mod) => mod.default ?? (mod as any));
  return domPurifyPromise;
}

const REMOTE_IMG_PATTERN = /<img\b[^>]*\bsrc\s*=\s*["']?https?:\/\//i;
const REMOTE_CSS_URL_PATTERN = /url\(\s*["']?https?:\/\//i;

export function hasRemoteImages(html: string): boolean {
  if (!html) return false;
  return REMOTE_IMG_PATTERN.test(html) || REMOTE_CSS_URL_PATTERN.test(html);
}

/**
 * Sanitizes untrusted email HTML for safe rendering inside a sandboxed iframe.
 * Optionally strips external http(s) image URLs until the user clicks "Load remote images".
 */
export async function sanitizeEmailHTML(rawHtml: string, allowRemoteImages: boolean): Promise<string> {
  if (!rawHtml) return '';

  let cleaned: string;

  // Prefer native Document.parseHTML when available (strips scripts, event handlers, etc.)
  if (typeof Document !== 'undefined' && 'parseHTML' in Document) {
    const parsed = (Document as any).parseHTML(rawHtml) as Document;
    cleaned = parsed.body?.innerHTML ?? '';
  } else {
    const DOMPurify = await loadDOMPurify();
    cleaned = DOMPurify.sanitize(rawHtml, {
      USE_PROFILES: { html: true },
      FORBID_TAGS: ['script', 'iframe', 'object', 'embed', 'form', 'input', 'button', 'meta', 'base'],
      FORBID_ATTR: ['onerror', 'onload', 'onclick', 'onmouseover', 'srcdoc'],
      ALLOW_DATA_ATTR: false,
    });
  }

  // Parse sanitized fragment in an inert DOM to enforce link targets and optional remote-image blocking
  const template = document.createElement('template');
  template.innerHTML = cleaned;

  template.content.querySelectorAll('a').forEach((a) => {
    a.setAttribute('target', '_blank');
    a.setAttribute('rel', 'noopener noreferrer nofollow');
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
