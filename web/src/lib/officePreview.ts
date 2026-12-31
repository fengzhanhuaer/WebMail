// Client-side Office (Word .docx, Excel .xlsx/.xls/.csv, PowerPoint .pptx),
// PDF, Image, and Text attachment preview parsers.
// Heavy libraries (docx-preview, xlsx, jszip) are loaded via dynamic import()
// so initial WebMail bundle size stays unaffected.

export type PreviewKind =
  | 'docx'
  | 'excel'
  | 'pptx'
  | 'pdf'
  | 'image'
  | 'text'
  | 'legacy-office'
  | 'unsupported';

export function getFileExtension(filename: string): string {
  const clean = (filename || '').trim().toLowerCase();
  const dot = clean.lastIndexOf('.');
  if (dot < 0 || dot === clean.length - 1) return '';
  return clean.slice(dot + 1);
}

export function detectPreviewKind(filename: string, contentType = ''): PreviewKind {
  const ext = getFileExtension(filename);
  const ct = (contentType || '').toLowerCase();

  if (ext === 'docx' || ct.includes('wordprocessingml.document')) return 'docx';
  if (
    ext === 'xlsx' ||
    ext === 'xls' ||
    ext === 'xlsm' ||
    ext === 'xlsb' ||
    ext === 'ods' ||
    ext === 'csv' ||
    ct.includes('spreadsheetml') ||
    ct.includes('ms-excel')
  ) {
    return 'excel';
  }
  if (ext === 'pptx' || ct.includes('presentationml.presentation')) return 'pptx';
  if (ext === 'pdf' || ct === 'application/pdf') return 'pdf';
  if (
    ['png', 'jpg', 'jpeg', 'gif', 'webp', 'bmp', 'svg', 'avif', 'ico'].includes(ext) ||
    ct.startsWith('image/')
  ) {
    return 'image';
  }
  if (
    [
      'txt',
      'md',
      'markdown',
      'json',
      'xml',
      'yaml',
      'yml',
      'log',
      'ini',
      'conf',
      'cfg',
      'sql',
      'sh',
      'bash',
      'ps1',
      'py',
      'go',
      'js',
      'ts',
      'tsx',
      'jsx',
      'css',
      'html',
      'htm',
      'c',
      'cpp',
      'h',
      'java',
      'rs',
    ].includes(ext) ||
    ct.startsWith('text/')
  ) {
    return 'text';
  }
  if (['doc', 'ppt', 'wps', 'dps', 'et'].includes(ext) || ct === 'application/msword' || ct === 'application/vnd.ms-powerpoint') {
    return 'legacy-office';
  }
  return 'unsupported';
}

export function isAttachmentPreviewable(filename: string, contentType = ''): boolean {
  const kind = detectPreviewKind(filename, contentType);
  return kind !== 'unsupported';
}

export function previewBadgeMeta(filename: string, contentType = ''): {
  label: string;
  bg: string;
  color: string;
} {
  const kind = detectPreviewKind(filename, contentType);
  const ext = getFileExtension(filename);
  switch (kind) {
    case 'docx':
      return { label: 'W', bg: 'rgba(37, 99, 235, 0.14)', color: '#2563eb' };
    case 'excel':
      return { label: ext === 'csv' ? 'CSV' : 'X', bg: 'rgba(22, 163, 74, 0.14)', color: '#16a34a' };
    case 'pptx':
      return { label: 'P', bg: 'rgba(234, 88, 12, 0.14)', color: '#ea580c' };
    case 'pdf':
      return { label: 'PDF', bg: 'rgba(220, 38, 38, 0.14)', color: '#dc2626' };
    case 'image':
      return { label: '图', bg: 'rgba(147, 51, 234, 0.14)', color: '#9333ea' };
    case 'text':
      return { label: 'TXT', bg: 'rgba(71, 85, 105, 0.14)', color: '#475569' };
    case 'legacy-office':
      if (ext === 'doc' || ext === 'wps') return { label: 'W', bg: 'rgba(37, 99, 235, 0.14)', color: '#2563eb' };
      if (ext === 'ppt' || ext === 'dps') return { label: 'P', bg: 'rgba(234, 88, 12, 0.14)', color: '#ea580c' };
      return { label: 'X', bg: 'rgba(22, 163, 74, 0.14)', color: '#16a34a' };
    default:
      return { label: ext ? ext.slice(0, 4).toUpperCase() : '文件', bg: 'rgba(100, 116, 139, 0.14)', color: '#64748b' };
  }
}

/** Decodes UTF-8 text with automatic GB18030 fallback for Chinese CSV/TXT files. */
export function decodeTextBuffer(buf: ArrayBuffer): string {
  const bytes = new Uint8Array(buf);
  try {
    return new TextDecoder('utf-8', { fatal: true }).decode(bytes);
  } catch {
    try {
      return new TextDecoder('gb18030').decode(bytes);
    } catch {
      return new TextDecoder('utf-8').decode(bytes);
    }
  }
}

// ============================================================================
// 1. Word (.docx) Renderer via docx-preview (lazy loaded)
// ============================================================================

export async function renderDocxInto(buf: ArrayBuffer, container: HTMLElement): Promise<void> {
  const docx = await import('docx-preview');
  container.innerHTML = '';
  await docx.renderAsync(buf, container, undefined, {
    className: 'tw-docx',
    inWrapper: true,
    ignoreWidth: false,
    ignoreHeight: false,
    ignoreFonts: false,
    breakPages: true,
    useBase64URL: true,
    renderHeaders: true,
    renderFooters: true,
    renderFootnotes: true,
    renderEndnotes: true,
  });
}

// ============================================================================
// 2. Excel (.xlsx / .xls / .csv / .ods) Parser via SheetJS (lazy loaded)
// ============================================================================

export interface ParsedExcelCell {
  value: string;
  rowSpan: number;
  colSpan: number;
  hidden: boolean;
  isNumeric: boolean;
}

export interface ParsedExcelSheet {
  name: string;
  rows: ParsedExcelCell[][];
  colCount: number;
  totalRows: number;
  totalCols: number;
  truncated: boolean;
}

export interface ParsedExcelWorkbook {
  sheets: ParsedExcelSheet[];
}

const MAX_EXCEL_ROWS = 1500;
const MAX_EXCEL_COLS = 60;

export async function parseExcelWorkbook(buf: ArrayBuffer, filename: string): Promise<ParsedExcelWorkbook> {
  const XLSX = await import('xlsx');
  const ext = getFileExtension(filename);

  let wb: import('xlsx').WorkBook;
  if (ext === 'csv') {
    const text = decodeTextBuffer(buf);
    wb = XLSX.read(text, { type: 'string', cellDates: true });
  } else {
    wb = XLSX.read(buf, { type: 'array', cellDates: true });
  }

  const sheets: ParsedExcelSheet[] = [];

  for (const name of wb.SheetNames) {
    const ws = wb.Sheets[name];
    if (!ws) continue;

    const ref = ws['!ref'];
    if (!ref) {
      sheets.push({ name, rows: [], colCount: 0, totalRows: 0, totalCols: 0, truncated: false });
      continue;
    }

    const range = XLSX.utils.decode_range(ref);
    const totalRows = Math.max(0, range.e.r - range.s.r + 1);
    const totalCols = Math.max(0, range.e.c - range.s.c + 1);
    const maxR = Math.min(range.e.r, range.s.r + MAX_EXCEL_ROWS - 1);
    const maxC = Math.min(range.e.c, range.s.c + MAX_EXCEL_COLS - 1);
    const truncated = maxR < range.e.r || maxC < range.e.c;

    // Build merged-cell lookup
    const mergeStart = new Map<string, { rowSpan: number; colSpan: number }>();
    const mergeCovered = new Set<string>();
    for (const m of ws['!merges'] || []) {
      const r0 = Math.max(m.s.r, range.s.r);
      const c0 = Math.max(m.s.c, range.s.c);
      const r1 = Math.min(m.e.r, maxR);
      const c1 = Math.min(m.e.c, maxC);
      if (r0 > r1 || c0 > c1) continue;
      mergeStart.set(`${r0}:${c0}`, { rowSpan: r1 - r0 + 1, colSpan: c1 - c0 + 1 });
      for (let r = r0; r <= r1; r++) {
        for (let c = c0; c <= c1; c++) {
          if (r === r0 && c === c0) continue;
          mergeCovered.add(`${r}:${c}`);
        }
      }
    }

    const rows: ParsedExcelCell[][] = [];
    for (let r = range.s.r; r <= maxR; r++) {
      const rowCells: ParsedExcelCell[] = [];
      for (let c = range.s.c; c <= maxC; c++) {
        const key = `${r}:${c}`;
        if (mergeCovered.has(key)) {
          rowCells.push({ value: '', rowSpan: 1, colSpan: 1, hidden: true, isNumeric: false });
          continue;
        }
        const addr = XLSX.utils.encode_cell({ r, c });
        const cell = ws[addr];
        let text = '';
        let isNumeric = false;
        if (cell) {
          if (typeof cell.w === 'string' && cell.w !== '') {
            text = cell.w;
          } else if (cell.v instanceof Date) {
            text = cell.v.toLocaleDateString('zh-CN');
          } else if (cell.v !== undefined && cell.v !== null) {
            text = String(cell.v);
          }
          isNumeric = cell.t === 'n';
        }
        const span = mergeStart.get(key);
        rowCells.push({
          value: text,
          rowSpan: span?.rowSpan || 1,
          colSpan: span?.colSpan || 1,
          hidden: false,
          isNumeric,
        });
      }
      rows.push(rowCells);
    }

    // Trim trailing completely empty rows for cleaner viewing
    while (rows.length > 0 && rows[rows.length - 1].every((cell) => cell.hidden || cell.value.trim() === '')) {
      rows.pop();
    }

    sheets.push({
      name,
      rows,
      colCount: maxC - range.s.c + 1,
      totalRows,
      totalCols,
      truncated,
    });
  }

  return { sheets };
}

export function excelColName(index: number): string {
  let n = index + 1;
  let out = '';
  while (n > 0) {
    const rem = (n - 1) % 26;
    out = String.fromCharCode(65 + rem) + out;
    n = Math.floor((n - 1) / 26);
  }
  return out;
}

// ============================================================================
// 3. PowerPoint (.pptx) Slide Parser via JSZip (lazy loaded)
// ============================================================================

export interface PptxTextRun {
  text: string;
  bold?: boolean;
  italic?: boolean;
  fontSizePt?: number;
  color?: string;
}

export interface PptxParagraph {
  runs: PptxTextRun[];
  align?: 'left' | 'center' | 'right';
  bullet?: boolean;
}

export interface PptxBox {
  xPct: number;
  yPct: number;
  wPct: number;
  hPct: number;
}

export type PptxElement =
  | { kind: 'text'; box: PptxBox; paragraphs: PptxParagraph[]; fillColor?: string }
  | { kind: 'image'; box: PptxBox; src: string }
  | { kind: 'table'; box: PptxBox; rows: string[][] };

export interface ParsedPptxSlide {
  index: number;
  title: string;
  bgColor?: string;
  elements: PptxElement[];
  notes: string;
}

export interface ParsedPptxDeck {
  widthPx: number;
  heightPx: number;
  aspectRatio: number;
  slides: ParsedPptxSlide[];
}

function firstByLocalName(root: Document | Element, local: string): Element | null {
  const list = root.getElementsByTagName('*');
  for (let i = 0; i < list.length; i++) {
    if (list[i].localName === local) return list[i];
  }
  return null;
}

function allByLocalName(root: Document | Element, local: string): Element[] {
  const out: Element[] = [];
  const list = root.getElementsByTagName('*');
  for (let i = 0; i < list.length; i++) {
    if (list[i].localName === local) out.push(list[i]);
  }
  return out;
}

function directChildrenByLocalName(el: Element, local: string): Element[] {
  const out: Element[] = [];
  for (let i = 0; i < el.children.length; i++) {
    if (el.children[i].localName === local) out.push(el.children[i]);
  }
  return out;
}

function extractSrgbColor(el: Element | null): string | undefined {
  if (!el) return undefined;
  const srgb = firstByLocalName(el, 'srgbClr');
  const val = srgb?.getAttribute('val');
  if (val && /^[0-9a-fA-F]{6}$/.test(val)) {
    return `#${val}`;
  }
  return undefined;
}

function extractXfrmBox(container: Element, slideW: number, slideH: number): PptxBox | null {
  const xfrm = firstByLocalName(container, 'xfrm');
  if (!xfrm) return null;
  const off = firstByLocalName(xfrm, 'off');
  const ext = firstByLocalName(xfrm, 'ext');
  if (!off || !ext) return null;
  const x = Number(off.getAttribute('x') || 0);
  const y = Number(off.getAttribute('y') || 0);
  const cx = Number(ext.getAttribute('cx') || 0);
  const cy = Number(ext.getAttribute('cy') || 0);
  if (cx <= 0 || cy <= 0) return null;
  return {
    xPct: Math.max(0, Math.min(100, (x / slideW) * 100)),
    yPct: Math.max(0, Math.min(100, (y / slideH) * 100)),
    wPct: Math.max(2, Math.min(100, (cx / slideW) * 100)),
    hPct: Math.max(2, Math.min(100, (cy / slideH) * 100)),
  };
}

function resolveZipTarget(baseDir: string, target: string): string {
  const parts = (baseDir + '/' + target).split('/');
  const stack: string[] = [];
  for (const part of parts) {
    if (!part || part === '.') continue;
    if (part === '..') {
      stack.pop();
    } else {
      stack.push(part);
    }
  }
  return stack.join('/');
}

function guessMimeFromPath(p: string): string {
  const ext = getFileExtension(p);
  switch (ext) {
    case 'png':
      return 'image/png';
    case 'jpg':
    case 'jpeg':
      return 'image/jpeg';
    case 'gif':
      return 'image/gif';
    case 'webp':
      return 'image/webp';
    case 'svg':
      return 'image/svg+xml';
    case 'bmp':
      return 'image/bmp';
    default:
      return 'image/png';
  }
}

export async function parsePptxDeck(buf: ArrayBuffer): Promise<ParsedPptxDeck> {
  const JSZipMod = await import('jszip');
  const JSZip = (JSZipMod.default ?? JSZipMod) as any;
  const zip = await JSZip.loadAsync(buf);

  const parser = new DOMParser();
  const readXml = async (path: string): Promise<Document | null> => {
    const f = zip.file(path);
    if (!f) return null;
    const text = await f.async('string');
    return parser.parseFromString(text, 'application/xml');
  };

  // Default 16:9 widescreen slide size in EMUs (914400 EMU = 1 inch = 96px)
  let slideW = 12192000;
  let slideH = 6858000;
  let slidePaths: string[] = [];

  const presDoc = await readXml('ppt/presentation.xml');
  const presRelsDoc = await readXml('ppt/_rels/presentation.xml.rels');

  if (presDoc) {
    const sldSz = firstByLocalName(presDoc, 'sldSz');
    if (sldSz) {
      const cx = Number(sldSz.getAttribute('cx') || 0);
      const cy = Number(sldSz.getAttribute('cy') || 0);
      if (cx > 0 && cy > 0) {
        slideW = cx;
        slideH = cy;
      }
    }

    const relMap = new Map<string, string>();
    if (presRelsDoc) {
      for (const rel of allByLocalName(presRelsDoc, 'Relationship')) {
        const id = rel.getAttribute('Id') || '';
        const target = rel.getAttribute('Target') || '';
        if (id && target) relMap.set(id, resolveZipTarget('ppt', target));
      }
    }

    for (const sldId of allByLocalName(presDoc, 'sldId')) {
      const rId =
        sldId.getAttribute('r:id') ||
        sldId.getAttributeNS('http://schemas.openxmlformats.org/officeDocument/2006/relationships', 'id') ||
        '';
      const targetPath = relMap.get(rId);
      if (targetPath && zip.file(targetPath)) {
        slidePaths.push(targetPath);
      }
    }
  }

  // Fallback: discover ppt/slides/slide*.xml sorted numerically
  if (slidePaths.length === 0) {
    slidePaths = Object.keys(zip.files)
      .filter((k) => /^ppt\/slides\/slide\d+\.xml$/i.test(k))
      .sort((a, b) => {
        const na = Number(a.match(/slide(\d+)\.xml$/i)?.[1] || 0);
        const nb = Number(b.match(/slide(\d+)\.xml$/i)?.[1] || 0);
        return na - nb;
      });
  }

  const mediaCache = new Map<string, string>();
  const loadMediaDataUrl = async (zipPath: string): Promise<string> => {
    if (mediaCache.has(zipPath)) return mediaCache.get(zipPath)!;
    const f = zip.file(zipPath);
    if (!f) return '';
    const b64 = await f.async('base64');
    const url = `data:${guessMimeFromPath(zipPath)};base64,${b64}`;
    mediaCache.set(zipPath, url);
    return url;
  };

  const slides: ParsedPptxSlide[] = [];

  for (let i = 0; i < slidePaths.length; i++) {
    const sPath = slidePaths[i];
    const sDoc = await readXml(sPath);
    if (!sDoc) continue;

    // Parse slide relationships for embedded images & speaker notes
    const sDir = sPath.slice(0, sPath.lastIndexOf('/'));
    const sFile = sPath.slice(sPath.lastIndexOf('/') + 1);
    const relDoc = await readXml(`${sDir}/_rels/${sFile}.rels`);
    const relMap = new Map<string, { target: string; type: string }>();
    let notesPath = '';
    if (relDoc) {
      for (const rel of allByLocalName(relDoc, 'Relationship')) {
        const id = rel.getAttribute('Id') || '';
        const target = rel.getAttribute('Target') || '';
        const type = rel.getAttribute('Type') || '';
        if (!id || !target) continue;
        const resolved = resolveZipTarget(sDir, target);
        relMap.set(id, { target: resolved, type });
        if (type.toLowerCase().includes('notesslide')) {
          notesPath = resolved;
        }
      }
    }

    // Background color
    let bgColor: string | undefined;
    const bgEl = firstByLocalName(sDoc, 'bg');
    if (bgEl) {
      bgColor = extractSrgbColor(bgEl);
    }

    const elements: PptxElement[] = [];
    let title = '';

    const spTree = firstByLocalName(sDoc, 'spTree');
    const walkContainer = async (parent: Element) => {
      for (let idx = 0; idx < parent.children.length; idx++) {
        const child = parent.children[idx];
        const tag = child.localName;

        if (tag === 'grpSp') {
          await walkContainer(child);
          continue;
        }

        if (tag === 'sp') {
          const txBody = firstByLocalName(child, 'txBody');
          if (!txBody) continue;
          const paragraphs: PptxParagraph[] = [];
          for (const pEl of directChildrenByLocalName(txBody, 'p')) {
            const pPr = firstByLocalName(pEl, 'pPr');
            const algn = pPr?.getAttribute('algn');
            const align: 'left' | 'center' | 'right' | undefined =
              algn === 'ctr' ? 'center' : algn === 'r' ? 'right' : algn === 'l' ? 'left' : undefined;
            const hasBullet = Boolean(
              pPr && (firstByLocalName(pPr, 'buChar') || firstByLocalName(pPr, 'buAutoNum')) && !firstByLocalName(pPr, 'buNone')
            );
            const runs: PptxTextRun[] = [];
            for (const rEl of directChildrenByLocalName(pEl, 'r')) {
              const tEl = firstByLocalName(rEl, 't');
              const text = tEl?.textContent || '';
              if (!text) continue;
              const rPr = firstByLocalName(rEl, 'rPr');
              const szAttr = Number(rPr?.getAttribute('sz') || 0);
              runs.push({
                text,
                bold: rPr?.getAttribute('b') === '1',
                italic: rPr?.getAttribute('i') === '1',
                fontSizePt: szAttr > 0 ? Math.round(szAttr / 100) : undefined,
                color: extractSrgbColor(rPr),
              });
            }
            if (runs.length > 0) {
              paragraphs.push({ runs, align, bullet: hasBullet });
            }
          }
          if (paragraphs.length === 0) continue;

          if (!title) {
            const joined = paragraphs[0].runs.map((r) => r.text).join('').trim();
            if (joined) title = joined.slice(0, 60);
          }

          const spPr = firstByLocalName(child, 'spPr');
          const box = extractXfrmBox(spPr || child, slideW, slideH) || {
            xPct: 6,
            yPct: Math.min(82, 8 + elements.length * 16),
            wPct: 88,
            hPct: 16,
          };
          const solidFill = spPr ? directChildrenByLocalName(spPr, 'solidFill')[0] : null;
          elements.push({
            kind: 'text',
            box,
            paragraphs,
            fillColor: extractSrgbColor(solidFill || null),
          });
        } else if (tag === 'pic') {
          const blip = firstByLocalName(child, 'blip');
          const embedId =
            blip?.getAttribute('r:embed') ||
            blip?.getAttributeNS('http://schemas.openxmlformats.org/officeDocument/2006/relationships', 'embed') ||
            '';
          const relInfo = relMap.get(embedId);
          if (!relInfo) continue;
          const src = await loadMediaDataUrl(relInfo.target);
          if (!src) continue;
          const box = extractXfrmBox(child, slideW, slideH) || { xPct: 10, yPct: 15, wPct: 80, hPct: 65 };
          elements.push({ kind: 'image', box, src });
        } else if (tag === 'graphicFrame') {
          const tbl = firstByLocalName(child, 'tbl');
          if (!tbl) continue;
          const rows: string[][] = [];
          for (const tr of directChildrenByLocalName(tbl, 'tr')) {
            const cells: string[] = [];
            for (const tc of directChildrenByLocalName(tr, 'tc')) {
              const tNodes = allByLocalName(tc, 't');
              cells.push(tNodes.map((t) => t.textContent || '').join(''));
            }
            if (cells.length > 0) rows.push(cells);
          }
          if (rows.length === 0) continue;
          const box = extractXfrmBox(child, slideW, slideH) || { xPct: 5, yPct: 18, wPct: 90, hPct: 65 };
          elements.push({ kind: 'table', box, rows });
        }
      }
    };

    if (spTree) {
      await walkContainer(spTree);
    }

    let notes = '';
    if (notesPath) {
      const nDoc = await readXml(notesPath);
      if (nDoc) {
        const noteText = allByLocalName(nDoc, 't')
          .map((t) => t.textContent || '')
          .join(' ')
          .replace(/\s+/g, ' ')
          .trim();
        if (noteText && !/^\d+$/.test(noteText)) {
          notes = noteText;
        }
      }
    }

    slides.push({
      index: i + 1,
      title: title || `幻灯片 ${i + 1}`,
      bgColor,
      elements,
      notes,
    });
  }

  return {
    widthPx: Math.round(slideW / 9525),
    heightPx: Math.round(slideH / 9525),
    aspectRatio: slideW / slideH,
    slides,
  };
}
