import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  ArrowLeft,
  Check,
  ChevronDown,
  ChevronUp,
  Code,
  Download,
  Eye,
  FolderInput,
  Forward,
  Globe,
  Image as ImageIcon,
  Loader2,
  Mail,
  MailOpen,
  Paperclip,
  Plus,
  Reply,
  ReplyAll,
  Settings,
  Shield,
  ShieldAlert,
  ShieldCheck,
  Star,
  Trash2,
  UserCheck,
  UserPlus,
  Users,
} from 'lucide-react';
import type { Account, Address, Attachment, Contact, MessageDetail, RemoteImageRule, RemoteImageRuleKind } from '../types/mail';
import { api } from '../lib/api';
import { formatBytes, formatFullDate, getInitials, providerLabel } from '../lib/format';
import { isAttachmentPreviewable, previewBadgeMeta } from '../lib/officePreview';
import { AttachmentPreviewModal } from './AttachmentPreviewModal';
import {
  buildEmailIframeSrcDoc,
  domainMatchesRule,
  extractRemoteImageInfo,
  extractSenderDomain,
  extractUrlHost,
  hasVisibleHTMLContent,
  isRemoteImageUrlAllowed,
  sanitizeEmailDocument,
} from '../lib/sanitize';

interface ReadingPaneProps {
  message: MessageDetail | null;
  initialCachedRemoteImages?: Record<string, string>;
  loading: boolean;
  accounts: Account[];
  darkMode: boolean;
  contacts: Contact[];
  remoteImageRules: RemoteImageRule[];
  onAddRemoteImageWhitelist: (domains: string[], kind: RemoteImageRuleKind) => Promise<void>;
  onOpenRemoteImageSettings: () => void;
  onSaveSenderContact: (name: string, email: string) => Promise<void>;
  onSaveBatchContacts: (items: Array<{ name: string; email: string }>) => Promise<void>;
  onReply: (msg: MessageDetail, replyAll: boolean) => void;
  onForward: (msg: MessageDetail) => void;
  onToggleSeen: (msg: MessageDetail) => void;
  onToggleStar: (msg: MessageDetail) => void;
  onMove: (msg: MessageDetail, targetFolderId: string) => void;
  onMarkJunk: (msg: MessageDetail, isJunk: boolean) => void;
  onDelete: (msg: MessageDetail) => void;
  onOpenAddAccount: () => void;
  onMobileBack?: () => void;
}

export const ReadingPane: React.FC<ReadingPaneProps> = ({
  message,
  initialCachedRemoteImages,
  loading,
  accounts,
  darkMode,
  contacts,
  remoteImageRules,
  onAddRemoteImageWhitelist,
  onOpenRemoteImageSettings,
  onSaveSenderContact,
  onSaveBatchContacts,
  onReply,
  onForward,
  onToggleSeen,
  onToggleStar,
  onMove,
  onMarkJunk,
  onDelete,
  onOpenAddAccount,
  onMobileBack,
}) => {
  const [allowOnceForMessageId, setAllowOnceForMessageId] = useState<string>('');
  const [remoteMenuOpen, setRemoteMenuOpen] = useState(false);
  const [savingWhitelist, setSavingWhitelist] = useState(false);
  const [plainMode, setPlainMode] = useState(false);
  const [htmlRenderState, setHtmlRenderState] = useState<{
    messageId: string;
    srcDoc: string;
    fallbackToPlain: boolean;
  }>({ messageId: '', srcDoc: '', fallbackToPlain: false });
  const [moveOpen, setMoveOpen] = useState(false);
  const [toExpanded, setToExpanded] = useState(false);
  const [ccExpanded, setCcExpanded] = useState(false);
  const [mobileHeaderExpanded, setMobileHeaderExpanded] = useState(false);
  const [savingEmailKey, setSavingEmailKey] = useState<string>('');
  const [savingBatch, setSavingBatch] = useState(false);
  const [copiedEmailKey, setCopiedEmailKey] = useState<string>('');
  const [previewAttachment, setPreviewAttachment] = useState<Attachment | null>(null);

  const iframeRef = useRef<HTMLIFrameElement>(null);
  const remoteMenuRef = useRef<HTMLDivElement>(null);
  const attemptedUrlsRef = useRef<Set<string>>(new Set());

  const allowOnce = Boolean(message?.id && allowOnceForMessageId === message.id);

  // Convert already-cached local paths returned by GET /api/messages/{id} into absolute URLs
  const resolvedRemoteMap = useMemo(() => {
    if (!initialCachedRemoteImages) return {} as Record<string, string>;
    const origin = window.location.origin;
    const mapped: Record<string, string> = {};
    for (const [origUrl, relPath] of Object.entries(initialCachedRemoteImages)) {
      try {
        mapped[origUrl] = new URL(relPath, origin).toString();
      } catch {
        mapped[origUrl] = relPath;
      }
    }
    return mapped;
  }, [initialCachedRemoteImages]);

  // Reset per-message view state when switching emails
  useEffect(() => {
    setPlainMode(false);
    setMoveOpen(false);
    setRemoteMenuOpen(false);
    setToExpanded(false);
    setCcExpanded(false);
    setMobileHeaderExpanded(false);
    setSavingEmailKey('');
    setSavingBatch(false);
    setCopiedEmailKey('');
    setPreviewAttachment(null);
    attemptedUrlsRef.current = new Set();
  }, [message?.id]);

  // Close remote options dropdown on outside click or Escape
  useEffect(() => {
    if (!remoteMenuOpen) return;
    const onPointerDown = (e: MouseEvent) => {
      if (remoteMenuRef.current && !remoteMenuRef.current.contains(e.target as Node)) {
        setRemoteMenuOpen(false);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setRemoteMenuOpen(false);
    };
    document.addEventListener('mousedown', onPointerDown);
    document.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('mousedown', onPointerDown);
      document.removeEventListener('keydown', onKeyDown);
    };
  }, [remoteMenuOpen]);

  const remoteInfo = useMemo(() => {
    return message?.bodyHtml ? extractRemoteImageInfo(message.bodyHtml) : { urls: [], domains: [] };
  }, [message?.bodyHtml]);

  const senderDomain = useMemo(() => {
    return extractSenderDomain(message?.fromEmail || '');
  }, [message?.fromEmail]);

  const senderDomainWhitelisted = useMemo(() => {
    if (!senderDomain) return false;
    return remoteImageRules.some((r) => r.kind === 'sender' && domainMatchesRule(senderDomain, r.domain));
  }, [senderDomain, remoteImageRules]);

  const { allowedRemoteUrls, blockedRemoteDomains } = useMemo(() => {
    if (!message || remoteInfo.urls.length === 0) {
      return { allowedRemoteUrls: [] as string[], blockedRemoteDomains: [] as string[] };
    }
    const allowed: string[] = [];
    const blockedHostSet = new Set<string>();
    for (const u of remoteInfo.urls) {
      if (allowOnce || isRemoteImageUrlAllowed(u, message.fromEmail, remoteImageRules)) {
        allowed.push(u);
      } else {
        const host = extractUrlHost(u);
        if (host) blockedHostSet.add(host);
      }
    }
    return {
      allowedRemoteUrls: allowed,
      blockedRemoteDomains: Array.from(blockedHostSet),
    };
  }, [message, remoteInfo.urls, allowOnce, remoteImageRules]);

  // Silently cache uncached allowed/whitelisted remote images to local disk in the background
  // for future opens, while the browser immediately renders allowed images directly (no waiting or false blocking).
  useEffect(() => {
    if (!message || plainMode || allowedRemoteUrls.length === 0) return;

    const missing = allowedRemoteUrls.filter(
      (u) => !resolvedRemoteMap[u] && !attemptedUrlsRef.current.has(u)
    );
    if (missing.length === 0) return;

    missing.forEach((u) => attemptedUrlsRef.current.add(u));
    api
      .cacheRemoteImages({
        accountId: message.accountId,
        urls: missing,
        senderEmail: message.fromEmail,
        allowOnce,
      })
      .catch(() => {
        // Non-fatal: browser already loads allowed images directly with no-referrer
      });
  }, [message?.id, message?.accountId, message?.fromEmail, plainMode, allowedRemoteUrls, allowOnce, resolvedRemoteMap]);

  const resolvedSignature = useMemo(() => {
    const cachedKey = Object.keys(resolvedRemoteMap).sort().join('|');
    const allowedKey = allowedRemoteUrls.slice().sort().join('|');
    return `${cachedKey}::${allowedKey}`;
  }, [resolvedRemoteMap, allowedRemoteUrls]);

  useEffect(() => {
    let active = true;
    const msgId = message?.id || '';
    if (!message?.bodyHtml || plainMode) {
      setHtmlRenderState({ messageId: msgId, srcDoc: '', fallbackToPlain: false });
      return;
    }
    sanitizeEmailDocument(message.bodyHtml, {
      resolvedMap: resolvedRemoteMap,
      allowedUrls: allowedRemoteUrls,
    })
      .then((cleanDoc) => {
        if (!active) return;
        if (!hasVisibleHTMLContent(cleanDoc)) {
          setHtmlRenderState({ messageId: msgId, srcDoc: '', fallbackToPlain: true });
          return;
        }
        setHtmlRenderState({
          messageId: msgId,
          srcDoc: buildEmailIframeSrcDoc(cleanDoc, darkMode),
          fallbackToPlain: false,
        });
      })
      .catch(() => {
        if (!active) return;
        setHtmlRenderState({ messageId: msgId, srcDoc: '', fallbackToPlain: true });
      });
    return () => {
      active = false;
    };
  }, [message?.id, message?.bodyHtml, resolvedSignature, plainMode, darkMode]);

  const handleWhitelistAction = async (domains: string[], kind: RemoteImageRuleKind) => {
    if (domains.length === 0) return;
    setSavingWhitelist(true);
    setRemoteMenuOpen(false);
    try {
      await onAddRemoteImageWhitelist(domains, kind);
    } finally {
      setSavingWhitelist(false);
    }
  };

  const accountFolders = useMemo(() => {
    if (!message) return [];
    const acc = accounts.find((a) => a.id === message.accountId);
    return (acc?.folders || []).filter((f) => f.id !== message.folderId && f.role !== 'all');
  }, [accounts, message]);

  const contactEmailSet = useMemo(() => {
    const s = new Set<string>();
    for (const c of contacts) {
      const em = (c.email || '').trim().toLowerCase();
      if (em) s.add(em);
    }
    return s;
  }, [contacts]);

  const senderInContacts = useMemo(() => {
    const email = (message?.fromEmail || '').trim().toLowerCase();
    return Boolean(email && contactEmailSet.has(email));
  }, [message?.fromEmail, contactEmailSet]);

  const unsavedRecipients = useMemo(() => {
    if (!message) return [] as Array<{ name: string; email: string }>;
    const seen = new Set<string>();
    const out: Array<{ name: string; email: string }> = [];
    for (const addr of [...(message.to || []), ...(message.cc || [])]) {
      const em = (addr.email || '').trim();
      const key = em.toLowerCase();
      if (!em || contactEmailSet.has(key) || seen.has(key)) continue;
      seen.add(key);
      const cleanName = addr.name && addr.name.trim().toLowerCase() !== key ? addr.name.trim() : '';
      out.push({ name: cleanName, email: em });
    }
    return out;
  }, [message, contactEmailSet]);

  const handleSaveSingleContact = async (name: string, email: string) => {
    const em = (email || '').trim();
    if (!em) return;
    const key = em.toLowerCase();
    const cleanName = name && name.trim().toLowerCase() !== key ? name.trim() : '';
    setSavingEmailKey(key);
    try {
      await onSaveSenderContact(cleanName, em);
    } finally {
      setSavingEmailKey((cur) => (cur === key ? '' : cur));
    }
  };

  const handleSaveAllUnsaved = async () => {
    if (unsavedRecipients.length === 0 || savingBatch) return;
    setSavingBatch(true);
    try {
      await onSaveBatchContacts(unsavedRecipients);
    } finally {
      setSavingBatch(false);
    }
  };

  const handleCopyEmail = (email: string) => {
    const em = (email || '').trim();
    if (!em) return;
    const key = em.toLowerCase();
    navigator.clipboard?.writeText(em).catch(() => {});
    setCopiedEmailKey(key);
    window.setTimeout(() => {
      setCopiedEmailKey((cur) => (cur === key ? '' : cur));
    }, 1500);
  };

  const downloadableAttachments = useMemo(() => {
    if (!message?.attachments) return [];
    return message.attachments.filter((a) => !a.isInline);
  }, [message?.attachments]);

  if (loading) {
    return (
      <main className="flex-1 flex flex-col min-w-0 h-full" style={{ background: 'var(--bg-app)' }}>
        {onMobileBack && (
          <div
            className="lg:hidden px-3 py-2.5 border-b flex items-center gap-2 shrink-0"
            style={{ borderColor: 'var(--border-subtle)', background: 'var(--bg-surface)' }}
          >
            <button
              type="button"
              onClick={onMobileBack}
              className="inline-flex items-center gap-1 px-2 py-1 rounded-lg text-xs font-medium cursor-pointer hover:bg-black/5 dark:hover:bg-white/5"
              style={{ color: 'var(--text-primary)' }}
            >
              <ArrowLeft size={16} />
              <span>返回列表</span>
            </button>
          </div>
        )}
        <div className="flex-1 flex items-center justify-center text-sm" style={{ color: 'var(--text-muted)' }}>
          正在读取邮件内容…
        </div>
      </main>
    );
  }

  if (!message) {
    return (
      <main className="flex-1 flex flex-col items-center justify-center p-8 text-center" style={{ background: 'var(--bg-app)' }}>
        <div
          className="w-16 h-16 rounded-2xl flex items-center justify-center mb-4"
          style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
        >
          <Mail size={32} />
        </div>
        <h2 className="text-lg font-semibold">
          {accounts.length === 0 ? '欢迎使用 WebMail' : '选择一封邮件开始阅读'}
        </h2>
        <p className="text-sm mt-1.5 max-w-md" style={{ color: 'var(--text-muted)' }}>
          {accounts.length === 0
            ? '支持 Outlook（OAuth 2.0）、Gmail（OAuth 2.0 / 应用专用密码）、QQ 邮箱与网易 163 邮箱，所有邮件本地缓存且支持全文检索。'
            : '使用键盘 J / K 快速切换邮件，C 快速写信，/ 搜索全文。'}
        </p>
        {accounts.length === 0 && (
          <button
            type="button"
            onClick={onOpenAddAccount}
            className="mt-5 inline-flex items-center gap-2 px-5 py-2.5 rounded-xl text-sm font-semibold text-white shadow cursor-pointer"
            style={{ background: 'var(--accent)' }}
          >
            <Plus size={16} />
            <span>添加第一个邮箱账号</span>
          </button>
        )}
      </main>
    );
  }

  return (
    <main className="flex-1 flex flex-col min-w-0 h-full" style={{ background: 'var(--bg-surface)' }}>
      {/* Thunderbird Action Toolbar */}
      <div
        className="px-2.5 sm:px-4 py-2 sm:py-2.5 border-b flex items-center justify-between gap-1.5 sm:gap-2 shrink-0"
        style={{ borderColor: 'var(--border-subtle)', background: 'var(--bg-app)' }}
      >
        <div className="flex items-center gap-1 sm:gap-1.5 flex-nowrap sm:flex-wrap overflow-x-auto no-scrollbar min-w-0 flex-1">
          {onMobileBack && (
            <button
              type="button"
              onClick={onMobileBack}
              aria-label="返回邮件列表"
              className="lg:hidden inline-flex items-center gap-1 px-2 py-1.5 rounded-lg text-xs font-semibold shrink-0 cursor-pointer hover:bg-black/5 dark:hover:bg-white/5"
              style={{ color: 'var(--accent)' }}
            >
              <ArrowLeft size={16} />
              <span>返回</span>
            </button>
          )}
          <ToolbarBtn icon={Reply} label="回复" onClick={() => onReply(message, false)} />
          <ToolbarBtn icon={ReplyAll} label="全部回复" compactOnMobile onClick={() => onReply(message, true)} />
          <ToolbarBtn icon={Forward} label="转发" compactOnMobile onClick={() => onForward(message)} />

          <div className="w-px h-5 mx-0.5 sm:mx-1 shrink-0" style={{ background: 'var(--border-strong)' }} />

          <ToolbarBtn
            icon={message.isSeen ? Mail : MailOpen}
            label={message.isSeen ? '标为未读' : '标为已读'}
            compactOnMobile
            onClick={() => onToggleSeen(message)}
          />
          <ToolbarBtn
            icon={Star}
            label={message.isFlagged ? '取消星标' : '加星标'}
            compactOnMobile
            active={message.isFlagged}
            onClick={() => onToggleStar(message)}
          />

          {/* Move to Folder Dropdown */}
          <div className="relative shrink-0">
            <ToolbarBtn icon={FolderInput} label="移动到" compactOnMobile onClick={() => setMoveOpen((v) => !v)} />
            {moveOpen && (
              <div
                className="absolute left-0 top-full mt-1 w-48 rounded-xl border shadow-xl py-1 z-30"
                style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-subtle)' }}
              >
                {accountFolders.length === 0 ? (
                  <div className="px-3 py-2 text-xs" style={{ color: 'var(--text-muted)' }}>
                    无可移动目标文件夹
                  </div>
                ) : (
                  accountFolders.map((f) => (
                    <button
                      key={f.id}
                      type="button"
                      onClick={() => {
                        setMoveOpen(false);
                        onMove(message, f.id);
                      }}
                      className="w-full text-left px-3 py-1.5 text-xs hover:bg-black/5 dark:hover:bg-white/5 cursor-pointer truncate"
                    >
                      {f.displayName}
                    </button>
                  ))
                )}
              </div>
            )}
          </div>

          <ToolbarBtn
            icon={message.folderRole === 'junk' ? ShieldCheck : ShieldAlert}
            label={message.folderRole === 'junk' ? '非垃圾' : '垃圾邮件'}
            compactOnMobile
            onClick={() => onMarkJunk(message, message.folderRole !== 'junk')}
          />

          <ToolbarBtn
            icon={Trash2}
            label={message.folderRole === 'trash' ? '永久删除' : '删除'}
            compactOnMobile
            danger
            onClick={() => onDelete(message)}
          />
        </div>

        {message.bodyHtml && (
          <button
            type="button"
            onClick={() => setPlainMode((v) => !v)}
            title={plainMode ? '切换到 HTML 视图' : '切换到纯文本视图'}
            className="inline-flex items-center gap-1 px-2 sm:px-2.5 py-1 rounded-md text-xs border cursor-pointer hover:bg-black/5 dark:hover:bg-white/5 shrink-0"
            style={{ borderColor: 'var(--border-subtle)', color: 'var(--text-secondary)' }}
          >
            <Code size={13} />
            <span className="hidden sm:inline">{plainMode ? 'HTML 视图' : '纯文本视图'}</span>
          </button>
        )}
      </div>

      {/* Email Header Card */}
      <div
        className="px-3.5 sm:px-6 py-3 sm:py-3.5 border-b shrink-0 space-y-2.5 max-h-[40dvh] overflow-y-auto lg:max-h-none lg:overflow-visible"
        style={{ borderColor: 'var(--border-subtle)' }}
      >
        <div className="flex items-start justify-between gap-2 sm:gap-4">
          <h1 className="text-[15.5px] sm:text-[17px] font-bold leading-snug break-words">{message.subject || '(无主题)'}</h1>
          <span
            className="text-[11px] px-2 py-0.5 rounded-full font-semibold shrink-0"
            style={{ background: `${message.accountColor}1E`, color: message.accountColor }}
          >
            {providerLabel(message.provider)} · {message.accountName}
          </span>
        </div>

        <div className="flex items-start gap-3">
          <div
            className="w-9 h-9 rounded-full flex items-center justify-center text-white font-bold text-xs shrink-0 mt-0.5"
            style={{ background: message.accountColor || 'var(--accent)' }}
          >
            {getInitials(message.fromName, message.fromEmail)}
          </div>
          <div className="flex-1 min-w-0 text-xs space-y-1.5">
            {/* Sender Row */}
            <div className="flex items-center justify-between gap-2 flex-wrap">
              <div className="flex items-center gap-1.5 flex-wrap min-w-0">
                <span className="text-sm font-semibold" style={{ color: 'var(--text-primary)' }}>
                  {message.fromName && message.fromName.trim().toLowerCase() !== (message.fromEmail || '').trim().toLowerCase()
                    ? message.fromName
                    : message.fromEmail}
                </span>
                {message.fromName &&
                  message.fromEmail &&
                  message.fromName.trim().toLowerCase() !== message.fromEmail.trim().toLowerCase() && (
                    <span style={{ color: 'var(--text-muted)' }}>
                      &lt;{message.fromEmail}&gt;
                    </span>
                  )}
                {message.fromEmail && (
                  senderInContacts ? (
                    <span
                      title="发件人已在通讯录中"
                      className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded-full text-[10.5px] bg-emerald-500/10 text-emerald-600 dark:text-emerald-400"
                    >
                      <UserCheck size={11} />
                      <span>已存通讯录</span>
                    </span>
                  ) : (
                    <button
                      type="button"
                      disabled={savingEmailKey === message.fromEmail.trim().toLowerCase()}
                      onClick={() => handleSaveSingleContact(message.fromName || '', message.fromEmail)}
                      title="将发件人收藏到通讯录"
                      className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded-full text-[10.5px] border cursor-pointer hover:border-blue-500 transition-colors disabled:opacity-60"
                      style={{
                        borderColor: 'var(--border-subtle)',
                        color: 'var(--accent)',
                        background: 'var(--bg-app)',
                      }}
                    >
                      {savingEmailKey === message.fromEmail.trim().toLowerCase() ? (
                        <Loader2 size={11} className="animate-spin" />
                      ) : (
                        <UserPlus size={11} />
                      )}
                      <span>收藏联系人</span>
                    </button>
                  )
                )}
              </div>
              <div className="flex items-center gap-2 shrink-0">
                {unsavedRecipients.length >= 2 && (
                  <button
                    type="button"
                    disabled={savingBatch}
                    onClick={handleSaveAllUnsaved}
                    title={`将本邮件中尚未收藏的 ${unsavedRecipients.length} 位收件人/抄送人一键加入通讯录`}
                    className={`${
                      mobileHeaderExpanded ? 'inline-flex' : 'hidden sm:inline-flex'
                    } items-center gap-1 px-2 py-0.5 rounded-full text-[10.5px] font-medium border cursor-pointer hover:border-blue-500 transition-colors disabled:opacity-60`}
                    style={{
                      borderColor: 'var(--border-subtle)',
                      color: 'var(--accent)',
                      background: 'var(--bg-app)',
                    }}
                  >
                    {savingBatch ? <Loader2 size={11} className="animate-spin" /> : <Users size={11} />}
                    <span>收藏全部收件人 ({unsavedRecipients.length})</span>
                  </button>
                )}
                <span className="tabular-nums" style={{ color: 'var(--text-muted)' }}>
                  {formatFullDate(message.date)}
                </span>
              </div>
            </div>

            {/* Mobile 1-line compact recipient summary (expands full To/Cc chips on tap) */}
            {(message.to?.length > 0 || message.cc?.length > 0) && (
              <div className="sm:hidden">
                <button
                  type="button"
                  onClick={() => setMobileHeaderExpanded((v) => !v)}
                  className="w-full flex items-center justify-between gap-2 text-left py-0.5 text-[11.5px] cursor-pointer"
                  style={{ color: 'var(--text-secondary)' }}
                >
                  <span className="truncate">
                    {(() => {
                      const allRecips = [...(message.to || []), ...(message.cc || [])];
                      const firstNames = allRecips
                        .slice(0, 2)
                        .map((a) => (a.name && a.name.trim() ? a.name.trim() : a.email))
                        .join('、');
                      return allRecips.length > 2
                        ? `收件人：${firstNames} 等 ${allRecips.length} 人`
                        : `收件人：${firstNames}`;
                    })()}
                  </span>
                  <span
                    className="inline-flex items-center gap-0.5 shrink-0 font-medium"
                    style={{ color: 'var(--accent)' }}
                  >
                    <span>{mobileHeaderExpanded ? '收起' : '详情'}</span>
                    {mobileHeaderExpanded ? <ChevronUp size={13} /> : <ChevronDown size={13} />}
                  </span>
                </button>
              </div>
            )}

            {/* To & Cc Recipient Chips (always visible on sm+, toggled via 详情 on mobile) */}
            <div className={`${mobileHeaderExpanded ? 'block' : 'hidden'} sm:block space-y-1.5`}>
              {message.to?.length > 0 && (
                <RecipientRow
                  label="收件人"
                  addresses={message.to}
                  expanded={toExpanded}
                  onToggleExpand={() => setToExpanded((v) => !v)}
                  contactEmailSet={contactEmailSet}
                  savingEmailKey={savingEmailKey}
                  copiedEmailKey={copiedEmailKey}
                  onSaveContact={handleSaveSingleContact}
                  onCopyEmail={handleCopyEmail}
                />
              )}
              {message.cc?.length > 0 && (
                <RecipientRow
                  label="抄送"
                  addresses={message.cc}
                  expanded={ccExpanded}
                  onToggleExpand={() => setCcExpanded((v) => !v)}
                  contactEmailSet={contactEmailSet}
                  savingEmailKey={savingEmailKey}
                  copiedEmailKey={copiedEmailKey}
                  onSaveContact={handleSaveSingleContact}
                  onCopyEmail={handleCopyEmail}
                />
              )}
            </div>
          </div>
        </div>

        {/* Thunderbird-style Junk Warning Banner */}
        {message.folderRole === 'junk' && (
          <div
            className="flex items-center justify-between gap-3 px-3.5 py-2 rounded-lg text-xs border"
            style={{
              background: 'rgba(239, 68, 68, 0.08)',
              borderColor: 'rgba(239, 68, 68, 0.3)',
              color: 'var(--text-primary)',
            }}
          >
            <div className="flex items-center gap-2">
              <ShieldAlert size={15} className="text-red-500 shrink-0" />
              <span>此邮件当前位于「垃圾邮件」文件夹中。如果这是正常邮件，可将其移回收件箱。</span>
            </div>
            <button
              type="button"
              onClick={() => onMarkJunk(message, false)}
              className="inline-flex items-center gap-1 px-2.5 py-1 rounded-md text-xs font-semibold bg-emerald-600 text-white shrink-0 cursor-pointer hover:bg-emerald-700"
            >
              <ShieldCheck size={13} />
              <span>这不是垃圾邮件</span>
            </button>
          </div>
        )}

        {/* Thunderbird-style Remote Content Privacy & Whitelist Banner */}
        {blockedRemoteDomains.length > 0 && !plainMode && (
          <div
            className="flex items-center justify-between gap-3 px-3.5 py-2 rounded-lg text-xs border flex-wrap"
            style={{
              background: 'rgba(245, 158, 11, 0.1)',
              borderColor: 'rgba(245, 158, 11, 0.35)',
              color: 'var(--text-primary)',
            }}
          >
            <div className="flex items-center gap-2 min-w-0 flex-1">
              <Shield size={15} className="text-amber-500 shrink-0" />
              <span className="leading-relaxed">
                为了保护您的隐私，WebMail 已阻止来自{' '}
                <code className="font-mono font-semibold">{blockedRemoteDomains[0]}</code>
                {blockedRemoteDomains.length > 1 ? ` 等 ${blockedRemoteDomains.length} 个域名` : ''} 的远程图片。
              </span>
            </div>

            <div className="flex items-center gap-2 shrink-0">
              <button
                type="button"
                disabled={savingWhitelist}
                onClick={() => setAllowOnceForMessageId(message.id)}
                className="inline-flex items-center gap-1 px-2.5 py-1 rounded-md text-xs font-medium border cursor-pointer hover:bg-black/5 dark:hover:bg-white/5 disabled:opacity-60"
                style={{
                  background: 'var(--bg-surface)',
                  borderColor: 'var(--border-strong)',
                  color: 'var(--text-primary)',
                }}
              >
                <ImageIcon size={13} />
                <span>仅本次显示</span>
              </button>

              <div className="relative" ref={remoteMenuRef}>
                <button
                  type="button"
                  disabled={savingWhitelist}
                  aria-haspopup="menu"
                  aria-expanded={remoteMenuOpen}
                  onClick={() => setRemoteMenuOpen((v) => !v)}
                  className="inline-flex items-center gap-1 px-2.5 py-1 rounded-md text-xs font-semibold bg-amber-500 text-white cursor-pointer hover:bg-amber-600 disabled:opacity-60"
                >
                  {savingWhitelist ? <Loader2 size={13} className="animate-spin" /> : <Globe size={13} />}
                  <span>白名单选项</span>
                  <ChevronDown size={13} />
                </button>

                {remoteMenuOpen && (
                  <div
                    role="menu"
                    className="absolute right-0 top-full mt-1.5 w-80 max-w-[90vw] rounded-xl border shadow-xl py-1.5 z-40"
                    style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-subtle)' }}
                  >
                    <div
                      className="px-3 py-1 text-[11px] font-medium"
                      style={{ color: 'var(--text-muted)' }}
                    >
                      设为域名白名单（后续自动下载缓存至本地）
                    </div>

                    {blockedRemoteDomains.length > 1 && (
                      <button
                        type="button"
                        role="menuitem"
                        onClick={() => handleWhitelistAction(blockedRemoteDomains, 'domain')}
                        className="w-full text-left px-3 py-2 text-xs font-semibold hover:bg-black/5 dark:hover:bg-white/5 cursor-pointer flex items-center gap-2"
                        style={{ color: 'var(--accent)' }}
                      >
                        <ShieldCheck size={14} className="shrink-0" />
                        <span>信任本邮件全部 {blockedRemoteDomains.length} 个图片域名</span>
                      </button>
                    )}

                    <div className="max-h-48 overflow-y-auto">
                      {blockedRemoteDomains.map((dom) => (
                        <button
                          key={dom}
                          type="button"
                          role="menuitem"
                          onClick={() => handleWhitelistAction([dom], 'domain')}
                          className="w-full text-left px-3 py-1.5 text-xs hover:bg-black/5 dark:hover:bg-white/5 cursor-pointer flex items-center gap-2"
                          style={{ color: 'var(--text-primary)' }}
                        >
                          <Globe size={13} className="shrink-0 text-amber-500" />
                          <span className="truncate">
                            允许图片域名 <code className="font-mono font-semibold">{dom}</code>
                          </span>
                        </button>
                      ))}
                    </div>

                    {senderDomain && !senderDomainWhitelisted && (
                      <>
                        <div className="my-1 border-t" style={{ borderColor: 'var(--border-subtle)' }} />
                        <div
                          className="px-3 py-1 text-[11px] font-medium"
                          style={{ color: 'var(--text-muted)' }}
                        >
                          按发件人域名信任
                        </div>
                        <button
                          type="button"
                          role="menuitem"
                          onClick={() => handleWhitelistAction([senderDomain], 'sender')}
                          className="w-full text-left px-3 py-1.5 text-xs hover:bg-black/5 dark:hover:bg-white/5 cursor-pointer flex items-center gap-2"
                          style={{ color: 'var(--text-primary)' }}
                        >
                          <Mail size={13} className="shrink-0 text-emerald-500" />
                          <span className="truncate">
                            允许发件人域名 <code className="font-mono font-semibold">@{senderDomain}</code>
                          </span>
                        </button>
                      </>
                    )}

                    <div className="my-1 border-t" style={{ borderColor: 'var(--border-subtle)' }} />
                    <button
                      type="button"
                      role="menuitem"
                      onClick={() => {
                        setRemoteMenuOpen(false);
                        onOpenRemoteImageSettings();
                      }}
                      className="w-full text-left px-3 py-1.5 text-xs hover:bg-black/5 dark:hover:bg-white/5 cursor-pointer flex items-center gap-2"
                      style={{ color: 'var(--text-secondary)' }}
                    >
                      <Settings size={13} className="shrink-0" />
                      <span>管理白名单与本地图片缓存…</span>
                    </button>
                  </div>
                )}
              </div>
            </div>
          </div>
        )}

        {/* Attachments Bar */}
        {downloadableAttachments.length > 0 && (
          <div className="flex items-center gap-2 flex-wrap pt-1">
            <span className="inline-flex items-center gap-1 text-xs font-medium" style={{ color: 'var(--text-muted)' }}>
              <Paperclip size={13} />
              附件 ({downloadableAttachments.length}):
            </span>
            {downloadableAttachments.map((att) => {
              const badge = previewBadgeMeta(att.filename, att.contentType);
              const canPreview = isAttachmentPreviewable(att.filename, att.contentType);
              return (
                <div
                  key={att.id}
                  className="inline-flex items-center rounded-lg border text-xs overflow-hidden transition-colors hover:border-blue-500"
                  style={{
                    background: 'var(--bg-app)',
                    borderColor: 'var(--border-subtle)',
                    color: 'var(--text-primary)',
                  }}
                >
                  {canPreview ? (
                    <button
                      type="button"
                      onClick={() => setPreviewAttachment(att)}
                      title={`点击在线预览：${att.filename}`}
                      className="inline-flex items-center gap-1.5 pl-2 pr-2 py-1 cursor-pointer hover:bg-black/5 dark:hover:bg-white/5"
                    >
                      <span
                        className="px-1.5 py-0.2 rounded text-[10px] font-bold leading-4 shrink-0"
                        style={{ background: badge.bg, color: badge.color }}
                      >
                        {badge.label}
                      </span>
                      <span className="max-w-[180px] truncate font-medium">{att.filename}</span>
                      <span style={{ color: 'var(--text-muted)' }}>({formatBytes(att.sizeBytes)})</span>
                      <Eye size={12} className="shrink-0 opacity-70" style={{ color: 'var(--accent)' }} />
                    </button>
                  ) : (
                    <a
                      href={`/api/attachments/${att.id}`}
                      download={att.filename}
                      className="inline-flex items-center gap-1.5 pl-2 pr-2 py-1 hover:bg-black/5 dark:hover:bg-white/5"
                    >
                      <span
                        className="px-1.5 py-0.2 rounded text-[10px] font-bold leading-4 shrink-0"
                        style={{ background: badge.bg, color: badge.color }}
                      >
                        {badge.label}
                      </span>
                      <span className="max-w-[180px] truncate">{att.filename}</span>
                      <span style={{ color: 'var(--text-muted)' }}>({formatBytes(att.sizeBytes)})</span>
                    </a>
                  )}
                  <a
                    href={`/api/attachments/${att.id}`}
                    download={att.filename}
                    title={`下载 ${att.filename}`}
                    aria-label={`下载 ${att.filename}`}
                    className="inline-flex items-center justify-center px-2 py-1 border-l hover:bg-black/5 dark:hover:bg-white/5 transition-colors"
                    style={{ borderColor: 'var(--border-subtle)', color: 'var(--accent)' }}
                  >
                    <Download size={12} />
                  </a>
                </div>
              );
            })}
          </div>
        )}
      </div>

      {/* Email Body Container */}
      <div className="flex-1 min-h-0 overflow-hidden flex flex-col">
        {message.bodyHtml &&
        !plainMode &&
        !(htmlRenderState.messageId === message.id && htmlRenderState.fallbackToPlain) ? (
          htmlRenderState.messageId === message.id && htmlRenderState.srcDoc ? (
            <iframe
              key={`${message.id}-${resolvedSignature}-${darkMode ? 'dark' : 'light'}`}
              ref={iframeRef}
              title="邮件正文"
              sandbox="allow-popups allow-popups-to-escape-sandbox"
              srcDoc={htmlRenderState.srcDoc}
              className="w-full flex-1 min-h-0 border-0"
              style={{ background: 'var(--bg-surface)' }}
            />
          ) : (
            <div className="flex-1 flex items-center justify-center text-xs" style={{ color: 'var(--text-muted)' }}>
              正在渲染邮件正文…
            </div>
          )
        ) : (
          <div className="flex-1 overflow-y-auto px-6 py-4">
            {message.bodyText && message.bodyText.trim() ? (
              <pre
                className="whitespace-pre-wrap font-sans text-sm leading-relaxed"
                style={{ color: 'var(--text-primary)' }}
              >
                {message.bodyText}
              </pre>
            ) : (
              <div className="text-sm py-2" style={{ color: 'var(--text-muted)' }}>
                {downloadableAttachments.length > 0
                  ? '（此邮件无正文内容，请查看上方附件）'
                  : message.snippet || '（此邮件没有正文内容）'}
              </div>
            )}
          </div>
        )}
      </div>
      <AttachmentPreviewModal
        attachment={previewAttachment}
        onClose={() => setPreviewAttachment(null)}
      />
    </main>
  );
};

const COLLAPSE_RECIPIENT_THRESHOLD = 10;
const COLLAPSE_RECIPIENT_PREVIEW = 8;
const MOBILE_RECIPIENT_PREVIEW = 2;

interface RecipientRowProps {
  label: string;
  addresses: Address[];
  expanded: boolean;
  onToggleExpand: () => void;
  contactEmailSet: Set<string>;
  savingEmailKey: string;
  copiedEmailKey: string;
  onSaveContact: (name: string, email: string) => void;
  onCopyEmail: (email: string) => void;
}

const RecipientRow: React.FC<RecipientRowProps> = ({
  label,
  addresses,
  expanded,
  onToggleExpand,
  contactEmailSet,
  savingEmailKey,
  copiedEmailKey,
  onSaveContact,
  onCopyEmail,
}) => {
  const isCompactScreen = typeof window !== 'undefined' && window.innerWidth < 640;
  const threshold = isCompactScreen ? MOBILE_RECIPIENT_PREVIEW : COLLAPSE_RECIPIENT_THRESHOLD;
  const previewCount = isCompactScreen ? MOBILE_RECIPIENT_PREVIEW : COLLAPSE_RECIPIENT_PREVIEW;
  const canCollapse = addresses.length > threshold;
  const visible = canCollapse && !expanded ? addresses.slice(0, previewCount) : addresses;
  const hiddenCount = addresses.length - visible.length;

  return (
    <div className="flex items-start gap-2">
      <span
        className="text-[11.5px] font-medium shrink-0 pt-0.5 select-none"
        style={{ color: 'var(--text-muted)', minWidth: '38px' }}
      >
        {label}:
      </span>
      <div className="flex-1 min-w-0 flex flex-wrap items-center gap-1">
        {visible.map((addr, idx) => {
          const email = (addr.email || '').trim();
          const key = email.toLowerCase();
          const rawName = (addr.name || '').trim();
          const hasDistinctName = Boolean(rawName && rawName.toLowerCase() !== key);
          const inContacts = Boolean(key && contactEmailSet.has(key));
          const isSaving = Boolean(key && savingEmailKey === key);
          const isCopied = Boolean(key && copiedEmailKey === key);

          return (
            <span
              key={`${key || rawName}-${idx}`}
              className="inline-flex items-center gap-1 pl-2 pr-1 py-0.5 rounded-full border text-[11.5px] leading-tight transition-colors"
              style={{
                background: 'var(--bg-app)',
                borderColor: inContacts ? 'rgba(16, 185, 129, 0.32)' : 'var(--border-subtle)',
                color: 'var(--text-primary)',
              }}
            >
              <button
                type="button"
                onClick={() => onCopyEmail(email)}
                title={email ? `点击复制邮箱：${email}` : rawName}
                className="inline-flex items-center gap-1 cursor-pointer hover:underline truncate max-w-[200px] sm:max-w-[260px]"
              >
                {hasDistinctName ? (
                  <>
                    <span className="font-medium truncate">{rawName}</span>
                    <span className="text-[10.5px] truncate" style={{ color: 'var(--text-muted)' }}>
                      &lt;{email}&gt;
                    </span>
                  </>
                ) : (
                  <span className="font-medium truncate">{email || rawName}</span>
                )}
                {isCopied && <Check size={11} className="text-emerald-500 shrink-0" />}
              </button>
              {email && (
                inContacts ? (
                  <span
                    title={`${rawName || email} 已在通讯录中`}
                    className="inline-flex items-center justify-center w-4 h-4 rounded-full text-emerald-600 dark:text-emerald-400 shrink-0"
                  >
                    <UserCheck size={11} />
                  </span>
                ) : (
                  <button
                    type="button"
                    disabled={isSaving}
                    onClick={() => onSaveContact(rawName, email)}
                    title={`收藏 ${rawName || email} 到通讯录`}
                    aria-label={`收藏 ${rawName || email} 到通讯录`}
                    className="inline-flex items-center justify-center w-4 h-4 rounded-full cursor-pointer hover:bg-blue-500/15 hover:text-blue-600 dark:hover:text-blue-400 transition-colors shrink-0 disabled:opacity-50"
                    style={{ color: 'var(--text-muted)' }}
                  >
                    {isSaving ? <Loader2 size={11} className="animate-spin" /> : <UserPlus size={11} />}
                  </button>
                )
              )}
            </span>
          );
        })}

        {canCollapse && (
          <button
            type="button"
            onClick={onToggleExpand}
            className="inline-flex items-center gap-0.5 px-2 py-0.5 rounded-full text-[11px] font-medium border cursor-pointer hover:bg-black/5 dark:hover:bg-white/5 transition-colors"
            style={{
              borderColor: 'var(--border-subtle)',
              color: 'var(--accent)',
              background: 'var(--bg-surface)',
            }}
          >
            {expanded ? (
              <>
                <ChevronUp size={12} />
                <span>收起</span>
              </>
            ) : (
              <>
                <ChevronDown size={12} />
                <span>+{hiddenCount} 人（共 {addresses.length} 人）</span>
              </>
            )}
          </button>
        )}
      </div>
    </div>
  );
};

interface ToolbarBtnProps {
  icon: React.ComponentType<{ size?: number; className?: string }>;
  label: string;
  active?: boolean;
  danger?: boolean;
  compactOnMobile?: boolean;
  onClick: () => void;
}

const ToolbarBtn: React.FC<ToolbarBtnProps> = ({ icon: Icon, label, active, danger, compactOnMobile, onClick }) => (
  <button
    type="button"
    title={label}
    aria-label={label}
    onClick={onClick}
    className={`inline-flex items-center gap-1.5 px-2 sm:px-2.5 py-1.5 rounded-lg text-xs font-medium transition-colors cursor-pointer shrink-0 whitespace-nowrap ${
      danger ? 'hover:bg-red-500/10 hover:text-red-500' : 'hover:bg-black/5 dark:hover:bg-white/5'
    }`}
    style={{ color: active ? '#f59e0b' : danger ? undefined : 'var(--text-primary)' }}
  >
    <Icon size={15} className={active ? 'fill-amber-400 text-amber-400' : ''} />
    <span className={compactOnMobile ? 'hidden sm:inline' : ''}>{label}</span>
  </button>
);
