import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  AlignCenter,
  AlignLeft,
  AlignRight,
  Bold,
  BookUser,
  Image as ImageIcon,
  IndentDecrease,
  IndentIncrease,
  Italic,
  Link2,
  List,
  ListOrdered,
  Maximize2,
  Minimize2,
  Palette,
  Paperclip,
  Quote,
  Redo2,
  RemoveFormatting,
  Save,
  Send,
  Strikethrough,
  Underline,
  Undo2,
  X,
} from 'lucide-react';
import type { Account, ComposePrefill, Contact } from '../types/mail';
import { api } from '../lib/api';
import { formatBytes } from '../lib/format';
import { ModalDialog } from './ModalDialog';

interface ComposeModalProps {
  open: boolean;
  accounts: Account[];
  contacts: Contact[];
  prefill: ComposePrefill | null;
  onClose: () => void;
  onSent: (msg: string) => void;
  onDraftSaved: () => void;
  onContactsRefresh?: () => void;
}

const TEXT_COLORS = [
  { label: '默认黑色', value: '#0f172a' },
  { label: '深灰', value: '#475569' },
  { label: '红色', value: '#dc2626' },
  { label: '橙色', value: '#ea580c' },
  { label: '绿色', value: '#16a34a' },
  { label: '蓝色', value: '#0b6ef3' },
  { label: '紫色', value: '#7c3aed' },
  { label: '玫红', value: '#db2777' },
];

const TAB_SPACES = '\u00a0\u00a0\u00a0\u00a0';

interface ActiveFormats {
  bold: boolean;
  italic: boolean;
  underline: boolean;
  strikeThrough: boolean;
  insertUnorderedList: boolean;
  insertOrderedList: boolean;
  justifyLeft: boolean;
  justifyCenter: boolean;
  justifyRight: boolean;
}

const EMPTY_FORMATS: ActiveFormats = {
  bold: false,
  italic: false,
  underline: false,
  strikeThrough: false,
  insertUnorderedList: false,
  insertOrderedList: false,
  justifyLeft: false,
  justifyCenter: false,
  justifyRight: false,
};

export const ComposeModal: React.FC<ComposeModalProps> = ({
  open,
  accounts,
  contacts,
  prefill,
  onClose,
  onSent,
  onDraftSaved,
  onContactsRefresh,
}) => {
  const [accountId, setAccountId] = useState('');
  const [to, setTo] = useState('');
  const [cc, setCc] = useState('');
  const [bcc, setBcc] = useState('');
  const [showCcBcc, setShowCcBcc] = useState(false);
  const [subject, setSubject] = useState('');
  const [files, setFiles] = useState<File[]>([]);
  const [draftId, setDraftId] = useState<string | undefined>(undefined);
  const [inReplyTo, setInReplyTo] = useState('');
  const [referencesHeader, setReferencesHeader] = useState('');
  const [sending, setSending] = useState(false);
  const [savingDraft, setSavingDraft] = useState(false);
  const [error, setError] = useState('');
  const [maximized, setMaximized] = useState(false);
  const [colorMenuOpen, setColorMenuOpen] = useState(false);
  const [fontSizeVal, setFontSizeVal] = useState('3');
  const [formats, setFormats] = useState<ActiveFormats>(EMPTY_FORMATS);
  const [dragOver, setDragOver] = useState(false);

  const editorRef = useRef<HTMLDivElement>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);
  const inlineImageInputRef = useRef<HTMLInputElement>(null);
  const colorMenuRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!open) return;
    setError('');
    setFiles([]);
    setColorMenuOpen(false);
    setDragOver(false);
    setFormats(EMPTY_FORMATS);
    setFontSizeVal('3');
    setAccountId(prefill?.accountId || accounts[0]?.id || '');
    setTo(prefill?.to || '');
    setCc(prefill?.cc || '');
    setBcc(prefill?.bcc || '');
    setShowCcBcc(Boolean(prefill?.cc || prefill?.bcc));
    setSubject(prefill?.subject || '');
    setDraftId(prefill?.draftId);
    setInReplyTo(prefill?.inReplyTo || '');
    setReferencesHeader(prefill?.referencesHeader || '');

    // Set editor HTML cleanly on open; when replying/forwarding, put caret at the top ready to type
    requestAnimationFrame(() => {
      const ed = editorRef.current;
      if (!ed) return;
      ed.innerHTML = prefill?.bodyHtml || '';
      if (prefill?.inReplyTo || prefill?.to) {
        ed.focus();
        const sel = window.getSelection();
        if (sel) {
          const range = document.createRange();
          range.setStart(ed, 0);
          range.collapse(true);
          sel.removeAllRanges();
          sel.addRange(range);
        }
      }
    });
  }, [open, prefill, accounts]);

  // Close color palette dropdown on outside click
  useEffect(() => {
    if (!colorMenuOpen) return;
    const onDown = (e: MouseEvent) => {
      if (colorMenuRef.current && !colorMenuRef.current.contains(e.target as Node)) {
        setColorMenuOpen(false);
      }
    };
    document.addEventListener('mousedown', onDown);
    return () => document.removeEventListener('mousedown', onDown);
  }, [colorMenuOpen]);

  const syncToolbarFormats = useCallback(() => {
    const ed = editorRef.current;
    if (!ed) return;
    const sel = window.getSelection();
    if (!sel || sel.rangeCount === 0 || !ed.contains(sel.anchorNode)) return;
    try {
      setFormats({
        bold: document.queryCommandState('bold'),
        italic: document.queryCommandState('italic'),
        underline: document.queryCommandState('underline'),
        strikeThrough: document.queryCommandState('strikeThrough'),
        insertUnorderedList: document.queryCommandState('insertUnorderedList'),
        insertOrderedList: document.queryCommandState('insertOrderedList'),
        justifyLeft: document.queryCommandState('justifyLeft'),
        justifyCenter: document.queryCommandState('justifyCenter'),
        justifyRight: document.queryCommandState('justifyRight'),
      });
    } catch {
      // ignore unsupported queryCommandState
    }
  }, []);

  useEffect(() => {
    if (!open) return;
    document.addEventListener('selectionchange', syncToolbarFormats);
    return () => document.removeEventListener('selectionchange', syncToolbarFormats);
  }, [open, syncToolbarFormats]);

  const execCmd = (cmd: string, value?: string) => {
    editorRef.current?.focus();
    document.execCommand(cmd, false, value);
    syncToolbarFormats();
  };

  const isSelectionInsideTag = (tagNames: string[]): boolean => {
    const ed = editorRef.current;
    const sel = window.getSelection();
    if (!ed || !sel || sel.rangeCount === 0) return false;
    let node: Node | null = sel.anchorNode;
    while (node && node !== ed) {
      if (node.nodeType === Node.ELEMENT_NODE) {
        const tag = (node as HTMLElement).tagName.toUpperCase();
        if (tagNames.includes(tag)) return true;
      }
      node = node.parentNode;
    }
    return false;
  };

  const handleEditorIndent = (outdent: boolean) => {
    const ed = editorRef.current;
    if (!ed) return;
    ed.focus();
    const sel = window.getSelection();
    if (!sel || sel.rangeCount === 0) return;

    const range = sel.getRangeAt(0);
    const inList = isSelectionInsideTag(['LI', 'UL', 'OL']);
    const inIndentedBlock = isSelectionInsideTag(['BLOCKQUOTE']);

    // Inside a list or when selecting a range of text: use block indent/outdent
    if (inList || !range.collapsed) {
      document.execCommand(outdent ? 'outdent' : 'indent');
      syncToolbarFormats();
      return;
    }

    if (!outdent) {
      // Insert 4 non-breaking spaces using insertText so native Ctrl+Z Undo works smoothly
      if (!document.execCommand('insertText', false, TAB_SPACES)) {
        const textNode = document.createTextNode(TAB_SPACES);
        range.insertNode(textNode);
        range.setStartAfter(textNode);
        range.collapse(true);
        sel.removeAllRanges();
        sel.addRange(range);
      }
      syncToolbarFormats();
      return;
    }

    // Shift+Tab on collapsed cursor: delete up to 4 preceding spaces/nbsp, else outdent block
    if (range.startContainer.nodeType === Node.TEXT_NODE && range.startOffset > 0) {
      const textNode = range.startContainer as Text;
      const before = textNode.data.slice(0, range.startOffset);
      const match = before.match(/[ \u00a0\t]{1,4}$/);
      if (match) {
        const removeLen = match[0].length;
        const delRange = document.createRange();
        delRange.setStart(textNode, range.startOffset - removeLen);
        delRange.setEnd(textNode, range.startOffset);
        sel.removeAllRanges();
        sel.addRange(delRange);
        if (!document.execCommand('delete')) {
          textNode.deleteData(range.startOffset - removeLen, removeLen);
        }
        syncToolbarFormats();
        return;
      }
    }
    if (inIndentedBlock) {
      document.execCommand('outdent');
      syncToolbarFormats();
    } else {
      document.execCommand('outdent');
      syncToolbarFormats();
    }
  };

  const handleEditorKeyDown = (e: React.KeyboardEvent<HTMLDivElement>) => {
    // Tab / Shift+Tab indents or outdents instead of jumping focus to the "Save Draft" button!
    if (e.key === 'Tab') {
      e.preventDefault();
      e.stopPropagation();
      handleEditorIndent(e.shiftKey);
      return;
    }

    // Ctrl+Enter / Cmd+Enter sends the email
    if ((e.ctrlKey || e.metaKey) && e.key === 'Enter') {
      e.preventDefault();
      submitSend();
      return;
    }

    // Ctrl+S / Cmd+S saves draft
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 's') {
      e.preventDefault();
      handleSaveDraft();
      return;
    }
  };

  const insertImageFileInline = (file: File) => {
    if (!file.type.startsWith('image/')) return;
    if (file.size > 10 * 1024 * 1024) {
      setError('内嵌图片单张不能超过 10 MB，请改为添加附件');
      return;
    }
    const reader = new FileReader();
    reader.onload = () => {
      const dataUrl = typeof reader.result === 'string' ? reader.result : '';
      if (!dataUrl) return;
      editorRef.current?.focus();
      document.execCommand(
        'insertHTML',
        false,
        `<img src="${dataUrl}" alt="${file.name.replace(/"/g, '')}" style="max-width:100%;height:auto;" />`
      );
    };
    reader.readAsDataURL(file);
  };

  const handleEditorPaste = (e: React.ClipboardEvent<HTMLDivElement>) => {
    const items = Array.from(e.clipboardData?.items || []);
    const imageItems = items.filter((item) => item.type.startsWith('image/'));
    if (imageItems.length > 0) {
      e.preventDefault();
      for (const item of imageItems) {
        const f = item.getAsFile();
        if (f) insertImageFileInline(f);
      }
    }
  };

  const handleDropFiles = (e: React.DragEvent<HTMLFormElement>) => {
    e.preventDefault();
    setDragOver(false);
    const dropped = Array.from(e.dataTransfer?.files || []);
    if (dropped.length === 0) return;
    setFiles((prev) => [...prev, ...dropped]);
  };

  const handleInsertLink = () => {
    const url = window.prompt('请输入链接地址 (https://...)');
    if (url && /^https?:\/\//i.test(url.trim())) {
      execCmd('createLink', url.trim());
    }
  };

  const handleInsertBlockquote = () => {
    execCmd('formatBlock', 'blockquote');
  };

  const handleAddFiles = (e: React.ChangeEvent<HTMLInputElement>) => {
    const picked = Array.from(e.target.files || []);
    if (picked.length > 0) {
      setFiles((prev) => [...prev, ...picked]);
    }
    e.target.value = '';
  };

  const handleInlineImagePicked = (e: React.ChangeEvent<HTMLInputElement>) => {
    const picked = Array.from(e.target.files || []);
    for (const f of picked) {
      insertImageFileInline(f);
    }
    e.target.value = '';
  };

  const handleSaveDraft = async () => {
    if (savingDraft) return;
    if (!accountId) {
      setError('请先添加并选择发件账号');
      return;
    }
    setSavingDraft(true);
    setError('');
    try {
      const parseAddrs = (raw: string) =>
        raw
          .split(/[,;，\n]/)
          .map((s) => s.trim())
          .filter(Boolean)
          .map((email) => ({ name: '', email }));

      const res = await api.saveDraft({
        id: draftId,
        accountId,
        to: parseAddrs(to),
        cc: parseAddrs(cc),
        bcc: parseAddrs(bcc),
        subject,
        bodyHtml: editorRef.current?.innerHTML || '',
        bodyText: editorRef.current?.innerText || '',
        inReplyTo,
        referencesHeader,
      });
      setDraftId(res.draft.id);
      onDraftSaved();
      onSent('草稿已保存');
    } catch (err: any) {
      setError(err.message || '保存草稿失败');
    } finally {
      setSavingDraft(false);
    }
  };

  const submitSend = async () => {
    if (sending) return;
    setError('');
    if (!accountId) {
      setError('请先添加发件邮箱账号');
      return;
    }
    if (!to.trim()) {
      setError('请填写收件人邮箱地址');
      return;
    }

    setSending(true);
    try {
      const fd = new FormData();
      fd.append('accountId', accountId);
      fd.append('to', to);
      if (cc.trim()) fd.append('cc', cc);
      if (bcc.trim()) fd.append('bcc', bcc);
      fd.append('subject', subject);
      fd.append('bodyHtml', editorRef.current?.innerHTML || '');
      fd.append('bodyText', editorRef.current?.innerText || '');
      if (inReplyTo) fd.append('inReplyTo', inReplyTo);
      if (referencesHeader) fd.append('referencesHeader', referencesHeader);
      if (draftId) fd.append('draftId', draftId);
      for (const f of files) {
        fd.append('attachments', f);
      }

      await api.sendMessage(fd);
      onDraftSaved();
      onContactsRefresh?.();
      onSent('邮件已成功发送！');
      onClose();
    } catch (err: any) {
      setError(err.message || '发送邮件失败');
    } finally {
      setSending(false);
    }
  };

  const handleFormSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    submitSend();
  };

  const handleFormKeyDown = (e: React.KeyboardEvent<HTMLFormElement>) => {
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 's') {
      e.preventDefault();
      handleSaveDraft();
    } else if ((e.ctrlKey || e.metaKey) && e.key === 'Enter') {
      e.preventDefault();
      submitSend();
    }
  };

  return (
    <ModalDialog
      open={open}
      onClose={onClose}
      title={prefill?.inReplyTo ? '回复邮件' : '撰写新邮件'}
      widthClass={maximized ? 'w-[min(1180px,96vw)]' : 'w-[min(860px,95vw)]'}
      preventBackdropClose
      headerExtra={
        <button
          type="button"
          onClick={() => setMaximized((v) => !v)}
          title={maximized ? '还原窗口大小' : '放大编辑窗口'}
          aria-label={maximized ? '还原窗口大小' : '放大编辑窗口'}
          className="p-1.5 rounded-lg transition-colors cursor-pointer hover:bg-black/10 dark:hover:bg-white/10"
          style={{ color: 'var(--text-secondary)' }}
        >
          {maximized ? <Minimize2 size={16} /> : <Maximize2 size={16} />}
        </button>
      }
    >
      <form
        onSubmit={handleFormSubmit}
        onKeyDown={handleFormKeyDown}
        onDragOver={(e) => {
          e.preventDefault();
          if (!dragOver) setDragOver(true);
        }}
        onDragLeave={(e) => {
          if (e.currentTarget === e.target) setDragOver(false);
        }}
        onDrop={handleDropFiles}
        className="flex flex-col relative"
      >
        <div className="px-5 py-3 space-y-2.5 border-b" style={{ borderColor: 'var(--border-subtle)' }}>
          {/* From Account */}
          <div className="flex items-center gap-3">
            <label className="w-16 text-xs font-medium shrink-0" style={{ color: 'var(--text-muted)' }}>
              发件人
            </label>
            <select
              value={accountId}
              onChange={(e) => setAccountId(e.target.value)}
              className="flex-1 text-sm py-1.5 px-2.5 rounded-lg border outline-none"
              style={{
                background: 'var(--bg-app)',
                borderColor: 'var(--border-subtle)',
                color: 'var(--text-primary)',
              }}
            >
              {accounts.length === 0 ? (
                <option value="">请先添加邮箱账号</option>
              ) : (
                accounts.map((a) => (
                  <option key={a.id} value={a.id}>
                    {a.displayName} &lt;{a.email}&gt;
                  </option>
                ))
              )}
            </select>
          </div>

          {/* To */}
          <div className="flex items-center gap-3">
            <label className="w-16 text-xs font-medium shrink-0" style={{ color: 'var(--text-muted)' }}>
              收件人
            </label>
            <RecipientInput
              value={to}
              onChange={setTo}
              contacts={contacts}
              placeholder="输入姓名/邮箱自动补全，多个用逗号分隔"
            />
            {!showCcBcc && (
              <button
                type="button"
                onClick={() => setShowCcBcc(true)}
                className="text-xs px-2 py-1 rounded hover:bg-black/5 dark:hover:bg-white/5 cursor-pointer shrink-0"
                style={{ color: 'var(--accent)' }}
              >
                抄送/密送
              </button>
            )}
          </div>

          {showCcBcc && (
            <>
              <div className="flex items-center gap-3">
                <label className="w-16 text-xs font-medium shrink-0" style={{ color: 'var(--text-muted)' }}>
                  抄送 Cc
                </label>
                <RecipientInput value={cc} onChange={setCc} contacts={contacts} placeholder="可选，输入姓名或邮箱自动补全" />
              </div>
              <div className="flex items-center gap-3">
                <label className="w-16 text-xs font-medium shrink-0" style={{ color: 'var(--text-muted)' }}>
                  密送 Bcc
                </label>
                <RecipientInput value={bcc} onChange={setBcc} contacts={contacts} placeholder="可选，输入姓名或邮箱自动补全" />
              </div>
            </>
          )}

          {/* Subject */}
          <div className="flex items-center gap-3">
            <label className="w-16 text-xs font-medium shrink-0" style={{ color: 'var(--text-muted)' }}>
              主题
            </label>
            <input
              type="text"
              value={subject}
              onChange={(e) => setSubject(e.target.value)}
              onKeyDown={(e) => {
                // Pressing Enter in Subject moves smoothly into the email body instead of accidentally sending
                if (e.key === 'Enter' && !e.ctrlKey && !e.metaKey) {
                  e.preventDefault();
                  editorRef.current?.focus();
                }
              }}
              placeholder="邮件主题（按回车进入正文）"
              className="flex-1 text-sm py-1.5 px-2.5 rounded-lg border outline-none focus:ring-2 focus:ring-blue-500/35"
              style={{
                background: 'var(--bg-app)',
                borderColor: 'var(--border-subtle)',
                color: 'var(--text-primary)',
              }}
            />
          </div>
        </div>

        {/* Rich Text Toolbar */}
        <div
          className="px-5 py-1.5 border-b flex items-center gap-0.5 flex-wrap"
          style={{ borderColor: 'var(--border-subtle)', background: 'var(--bg-app)' }}
        >
          <FmtBtn icon={Undo2} title="撤销 (Ctrl+Z)" onClick={() => execCmd('undo')} />
          <FmtBtn icon={Redo2} title="重做 (Ctrl+Y)" onClick={() => execCmd('redo')} />

          <div className="w-px h-4 mx-1" style={{ background: 'var(--border-strong)' }} />

          <select
            aria-label="字号"
            title="字号"
            value={fontSizeVal}
            onChange={(e) => {
              const v = e.target.value;
              setFontSizeVal(v);
              execCmd('fontSize', v);
            }}
            className="text-xs px-1.5 py-1 rounded-md border outline-none cursor-pointer mr-1"
            style={{
              background: 'var(--bg-surface)',
              borderColor: 'var(--border-subtle)',
              color: 'var(--text-primary)',
            }}
          >
            <option value="2">小号</option>
            <option value="3">正常</option>
            <option value="4">大号</option>
            <option value="5">特大</option>
          </select>

          <FmtBtn icon={Bold} title="加粗 (Ctrl+B)" active={formats.bold} onClick={() => execCmd('bold')} />
          <FmtBtn icon={Italic} title="斜体 (Ctrl+I)" active={formats.italic} onClick={() => execCmd('italic')} />
          <FmtBtn icon={Underline} title="下划线 (Ctrl+U)" active={formats.underline} onClick={() => execCmd('underline')} />
          <FmtBtn icon={Strikethrough} title="删除线" active={formats.strikeThrough} onClick={() => execCmd('strikeThrough')} />

          {/* Text Color Picker */}
          <div className="relative" ref={colorMenuRef}>
            <FmtBtn
              icon={Palette}
              title="文字颜色"
              active={colorMenuOpen}
              onClick={() => setColorMenuOpen((v) => !v)}
            />
            {colorMenuOpen && (
              <div
                className="absolute left-0 top-full mt-1 p-2 rounded-xl border shadow-xl z-50 flex items-center gap-1.5"
                style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-subtle)' }}
              >
                {TEXT_COLORS.map((c) => (
                  <button
                    key={c.value}
                    type="button"
                    title={c.label}
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={() => {
                      execCmd('foreColor', c.value);
                      setColorMenuOpen(false);
                    }}
                    className="w-5 h-5 rounded-full border cursor-pointer hover:scale-110 transition-transform"
                    style={{ background: c.value, borderColor: 'var(--border-strong)' }}
                  />
                ))}
              </div>
            )}
          </div>

          <div className="w-px h-4 mx-1" style={{ background: 'var(--border-strong)' }} />

          <FmtBtn
            icon={List}
            title="无序列表"
            active={formats.insertUnorderedList}
            onClick={() => execCmd('insertUnorderedList')}
          />
          <FmtBtn
            icon={ListOrdered}
            title="有序列表"
            active={formats.insertOrderedList}
            onClick={() => execCmd('insertOrderedList')}
          />
          <FmtBtn
            icon={IndentIncrease}
            title="增加缩进 (Tab)"
            onClick={() => handleEditorIndent(false)}
          />
          <FmtBtn
            icon={IndentDecrease}
            title="减少缩进 (Shift+Tab)"
            onClick={() => handleEditorIndent(true)}
          />

          <div className="w-px h-4 mx-1" style={{ background: 'var(--border-strong)' }} />

          <FmtBtn icon={AlignLeft} title="左对齐" active={formats.justifyLeft} onClick={() => execCmd('justifyLeft')} />
          <FmtBtn icon={AlignCenter} title="居中对齐" active={formats.justifyCenter} onClick={() => execCmd('justifyCenter')} />
          <FmtBtn icon={AlignRight} title="右对齐" active={formats.justifyRight} onClick={() => execCmd('justifyRight')} />
          <FmtBtn icon={Quote} title="引用块" onClick={handleInsertBlockquote} />

          <div className="w-px h-4 mx-1" style={{ background: 'var(--border-strong)' }} />

          <FmtBtn icon={Link2} title="插入链接" onClick={handleInsertLink} />
          <FmtBtn
            icon={ImageIcon}
            title="插入内嵌图片（也可直接 Ctrl+V 粘贴截图）"
            onClick={() => inlineImageInputRef.current?.click()}
          />
          <FmtBtn icon={RemoveFormatting} title="清除选中格式" onClick={() => execCmd('removeFormat')} />

          <div className="w-px h-4 mx-1" style={{ background: 'var(--border-strong)' }} />

          <button
            type="button"
            onClick={() => fileInputRef.current?.click()}
            className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-md text-xs font-medium hover:bg-black/5 dark:hover:bg-white/5 cursor-pointer"
            style={{ color: 'var(--text-secondary)' }}
          >
            <Paperclip size={14} />
            <span>添加附件</span>
          </button>
          <input ref={fileInputRef} type="file" multiple className="hidden" onChange={handleAddFiles} />
          <input
            ref={inlineImageInputRef}
            type="file"
            accept="image/*"
            multiple
            className="hidden"
            onChange={handleInlineImagePicked}
          />
        </div>

        {/* Editable Body */}
        <div className="px-5 py-3 relative">
          <div
            className={`rounded-xl border transition-colors ${
              dragOver ? 'border-blue-500 ring-2 ring-blue-500/25' : ''
            }`}
            style={{
              background: 'var(--bg-surface)',
              borderColor: dragOver ? 'var(--accent)' : 'var(--border-subtle)',
            }}
          >
            <div
              ref={editorRef}
              contentEditable
              suppressContentEditableWarning
              onKeyDown={handleEditorKeyDown}
              onPaste={handleEditorPaste}
              onKeyUp={syncToolbarFormats}
              onMouseUp={syncToolbarFormats}
              data-placeholder="输入邮件正文…（按 Tab 缩进，Shift+Tab 取消缩进，支持 Ctrl+V 粘贴截图，Ctrl+Enter 发送）"
              className={`tw-editor overflow-y-auto ${maximized ? 'max-h-[58vh] min-h-[380px]' : 'max-h-[45vh]'}`}
              aria-label="邮件正文编辑器"
            />
          </div>
          {dragOver && (
            <div
              className="absolute inset-3 rounded-xl flex items-center justify-center text-sm font-medium pointer-events-none border-2 border-dashed"
              style={{
                background: 'rgba(11, 110, 243, 0.08)',
                borderColor: 'var(--accent)',
                color: 'var(--accent)',
              }}
            >
              松开鼠标即可添加为邮件附件
            </div>
          )}
        </div>

        {/* Attached Files List */}
        {files.length > 0 && (
          <div className="px-5 pb-3 flex items-center gap-2 flex-wrap">
            {files.map((f, idx) => (
              <span
                key={`${f.name}-${idx}`}
                className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-lg border text-xs"
                style={{ background: 'var(--bg-app)', borderColor: 'var(--border-subtle)' }}
              >
                <Paperclip size={12} style={{ color: 'var(--accent)' }} />
                <span className="max-w-[180px] truncate">{f.name}</span>
                <span style={{ color: 'var(--text-muted)' }}>({formatBytes(f.size)})</span>
                <button
                  type="button"
                  onClick={() => setFiles((prev) => prev.filter((_, i) => i !== idx))}
                  className="hover:text-red-500 cursor-pointer"
                >
                  <X size={12} />
                </button>
              </span>
            ))}
          </div>
        )}

        {error && (
          <div className="mx-5 mb-3 text-xs px-3 py-2 rounded-lg bg-red-500/10 text-red-500 border border-red-500/20">
            {error}
          </div>
        )}

        {/* Footer Actions */}
        <div
          className="px-5 py-3 border-t flex items-center justify-between gap-2 flex-wrap"
          style={{ borderColor: 'var(--border-subtle)', background: 'var(--bg-app)' }}
        >
          <div className="flex items-center gap-3">
            <button
              type="button"
              disabled={savingDraft}
              onClick={handleSaveDraft}
              title="保存草稿 (Ctrl+S)"
              className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-lg text-xs font-medium border cursor-pointer hover:bg-black/5 dark:hover:bg-white/5 disabled:opacity-60"
              style={{ borderColor: 'var(--border-strong)', color: 'var(--text-secondary)' }}
            >
              <Save size={14} />
              <span>{savingDraft ? '保存中…' : '存为草稿'}</span>
            </button>
            <span className="text-[11px] hidden sm:inline" style={{ color: 'var(--text-muted)' }}>
              Tab 缩进 · Ctrl+S 存草稿 · Ctrl+Enter 发送
            </span>
          </div>

          <div className="flex items-center gap-2">
            <button
              type="button"
              onClick={onClose}
              className="px-4 py-2 rounded-lg text-xs font-medium cursor-pointer hover:bg-black/5 dark:hover:bg-white/5"
              style={{ color: 'var(--text-secondary)' }}
            >
              取消
            </button>
            <button
              type="submit"
              disabled={sending || accounts.length === 0}
              title="发送邮件 (Ctrl+Enter)"
              className="inline-flex items-center gap-1.5 px-5 py-2 rounded-lg text-xs font-semibold text-white cursor-pointer disabled:opacity-60"
              style={{ background: 'var(--accent)' }}
            >
              <Send size={14} />
              <span>{sending ? '正在发送…' : '发送邮件'}</span>
            </button>
          </div>
        </div>
      </form>
    </ModalDialog>
  );
};

const FmtBtn: React.FC<{
  icon: React.ComponentType<{ size?: number }>;
  title: string;
  active?: boolean;
  onClick: () => void;
}> = ({ icon: Icon, title, active, onClick }) => (
  <button
    type="button"
    title={title}
    aria-label={title}
    aria-pressed={active}
    onMouseDown={(e) => e.preventDefault()}
    onClick={onClick}
    className="p-1.5 rounded-md hover:bg-black/10 dark:hover:bg-white/10 cursor-pointer transition-colors"
    style={{
      background: active ? 'var(--accent-soft)' : 'transparent',
      color: active ? 'var(--accent)' : 'var(--text-secondary)',
    }}
  >
    <Icon size={14} />
  </button>
);

interface RecipientInputProps {
  value: string;
  onChange: (val: string) => void;
  contacts: Contact[];
  placeholder?: string;
}

const RecipientInput: React.FC<RecipientInputProps> = ({ value, onChange, contacts, placeholder }) => {
  const [focused, setFocused] = useState(false);
  const [pickerOpen, setPickerOpen] = useState(false);
  const [highlightIdx, setHighlightIdx] = useState(0);
  const wrapRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!focused && !pickerOpen) return;
    const onDown = (e: MouseEvent) => {
      if (wrapRef.current && !wrapRef.current.contains(e.target as Node)) {
        setFocused(false);
        setPickerOpen(false);
      }
    };
    document.addEventListener('mousedown', onDown);
    return () => document.removeEventListener('mousedown', onDown);
  }, [focused, pickerOpen]);

  // Active token is the text after the last comma/semicolon
  const { prefix, currentToken, existingEmails } = useMemo(() => {
    const parts = value.split(/([,;，])/);
    const lastToken = parts.length > 0 ? parts[parts.length - 1] : '';
    const pref = parts.slice(0, -1).join('');
    const already = new Set(
      value
        .split(/[,;，]/)
        .map((s) => s.trim().toLowerCase())
        .filter(Boolean)
    );
    return { prefix: pref, currentToken: lastToken.trim().toLowerCase(), existingEmails: already };
  }, [value]);

  const suggestions = useMemo(() => {
    if (contacts.length === 0) return [];
    const showAll = pickerOpen && currentToken === '';
    if (!showAll && currentToken.length < 1) return [];
    return contacts
      .filter((c) => {
        if (existingEmails.has(c.email.toLowerCase())) return false;
        if (showAll) return true;
        return (
          c.name.toLowerCase().includes(currentToken) ||
          c.email.toLowerCase().includes(currentToken) ||
          c.groupName.toLowerCase().includes(currentToken)
        );
      })
      .slice(0, 8);
  }, [contacts, currentToken, existingEmails, pickerOpen]);

  useEffect(() => {
    setHighlightIdx(0);
  }, [suggestions.length, currentToken]);

  const insertContact = (c: Contact) => {
    const cleanPref = prefix.trim();
    const next = cleanPref
      ? `${cleanPref.replace(/[,;，]\s*$/, '')}, ${c.email}, `
      : `${c.email}, `;
    onChange(next);
    setPickerOpen(false);
  };

  const handleKeyDown = (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'Enter' && (!focused || suggestions.length === 0)) {
      // Never accidentally submit the compose form when pressing Enter in recipient fields
      e.preventDefault();
      return;
    }
    if (suggestions.length === 0) return;
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      setHighlightIdx((i) => (i + 1) % suggestions.length);
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      setHighlightIdx((i) => (i - 1 + suggestions.length) % suggestions.length);
    } else if (e.key === 'Enter' || e.key === 'Tab') {
      if (focused && currentToken.length > 0 && suggestions[highlightIdx]) {
        e.preventDefault();
        insertContact(suggestions[highlightIdx]);
      }
    } else if (e.key === 'Escape') {
      setFocused(false);
      setPickerOpen(false);
    }
  };

  const showDropdown = (focused || pickerOpen) && suggestions.length > 0;

  return (
    <div ref={wrapRef} className="relative flex-1 flex items-center gap-1">
      <input
        type="text"
        value={value}
        onFocus={() => setFocused(true)}
        onChange={(e) => {
          onChange(e.target.value);
          setFocused(true);
        }}
        onKeyDown={handleKeyDown}
        placeholder={placeholder}
        className="flex-1 text-sm py-1.5 px-2.5 rounded-lg border outline-none focus:ring-2 focus:ring-blue-500/35"
        style={{
          background: 'var(--bg-app)',
          borderColor: 'var(--border-subtle)',
          color: 'var(--text-primary)',
        }}
      />
      {contacts.length > 0 && (
        <button
          type="button"
          onClick={() => setPickerOpen((v) => !v)}
          title="从通讯录选择联系人"
          className="p-1.5 rounded-lg border cursor-pointer hover:bg-black/5 dark:hover:bg-white/5 shrink-0"
          style={{
            background: pickerOpen ? 'var(--accent-soft)' : 'var(--bg-app)',
            borderColor: 'var(--border-subtle)',
            color: pickerOpen ? 'var(--accent)' : 'var(--text-secondary)',
          }}
        >
          <BookUser size={14} />
        </button>
      )}
      {showDropdown && (
        <div
          className="absolute left-0 right-0 top-full mt-1 rounded-xl border shadow-xl py-1 z-50 max-h-56 overflow-y-auto"
          style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-subtle)' }}
        >
          {suggestions.map((c, idx) => (
            <button
              key={c.id}
              type="button"
              onMouseDown={(e) => {
                e.preventDefault();
                insertContact(c);
              }}
              className="w-full text-left px-3 py-1.5 text-xs flex items-center justify-between gap-2 cursor-pointer"
              style={{
                background: idx === highlightIdx ? 'var(--accent-soft)' : 'transparent',
                color: 'var(--text-primary)',
              }}
            >
              <div className="min-w-0 truncate">
                <span className="font-semibold">{c.name || c.email}</span>
                <span className="ml-1.5" style={{ color: 'var(--text-muted)' }}>
                  &lt;{c.email}&gt;
                </span>
              </div>
              {c.groupName && (
                <span
                  className="text-[10px] px-1.5 py-0.5 rounded-full shrink-0"
                  style={{ background: 'var(--border-subtle)', color: 'var(--text-secondary)' }}
                >
                  {c.groupName}
                </span>
              )}
            </button>
          ))}
        </div>
      )}
    </div>
  );
};
