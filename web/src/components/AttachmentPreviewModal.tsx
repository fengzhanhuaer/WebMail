import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  AlertCircle,
  Check,
  ChevronLeft,
  ChevronRight,
  Copy,
  Download,
  ExternalLink,
  FileText,
  Loader2,
  Maximize2,
  Minimize2,
  Search,
  ZoomIn,
  ZoomOut,
} from 'lucide-react';
import type { Attachment } from '../types/mail';
import { formatBytes } from '../lib/format';
import {
  decodeTextBuffer,
  detectPreviewKind,
  excelColName,
  parseExcelWorkbook,
  parsePptxDeck,
  previewBadgeMeta,
  renderDocxInto,
  type ParsedExcelWorkbook,
  type ParsedPptxDeck,
} from '../lib/officePreview';
import { ModalDialog } from './ModalDialog';

interface AttachmentPreviewModalProps {
  attachment: Attachment | null;
  onClose: () => void;
}

export const AttachmentPreviewModal: React.FC<AttachmentPreviewModalProps> = ({
  attachment,
  onClose,
}) => {
  const [maximized, setMaximized] = useState(false);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');

  // Type-specific preview states
  const [docxBuffer, setDocxBuffer] = useState<ArrayBuffer | null>(null);
  const [excelWorkbook, setExcelWorkbook] = useState<ParsedExcelWorkbook | null>(null);
  const [activeSheetIdx, setActiveSheetIdx] = useState(0);
  const [sheetSearch, setSheetSearch] = useState('');
  const [pptxDeck, setPptxDeck] = useState<ParsedPptxDeck | null>(null);
  const [activeSlideIdx, setActiveSlideIdx] = useState(0);
  const [textContent, setTextContent] = useState('');
  const [copiedText, setCopiedText] = useState(false);
  const [zoom, setZoom] = useState(100);

  const docxHostRef = useRef<HTMLDivElement>(null);

  const kind = useMemo(
    () => (attachment ? detectPreviewKind(attachment.filename, attachment.contentType) : 'unsupported'),
    [attachment]
  );

  const badge = useMemo(
    () => (attachment ? previewBadgeMeta(attachment.filename, attachment.contentType) : null),
    [attachment]
  );

  // Load attachment bytes & parse whenever a new attachment is opened
  useEffect(() => {
    if (!attachment) return;
    setError('');
    setDocxBuffer(null);
    setExcelWorkbook(null);
    setActiveSheetIdx(0);
    setSheetSearch('');
    setPptxDeck(null);
    setActiveSlideIdx(0);
    setTextContent('');
    setCopiedText(false);
    setZoom(100);

    if (kind === 'pdf' || kind === 'image' || kind === 'legacy-office' || kind === 'unsupported') {
      setLoading(false);
      return;
    }

    let cancelled = false;
    setLoading(true);

    fetch(`/api/attachments/${attachment.id}`, { credentials: 'same-origin' })
      .then(async (resp) => {
        if (!resp.ok) {
          throw new Error(`加载附件失败 (HTTP ${resp.status})`);
        }
        return resp.arrayBuffer();
      })
      .then(async (buf) => {
        if (cancelled) return;
        if (kind === 'docx') {
          setDocxBuffer(buf);
        } else if (kind === 'excel') {
          const wb = await parseExcelWorkbook(buf, attachment.filename);
          if (!cancelled) setExcelWorkbook(wb);
        } else if (kind === 'pptx') {
          const deck = await parsePptxDeck(buf);
          if (!cancelled) setPptxDeck(deck);
        } else if (kind === 'text') {
          const txt = decodeTextBuffer(buf);
          if (!cancelled) setTextContent(txt);
        }
      })
      .catch((err: any) => {
        if (!cancelled) {
          setError(err?.message || '解析该文档失败，请尝试下载到本地查看。');
        }
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });

    return () => {
      cancelled = true;
    };
  }, [attachment?.id, kind]);

  // Render Word .docx buffer into mounted DOM host
  useEffect(() => {
    if (kind !== 'docx' || !docxBuffer || !docxHostRef.current) return;
    let cancelled = false;
    renderDocxInto(docxBuffer, docxHostRef.current).catch((err: any) => {
      if (!cancelled) {
        setError(err?.message || 'Word 文档渲染失败，请点击右上角下载查看。');
      }
    });
    return () => {
      cancelled = true;
    };
  }, [kind, docxBuffer]);

  // Keyboard navigation for PowerPoint slides (ArrowLeft / ArrowRight)
  useEffect(() => {
    if (!attachment || kind !== 'pptx' || !pptxDeck || pptxDeck.slides.length <= 1) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'ArrowRight' || e.key === 'PageDown') {
        e.preventDefault();
        setActiveSlideIdx((i) => Math.min(pptxDeck.slides.length - 1, i + 1));
      } else if (e.key === 'ArrowLeft' || e.key === 'PageUp') {
        e.preventDefault();
        setActiveSlideIdx((i) => Math.max(0, i - 1));
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [attachment, kind, pptxDeck]);

  if (!attachment) return null;

  const downloadUrl = `/api/attachments/${attachment.id}`;
  const inlineUrl = `/api/attachments/${attachment.id}?inline=1`;
  const activeSheet = excelWorkbook?.sheets[activeSheetIdx] || null;
  const activeSlide = pptxDeck?.slides[activeSlideIdx] || null;
  const normalizedQuery = sheetSearch.trim().toLowerCase();

  return (
    <ModalDialog
      open={Boolean(attachment)}
      onClose={onClose}
      title={attachment.filename}
      subtitle={`${formatBytes(attachment.sizeBytes)} · ${attachment.contentType || '附件预览'}`}
      widthClass={maximized ? 'w-[min(1440px,98vw)]' : 'w-[min(1060px,95vw)]'}
      headerExtra={
        <div className="flex items-center gap-1.5 mr-1">
          {badge && (
            <span
              className="px-2 py-0.5 rounded-md text-[11px] font-bold"
              style={{ background: badge.bg, color: badge.color }}
            >
              {badge.label}
            </span>
          )}
          {(kind === 'docx' || kind === 'image') && !loading && !error && (
            <div
              className="inline-flex items-center gap-0.5 px-1 py-0.5 rounded-lg border text-xs"
              style={{ borderColor: 'var(--border-subtle)', background: 'var(--bg-app)' }}
            >
              <button
                type="button"
                title="缩小"
                onClick={() => setZoom((z) => Math.max(50, z - 15))}
                className="p-1 rounded hover:bg-black/10 dark:hover:bg-white/10 cursor-pointer"
                style={{ color: 'var(--text-secondary)' }}
              >
                <ZoomOut size={13} />
              </button>
              <button
                type="button"
                title="重置缩放"
                onClick={() => setZoom(100)}
                className="px-1.5 text-[11px] font-mono cursor-pointer"
                style={{ color: 'var(--text-primary)' }}
              >
                {zoom}%
              </button>
              <button
                type="button"
                title="放大"
                onClick={() => setZoom((z) => Math.min(200, z + 15))}
                className="p-1 rounded hover:bg-black/10 dark:hover:bg-white/10 cursor-pointer"
                style={{ color: 'var(--text-secondary)' }}
              >
                <ZoomIn size={13} />
              </button>
            </div>
          )}
          {kind === 'pdf' && (
            <a
              href={inlineUrl}
              target="_blank"
              rel="noopener noreferrer"
              title="在新标签页打开 PDF"
              className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg text-xs font-medium border hover:bg-black/5 dark:hover:bg-white/5"
              style={{ borderColor: 'var(--border-strong)', color: 'var(--text-primary)' }}
            >
              <ExternalLink size={13} />
              <span className="hidden sm:inline">新窗口</span>
            </a>
          )}
          <a
            href={downloadUrl}
            download={attachment.filename}
            className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg text-xs font-semibold text-white"
            style={{ background: 'var(--accent)' }}
          >
            <Download size={13} />
            <span>下载</span>
          </a>
          <button
            type="button"
            onClick={() => setMaximized((v) => !v)}
            title={maximized ? '还原大小' : '全屏预览'}
            aria-label={maximized ? '还原大小' : '全屏预览'}
            className="p-1.5 rounded-lg transition-colors cursor-pointer hover:bg-black/10 dark:hover:bg-white/10"
            style={{ color: 'var(--text-secondary)' }}
          >
            {maximized ? <Minimize2 size={16} /> : <Maximize2 size={16} />}
          </button>
        </div>
      }
    >
      <div
        className={`flex flex-col ${maximized ? 'h-[82vh]' : 'h-[74vh]'}`}
        style={{ background: 'var(--bg-app)' }}
      >
        {/* Loading State */}
        {loading && (
          <div className="flex-1 flex flex-col items-center justify-center gap-2.5 text-xs" style={{ color: 'var(--text-muted)' }}>
            <Loader2 size={24} className="animate-spin" style={{ color: 'var(--accent)' }} />
            <span>正在本地解析文档并渲染预览…</span>
          </div>
        )}

        {/* Error State */}
        {!loading && error && (
          <div className="flex-1 flex flex-col items-center justify-center p-8 text-center gap-3">
            <AlertCircle size={32} className="text-red-500" />
            <div className="text-sm font-semibold">无法在线预览此文档</div>
            <div className="text-xs max-w-md" style={{ color: 'var(--text-muted)' }}>
              {error}
            </div>
            <a
              href={downloadUrl}
              download={attachment.filename}
              className="inline-flex items-center gap-1.5 px-4 py-2 rounded-lg text-xs font-semibold text-white mt-1"
              style={{ background: 'var(--accent)' }}
            >
              <Download size={14} />
              <span>下载到本地查看</span>
            </a>
          </div>
        )}

        {/* 1. Word (.docx) Preview */}
        {!loading && !error && kind === 'docx' && (
          <div className="flex-1 overflow-auto p-4 sm:p-6">
            <div
              style={{
                transform: zoom !== 100 ? `scale(${zoom / 100})` : undefined,
                transformOrigin: 'top center',
              }}
            >
              <div ref={docxHostRef} className="tw-docx-host" />
            </div>
          </div>
        )}

        {/* 2. Excel (.xlsx / .xls / .csv / .ods) Preview */}
        {!loading && !error && kind === 'excel' && excelWorkbook && (
          <div className="flex-1 flex flex-col min-h-0">
            {/* Sheet Toolbar */}
            <div
              className="px-4 py-2 border-b flex items-center justify-between gap-3 flex-wrap shrink-0"
              style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-subtle)' }}
            >
              <div className="flex items-center gap-2 text-xs" style={{ color: 'var(--text-secondary)' }}>
                {activeSheet ? (
                  <>
                    <span>
                      共 <strong>{activeSheet.totalRows}</strong> 行 × <strong>{activeSheet.totalCols}</strong> 列
                    </span>
                    {activeSheet.truncated && (
                      <span className="px-2 py-0.5 rounded-full bg-amber-500/15 text-amber-600 dark:text-amber-400 text-[11px]">
                        表格较大，仅预览前 1500 行 × 60 列（下载可查看全部）
                      </span>
                    )}
                  </>
                ) : (
                  <span>空工作簿</span>
                )}
              </div>

              <div className="relative w-56 max-w-full">
                <Search
                  size={13}
                  className="absolute left-2.5 top-1/2 -translate-y-1/2 pointer-events-none"
                  style={{ color: 'var(--text-muted)' }}
                />
                <input
                  type="text"
                  value={sheetSearch}
                  onChange={(e) => setSheetSearch(e.target.value)}
                  placeholder="在当前工作表中查找…"
                  className="w-full pl-8 pr-2.5 py-1 rounded-lg border text-xs outline-none focus:ring-2 focus:ring-blue-500/30"
                  style={{
                    background: 'var(--bg-app)',
                    borderColor: 'var(--border-subtle)',
                    color: 'var(--text-primary)',
                  }}
                />
              </div>
            </div>

            {/* Table Grid */}
            <div className="flex-1 overflow-auto" style={{ background: 'var(--bg-surface)' }}>
              {!activeSheet || activeSheet.rows.length === 0 ? (
                <div className="h-full flex items-center justify-center text-xs" style={{ color: 'var(--text-muted)' }}>
                  此工作表为空
                </div>
              ) : (
                <table className="border-collapse text-xs min-w-full">
                  <thead>
                    <tr>
                      <th
                        className="sticky top-0 left-0 z-20 px-2 py-1.5 border text-center font-mono text-[11px] select-none w-10"
                        style={{
                          background: 'var(--bg-sidebar)',
                          borderColor: 'var(--border-subtle)',
                          color: 'var(--text-muted)',
                        }}
                      >
                        #
                      </th>
                      {Array.from({ length: activeSheet.colCount }).map((_, cIdx) => (
                        <th
                          key={cIdx}
                          className="sticky top-0 z-10 px-3 py-1.5 border text-center font-mono text-[11px] font-semibold select-none whitespace-nowrap"
                          style={{
                            background: 'var(--bg-sidebar)',
                            borderColor: 'var(--border-subtle)',
                            color: 'var(--text-secondary)',
                          }}
                        >
                          {excelColName(cIdx)}
                        </th>
                      ))}
                    </tr>
                  </thead>
                  <tbody>
                    {activeSheet.rows.map((row, rIdx) => (
                      <tr
                        key={rIdx}
                        className={rIdx === 0 ? 'font-semibold' : 'hover:bg-blue-500/5'}
                        style={{
                          background: rIdx === 0 ? 'var(--bg-app)' : undefined,
                        }}
                      >
                        <td
                          className="sticky left-0 z-10 px-2 py-1 border text-center font-mono text-[11px] select-none"
                          style={{
                            background: 'var(--bg-sidebar)',
                            borderColor: 'var(--border-subtle)',
                            color: 'var(--text-muted)',
                          }}
                        >
                          {rIdx + 1}
                        </td>
                        {row.map((cell, cIdx) => {
                          if (cell.hidden) return null;
                          const matched =
                            normalizedQuery !== '' &&
                            cell.value.toLowerCase().includes(normalizedQuery);
                          return (
                            <td
                              key={cIdx}
                              rowSpan={cell.rowSpan > 1 ? cell.rowSpan : undefined}
                              colSpan={cell.colSpan > 1 ? cell.colSpan : undefined}
                              className={`px-2.5 py-1.5 border align-top whitespace-pre-wrap break-words max-w-[360px] ${
                                cell.isNumeric ? 'text-right tabular-nums' : 'text-left'
                              }`}
                              style={{
                                borderColor: 'var(--border-subtle)',
                                color: 'var(--text-primary)',
                                background: matched ? 'rgba(250, 204, 21, 0.32)' : undefined,
                              }}
                            >
                              {cell.value}
                            </td>
                          );
                        })}
                      </tr>
                    ))}
                  </tbody>
                </table>
              )}
            </div>

            {/* Excel Bottom Sheet Tabs */}
            {excelWorkbook.sheets.length > 0 && (
              <div
                className="px-3 py-1.5 border-t flex items-center gap-1 overflow-x-auto shrink-0"
                style={{ background: 'var(--bg-app)', borderColor: 'var(--border-subtle)' }}
              >
                {excelWorkbook.sheets.map((sh, idx) => (
                  <button
                    key={`${sh.name}-${idx}`}
                    type="button"
                    onClick={() => setActiveSheetIdx(idx)}
                    className="px-3 py-1 rounded-md text-xs font-medium whitespace-nowrap cursor-pointer border transition-colors"
                    style={{
                      background: idx === activeSheetIdx ? 'var(--bg-surface)' : 'transparent',
                      borderColor: idx === activeSheetIdx ? 'var(--accent)' : 'transparent',
                      color: idx === activeSheetIdx ? 'var(--accent)' : 'var(--text-secondary)',
                    }}
                  >
                    {sh.name}
                  </button>
                ))}
              </div>
            )}
          </div>
        )}

        {/* 3. PowerPoint (.pptx) Slide Deck Preview */}
        {!loading && !error && kind === 'pptx' && pptxDeck && (
          <div className="flex-1 flex min-h-0">
            {/* Slide Outline Sidebar */}
            <div
              className="w-44 sm:w-52 border-r overflow-y-auto p-2 space-y-1.5 shrink-0 hidden sm:block"
              style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-subtle)' }}
            >
              {pptxDeck.slides.map((sl, idx) => (
                <button
                  key={sl.index}
                  type="button"
                  onClick={() => setActiveSlideIdx(idx)}
                  className="w-full text-left p-2 rounded-lg border text-xs transition-colors cursor-pointer"
                  style={{
                    background: idx === activeSlideIdx ? 'var(--accent-soft)' : 'var(--bg-app)',
                    borderColor: idx === activeSlideIdx ? 'var(--accent)' : 'var(--border-subtle)',
                    color: 'var(--text-primary)',
                  }}
                >
                  <div className="flex items-center gap-1.5">
                    <span
                      className="text-[10px] font-mono font-bold px-1.5 py-0.2 rounded shrink-0"
                      style={{
                        background: idx === activeSlideIdx ? 'var(--accent)' : 'var(--border-strong)',
                        color: idx === activeSlideIdx ? '#fff' : 'var(--text-primary)',
                      }}
                    >
                      {sl.index}
                    </span>
                    <span className="truncate font-medium">{sl.title}</span>
                  </div>
                </button>
              ))}
            </div>

            {/* Main Slide Stage */}
            <div className="flex-1 flex flex-col min-w-0">
              <div className="flex-1 overflow-auto p-4 sm:p-6 flex flex-col items-center justify-center gap-4">
                {activeSlide ? (
                  <>
                    <div
                      className="w-full max-w-[920px] rounded-xl shadow-lg border relative overflow-hidden"
                      style={{
                        aspectRatio: `${pptxDeck.aspectRatio || 16 / 9}`,
                        background: activeSlide.bgColor || '#ffffff',
                        borderColor: 'var(--border-strong)',
                        color: '#0f172a',
                      }}
                    >
                      {activeSlide.elements.length === 0 && (
                        <div className="absolute inset-0 flex items-center justify-center text-xs text-slate-400">
                          （此页幻灯片无文本或图片内容）
                        </div>
                      )}
                      {activeSlide.elements.map((el, eIdx) => {
                        const posStyle: React.CSSProperties = {
                          position: 'absolute',
                          left: `${el.box.xPct}%`,
                          top: `${el.box.yPct}%`,
                          width: `${el.box.wPct}%`,
                          height: `${el.box.hPct}%`,
                        };
                        if (el.kind === 'image') {
                          return (
                            <img
                              key={eIdx}
                              src={el.src}
                              alt=""
                              style={{ ...posStyle, objectFit: 'contain' }}
                            />
                          );
                        }
                        if (el.kind === 'table') {
                          return (
                            <div key={eIdx} style={{ ...posStyle, overflow: 'auto' }}>
                              <table className="w-full border-collapse text-[11px] bg-white/95 text-slate-800">
                                <tbody>
                                  {el.rows.map((row, ri) => (
                                    <tr key={ri} className={ri === 0 ? 'bg-slate-100 font-semibold' : ''}>
                                      {row.map((cell, ci) => (
                                        <td key={ci} className="border border-slate-300 px-1.5 py-1 align-top">
                                          {cell}
                                        </td>
                                      ))}
                                    </tr>
                                  ))}
                                </tbody>
                              </table>
                            </div>
                          );
                        }
                        return (
                          <div
                            key={eIdx}
                            style={{
                              ...posStyle,
                              backgroundColor: el.fillColor,
                              overflow: 'hidden',
                              padding: '2px 4px',
                            }}
                          >
                            {el.paragraphs.map((p, pi) => (
                              <div
                                key={pi}
                                style={{
                                  textAlign: p.align || 'left',
                                  lineHeight: 1.35,
                                  marginBottom: '2px',
                                }}
                              >
                                {p.bullet && <span className="mr-1">•</span>}
                                {p.runs.map((run, ri) => (
                                  <span
                                    key={ri}
                                    style={{
                                      fontWeight: run.bold ? 700 : undefined,
                                      fontStyle: run.italic ? 'italic' : undefined,
                                      fontSize: run.fontSizePt
                                        ? `${Math.max(10, Math.min(34, Math.round(run.fontSizePt * 0.78)))}px`
                                        : '13px',
                                      color: run.color || '#0f172a',
                                    }}
                                  >
                                    {run.text}
                                  </span>
                                ))}
                              </div>
                            ))}
                          </div>
                        );
                      })}
                    </div>

                    {activeSlide.notes && (
                      <div
                        className="w-full max-w-[920px] p-3 rounded-lg border text-xs"
                        style={{
                          background: 'var(--bg-surface)',
                          borderColor: 'var(--border-subtle)',
                          color: 'var(--text-secondary)',
                        }}
                      >
                        <strong className="mr-1.5" style={{ color: 'var(--text-primary)' }}>
                          演讲者备注：
                        </strong>
                        {activeSlide.notes}
                      </div>
                    )}
                  </>
                ) : (
                  <div className="text-xs" style={{ color: 'var(--text-muted)' }}>
                    未解析到幻灯片内容
                  </div>
                )}
              </div>

              {/* Slide Navigation Bar */}
              <div
                className="px-4 py-2 border-t flex items-center justify-between gap-2 shrink-0 text-xs"
                style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-subtle)' }}
              >
                <span style={{ color: 'var(--text-muted)' }}>
                  可使用方向键 ← / → 切换幻灯片
                </span>
                <div className="flex items-center gap-2">
                  <button
                    type="button"
                    disabled={activeSlideIdx <= 0}
                    onClick={() => setActiveSlideIdx((i) => Math.max(0, i - 1))}
                    className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border cursor-pointer hover:bg-black/5 dark:hover:bg-white/5 disabled:opacity-40"
                    style={{ borderColor: 'var(--border-strong)', color: 'var(--text-primary)' }}
                  >
                    <ChevronLeft size={14} />
                    <span>上一页</span>
                  </button>
                  <span className="font-mono font-semibold px-2">
                    {pptxDeck.slides.length > 0 ? `${activeSlideIdx + 1} / ${pptxDeck.slides.length}` : '0 / 0'}
                  </span>
                  <button
                    type="button"
                    disabled={activeSlideIdx >= pptxDeck.slides.length - 1}
                    onClick={() => setActiveSlideIdx((i) => Math.min(pptxDeck.slides.length - 1, i + 1))}
                    className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border cursor-pointer hover:bg-black/5 dark:hover:bg-white/5 disabled:opacity-40"
                    style={{ borderColor: 'var(--border-strong)', color: 'var(--text-primary)' }}
                  >
                    <span>下一页</span>
                    <ChevronRight size={14} />
                  </button>
                </div>
              </div>
            </div>
          </div>
        )}

        {/* 4. PDF Preview */}
        {!loading && !error && kind === 'pdf' && (
          <iframe
            src={inlineUrl}
            title={attachment.filename}
            className="w-full flex-1 border-0"
            style={{ background: '#525659' }}
          />
        )}

        {/* 5. Image Preview */}
        {!loading && !error && kind === 'image' && (
          <div className="flex-1 overflow-auto p-6 flex items-center justify-center">
            <img
              src={inlineUrl}
              alt={attachment.filename}
              className="rounded-lg shadow-md transition-transform"
              style={{
                maxWidth: zoom === 100 ? '100%' : 'none',
                maxHeight: zoom === 100 ? '100%' : 'none',
                width: zoom !== 100 ? `${zoom}%` : undefined,
                objectFit: 'contain',
              }}
            />
          </div>
        )}

        {/* 6. Plain Text / Code / Markdown Preview */}
        {!loading && !error && kind === 'text' && (
          <div className="flex-1 flex flex-col min-h-0">
            <div
              className="px-4 py-2 border-b flex items-center justify-between shrink-0"
              style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-subtle)' }}
            >
              <span className="text-xs" style={{ color: 'var(--text-muted)' }}>
                文本预览（自动识别 UTF-8 / GB18030 编码）
              </span>
              <button
                type="button"
                onClick={() => {
                  navigator.clipboard?.writeText(textContent).catch(() => {});
                  setCopiedText(true);
                  setTimeout(() => setCopiedText(false), 1600);
                }}
                className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg text-xs border cursor-pointer hover:bg-black/5 dark:hover:bg-white/5"
                style={{ borderColor: 'var(--border-strong)', color: 'var(--text-primary)' }}
              >
                {copiedText ? <Check size={13} className="text-emerald-500" /> : <Copy size={13} />}
                <span>{copiedText ? '已复制' : '复制全文'}</span>
              </button>
            </div>
            <pre
              className="flex-1 overflow-auto p-5 m-0 text-xs leading-relaxed font-mono whitespace-pre-wrap break-words"
              style={{ background: 'var(--bg-surface)', color: 'var(--text-primary)' }}
            >
              {textContent || '（文件内容为空）'}
            </pre>
          </div>
        )}

        {/* 7. Legacy Binary .doc / .ppt Notice */}
        {!loading && !error && (kind === 'legacy-office' || kind === 'unsupported') && (
          <div className="flex-1 flex flex-col items-center justify-center p-8 text-center gap-3">
            <div
              className="w-14 h-14 rounded-2xl flex items-center justify-center"
              style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
            >
              <FileText size={28} />
            </div>
            <div className="text-sm font-semibold">{attachment.filename}</div>
            <p className="text-xs max-w-md leading-relaxed" style={{ color: 'var(--text-muted)' }}>
              {kind === 'legacy-office'
                ? '该文件为旧版二进制 Office（97-2003 .doc / .ppt / .wps）格式，浏览器暂无法纯前端直接渲染，请下载后使用本地 Office 或 WPS 打开。（新版 .docx、.xlsx、.xls、.pptx、.pdf、图片与文本均支持直接在线预览）'
                : '暂不支持此文件格式的在线预览，请点击下方按钮下载查看。'}
            </p>
            <a
              href={downloadUrl}
              download={attachment.filename}
              className="inline-flex items-center gap-1.5 px-5 py-2 rounded-lg text-xs font-semibold text-white mt-1"
              style={{ background: 'var(--accent)' }}
            >
              <Download size={14} />
              <span>下载原文件 ({formatBytes(attachment.sizeBytes)})</span>
            </a>
          </div>
        )}
      </div>
    </ModalDialog>
  );
};
