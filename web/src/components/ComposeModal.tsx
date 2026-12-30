import React, { useEffect, useRef, useState } from 'react';
import {
  Bold,
  Italic,
  Link2,
  List,
  Paperclip,
  Save,
  Send,
  Underline,
  X,
} from 'lucide-react';
import type { Account, ComposePrefill } from '../types/mail';
import { api } from '../lib/api';
import { formatBytes } from '../lib/format';
import { ModalDialog } from './ModalDialog';

interface ComposeModalProps {
  open: boolean;
  accounts: Account[];
  prefill: ComposePrefill | null;
  onClose: () => void;
  onSent: (msg: string) => void;
  onDraftSaved: () => void;
}

export const ComposeModal: React.FC<ComposeModalProps> = ({
  open,
  accounts,
  prefill,
  onClose,
  onSent,
  onDraftSaved,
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

  const editorRef = useRef<HTMLDivElement>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (!open) return;
    setError('');
    setFiles([]);
    setAccountId(prefill?.accountId || accounts[0]?.id || '');
    setTo(prefill?.to || '');
    setCc(prefill?.cc || '');
    setBcc(prefill?.bcc || '');
    setShowCcBcc(Boolean(prefill?.cc || prefill?.bcc));
    setSubject(prefill?.subject || '');
    setDraftId(prefill?.draftId);
    setInReplyTo(prefill?.inReplyTo || '');
    setReferencesHeader(prefill?.referencesHeader || '');

    // Set editor HTML cleanly on open
    requestAnimationFrame(() => {
      if (editorRef.current) {
        editorRef.current.innerHTML = prefill?.bodyHtml || '';
      }
    });
  }, [open, prefill, accounts]);

  const execCmd = (cmd: string, value?: string) => {
    editorRef.current?.focus();
    document.execCommand(cmd, false, value);
  };

  const handleInsertLink = () => {
    const url = window.prompt('请输入链接地址 (https://...)');
    if (url && /^https?:\/\//i.test(url.trim())) {
      execCmd('createLink', url.trim());
    }
  };

  const handleAddFiles = (e: React.ChangeEvent<HTMLInputElement>) => {
    const picked = Array.from(e.target.files || []);
    if (picked.length > 0) {
      setFiles((prev) => [...prev, ...picked]);
    }
    e.target.value = '';
  };

  const handleSaveDraft = async () => {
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

  const handleSend = async (e: React.FormEvent) => {
    e.preventDefault();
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
      onSent('邮件已成功发送！');
      onClose();
    } catch (err: any) {
      setError(err.message || '发送邮件失败');
    } finally {
      setSending(false);
    }
  };

  return (
    <ModalDialog
      open={open}
      onClose={onClose}
      title={prefill?.inReplyTo ? '回复邮件' : '撰写新邮件'}
      widthClass="w-[min(780px,95vw)]"
    >
      <form onSubmit={handleSend} className="flex flex-col">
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
            <input
              type="text"
              value={to}
              onChange={(e) => setTo(e.target.value)}
              placeholder="多个收件人用逗号分隔，例如 alice@qq.com, bob@gmail.com"
              className="flex-1 text-sm py-1.5 px-2.5 rounded-lg border outline-none focus:ring-2 focus:ring-blue-500/35"
              style={{
                background: 'var(--bg-app)',
                borderColor: 'var(--border-subtle)',
                color: 'var(--text-primary)',
              }}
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
                <input
                  type="text"
                  value={cc}
                  onChange={(e) => setCc(e.target.value)}
                  placeholder="可选，逗号分隔"
                  className="flex-1 text-sm py-1.5 px-2.5 rounded-lg border outline-none"
                  style={{
                    background: 'var(--bg-app)',
                    borderColor: 'var(--border-subtle)',
                    color: 'var(--text-primary)',
                  }}
                />
              </div>
              <div className="flex items-center gap-3">
                <label className="w-16 text-xs font-medium shrink-0" style={{ color: 'var(--text-muted)' }}>
                  密送 Bcc
                </label>
                <input
                  type="text"
                  value={bcc}
                  onChange={(e) => setBcc(e.target.value)}
                  placeholder="可选，逗号分隔"
                  className="flex-1 text-sm py-1.5 px-2.5 rounded-lg border outline-none"
                  style={{
                    background: 'var(--bg-app)',
                    borderColor: 'var(--border-subtle)',
                    color: 'var(--text-primary)',
                  }}
                />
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
              placeholder="邮件主题"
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
          className="px-5 py-2 border-b flex items-center gap-1"
          style={{ borderColor: 'var(--border-subtle)', background: 'var(--bg-app)' }}
        >
          <FmtBtn icon={Bold} title="加粗" onClick={() => execCmd('bold')} />
          <FmtBtn icon={Italic} title="斜体" onClick={() => execCmd('italic')} />
          <FmtBtn icon={Underline} title="下划线" onClick={() => execCmd('underline')} />
          <FmtBtn icon={List} title="无序列表" onClick={() => execCmd('insertUnorderedList')} />
          <FmtBtn icon={Link2} title="插入链接" onClick={handleInsertLink} />
          <div className="w-px h-4 mx-1.5" style={{ background: 'var(--border-strong)' }} />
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
        </div>

        {/* Editable Body */}
        <div className="px-5 py-3">
          <div
            ref={editorRef}
            contentEditable
            suppressContentEditableWarning
            className="tw-editor"
            aria-label="邮件正文编辑器"
          />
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
                <span className="max-w-[160px] truncate">{f.name}</span>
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
          className="px-5 py-3 border-t flex items-center justify-between gap-2"
          style={{ borderColor: 'var(--border-subtle)', background: 'var(--bg-app)' }}
        >
          <button
            type="button"
            disabled={savingDraft}
            onClick={handleSaveDraft}
            className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-lg text-xs font-medium border cursor-pointer hover:bg-black/5 dark:hover:bg-white/5"
            style={{ borderColor: 'var(--border-strong)', color: 'var(--text-secondary)' }}
          >
            <Save size={14} />
            <span>{savingDraft ? '保存中…' : '存为草稿'}</span>
          </button>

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
  onClick: () => void;
}> = ({ icon: Icon, title, onClick }) => (
  <button
    type="button"
    title={title}
    onClick={onClick}
    className="p-1.5 rounded-md hover:bg-black/10 dark:hover:bg-white/10 cursor-pointer"
    style={{ color: 'var(--text-secondary)' }}
  >
    <Icon size={14} />
  </button>
);
