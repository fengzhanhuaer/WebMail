import React, { useCallback, useEffect, useRef, useState } from 'react';
import type {
  Account,
  ActiveSelection,
  ComposePrefill,
  Contact,
  Draft,
  MessageDetail,
  MessageSummary,
  RemoteImageRule,
  RemoteImageRuleKind,
  UnifiedCounts,
} from './types/mail';
import { api } from './lib/api';
import { formatFullDate } from './lib/format';
import { AuthScreen } from './components/AuthScreen';
import { Sidebar } from './components/Sidebar';
import { MessageList } from './components/MessageList';
import { ReadingPane } from './components/ReadingPane';
import { ComposeModal } from './components/ComposeModal';
import { AccountModal } from './components/AccountModal';
import { AccountManageModal } from './components/AccountManageModal';
import { ContactsModal } from './components/ContactsModal';
import { SettingsModal, type SettingsTab } from './components/SettingsModal';
import { LogsModal } from './components/LogsModal';
import { DeleteAccountModal } from './components/DeleteAccountModal';

const EMPTY_UNIFIED: UnifiedCounts = {
  inboxUnread: 0,
  inboxTotal: 0,
  starredTotal: 0,
  sentTotal: 0,
  draftsTotal: 0,
  trashTotal: 0,
  junkTotal: 0,
  junkUnread: 0,
};

export default function App() {
  // Auth state
  const [authLoading, setAuthLoading] = useState(true);
  const [authenticated, setAuthenticated] = useState(false);

  // Theme state
  const [darkMode, setDarkMode] = useState<boolean>(() => {
    const saved = localStorage.getItem('tw_theme');
    if (saved) return saved === 'dark';
    return window.matchMedia?.('(prefers-color-scheme: dark)').matches ?? false;
  });

  // Mail workspace state
  const [accounts, setAccounts] = useState<Account[]>([]);
  const [unified, setUnified] = useState<UnifiedCounts>(EMPTY_UNIFIED);
  const [selection, setSelection] = useState<ActiveSelection>({
    kind: 'unified',
    view: 'unified:inbox',
    title: '统一收件箱',
  });

  const [messages, setMessages] = useState<MessageSummary[]>([]);
  const [drafts, setDrafts] = useState<Draft[]>([]);
  const [totalMessages, setTotalMessages] = useState(0);
  const [listLoading, setListLoading] = useState(false);
  const [searchQuery, setSearchQuery] = useState('');
  const [debouncedSearch, setDebouncedSearch] = useState('');
  const [filter, setFilter] = useState<'all' | 'unread' | 'starred' | 'attachments'>('all');

  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [activeMessage, setActiveMessage] = useState<MessageDetail | null>(null);
  const [activeCachedImages, setActiveCachedImages] = useState<Record<string, string>>({});
  const [detailLoading, setDetailLoading] = useState(false);

  // Modals & Toast
  const [composeOpen, setComposeOpen] = useState(false);
  const [composePrefill, setComposePrefill] = useState<ComposePrefill | null>(null);
  const [addAccountOpen, setAddAccountOpen] = useState(false);
  const [managingAccount, setManagingAccount] = useState<Account | null>(null);
  const [contactsOpen, setContactsOpen] = useState(false);
  const [contacts, setContacts] = useState<Contact[]>([]);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [settingsInitialTab, setSettingsInitialTab] = useState<SettingsTab>('overview');
  const [remoteImageRules, setRemoteImageRules] = useState<RemoteImageRule[]>([]);
  const [logsOpen, setLogsOpen] = useState(false);
  const [deletingAccount, setDeletingAccount] = useState<Account | null>(null);
  const [mobileSidebarOpen, setMobileSidebarOpen] = useState(false);
  const [markingAllRead, setMarkingAllRead] = useState(false);
  const [toast, setToast] = useState<{ text: string; kind: 'info' | 'err' } | null>(null);

  const searchInputRef = useRef<HTMLInputElement | null>(null);
  const loadingMoreRef = useRef(false);
  const lastSyncRefreshRef = useRef(0);

  const showToast = useCallback((text: string, kind: 'info' | 'err' = 'info') => {
    setToast({ text, kind });
    if (kind !== 'err') {
      setTimeout(() => {
        setToast((prev) => (prev?.text === text ? null : prev));
      }, 4000);
    }
  }, []);

  // Apply theme
  useEffect(() => {
    document.documentElement.dataset.theme = darkMode ? 'dark' : 'light';
    localStorage.setItem('tw_theme', darkMode ? 'dark' : 'light');
  }, [darkMode]);

  // Check auth status on mount & handle OAuth callback query params
  useEffect(() => {
    api
      .authStatus()
      .then((res) => {
        setAuthenticated(res.authenticated);
      })
      .finally(() => setAuthLoading(false));

    const params = new URLSearchParams(window.location.search);
    const oauthState = params.get('oauth');
    const oauthMsg = params.get('msg');
    if (oauthState) {
      if (oauthState === 'success') {
        showToast(`OAuth 2.0 授权成功：${oauthMsg || '账号已添加并开始同步'}`);
      } else {
        showToast(`OAuth 2.0 授权失败：${oauthMsg || '未知错误'}`, 'err');
      }
      window.history.replaceState({}, '', '/');
    }
  }, [showToast]);

  // Listen for OAuth completion from new-tab callback (via postMessage, BroadcastChannel, and storage fallback)
  const lastOAuthEventTsRef = useRef<number>(0);
  useEffect(() => {
    const handleOAuthPayload = (payload: any) => {
      if (!payload || payload.type !== 'webmail:oauth_result') return;
      const ts = Number(payload.ts || 0);
      if (ts && ts <= lastOAuthEventTsRef.current) return;
      if (ts) lastOAuthEventTsRef.current = ts;

      if (payload.status === 'success') {
        showToast(`OAuth 2.0 授权成功：${payload.message || '账号已更新并开始同步'}`);
        setAddAccountOpen(false);
        api
          .listAccounts()
          .then((res) => setAccounts(res.accounts || []))
          .catch(() => {});
        api
          .getFolderSummary()
          .then((res) => setUnified(res.unified || EMPTY_UNIFIED))
          .catch(() => {});
      } else {
        showToast(`OAuth 2.0 授权失败：${payload.message || '未知错误'}`, 'err');
      }
    };

    const onMessage = (e: MessageEvent) => {
      if (e.origin !== window.location.origin) return;
      handleOAuthPayload(e.data);
    };
    const onStorage = (e: StorageEvent) => {
      if (e.key !== 'webmail_oauth_event' || !e.newValue) return;
      try {
        handleOAuthPayload(JSON.parse(e.newValue));
      } catch {
        // ignore
      }
    };

    window.addEventListener('message', onMessage);
    window.addEventListener('storage', onStorage);
    let bc: BroadcastChannel | null = null;
    if (typeof BroadcastChannel !== 'undefined') {
      try {
        bc = new BroadcastChannel('webmail_oauth');
        bc.onmessage = (ev) => handleOAuthPayload(ev.data);
      } catch {
        bc = null;
      }
    }
    return () => {
      window.removeEventListener('message', onMessage);
      window.removeEventListener('storage', onStorage);
      bc?.close();
    };
  }, [showToast]);

  // Debounce search query
  useEffect(() => {
    const t = setTimeout(() => setDebouncedSearch(searchQuery.trim()), 260);
    return () => clearTimeout(t);
  }, [searchQuery]);

  const refreshAccountsAndCounts = useCallback(async () => {
    try {
      const [accRes, sumRes] = await Promise.all([api.listAccounts(), api.getFolderSummary()]);
      setAccounts(accRes.accounts || []);
      setUnified(sumRes.unified || EMPTY_UNIFIED);
    } catch {
      // ignore
    }
  }, []);

  const refreshDrafts = useCallback(async () => {
    try {
      const res = await api.listDrafts();
      setDrafts(res.drafts || []);
    } catch {
      // ignore
    }
  }, []);

  const refreshRemoteImageWhitelist = useCallback(async () => {
    try {
      const res = await api.getRemoteImageWhitelist();
      setRemoteImageRules(res.rules || []);
    } catch {
      // ignore
    }
  }, []);

  const refreshContacts = useCallback(async () => {
    try {
      const res = await api.listContacts();
      setContacts(res.contacts || []);
    } catch {
      // ignore
    }
  }, []);

  const handleSaveSenderContact = useCallback(
    async (name: string, email: string) => {
      try {
        await api.createContact({ name, email });
        await refreshContacts();
        showToast(`已将 ${name || email} 收藏到通讯录`);
      } catch (err: any) {
        showToast(err.message || '保存联系人失败', 'err');
      }
    },
    [refreshContacts, showToast]
  );

  const handleSaveBatchContacts = useCallback(
    async (items: Array<{ name: string; email: string }>) => {
      const unique = new Map<string, { name: string; email: string }>();
      for (const item of items) {
        const email = (item.email || '').trim();
        if (!email) continue;
        const key = email.toLowerCase();
        if (!unique.has(key)) {
          unique.set(key, { name: (item.name || '').trim(), email });
        }
      }
      if (unique.size === 0) return;
      let saved = 0;
      for (const entry of unique.values()) {
        try {
          await api.createContact(entry);
          saved++;
        } catch {
          // continue saving remaining recipients
        }
      }
      await refreshContacts();
      if (saved > 0) {
        showToast(`已批量收藏 ${saved} 位联系人到通讯录`);
      } else {
        showToast('批量收藏联系人失败', 'err');
      }
    },
    [refreshContacts, showToast]
  );

  const handleComposeToContact = useCallback(
    (c: Contact) => {
      setComposePrefill({
        accountId: accounts[0]?.id,
        to: c.email,
      });
      setComposeOpen(true);
    },
    [accounts]
  );

  const handleAddRemoteImageWhitelist = useCallback(
    async (domains: string[], kind: RemoteImageRuleKind) => {
      try {
        const res = await api.addRemoteImageWhitelist(domains, kind);
        setRemoteImageRules(res.rules || []);
        const label = domains.length === 1 ? (kind === 'sender' ? `@${domains[0]}` : domains[0]) : `${domains.length} 个域名`;
        showToast(`已将 ${label} 加入白名单，后续将自动下载远程图片至本地`);
      } catch (err: any) {
        showToast(err.message || '添加域名白名单失败', 'err');
      }
    },
    [showToast]
  );

  const openSettingsAt = useCallback((tab: SettingsTab = 'overview') => {
    setSettingsInitialTab(tab);
    setSettingsOpen(true);
  }, []);

  const loadMessages = useCallback(
    async (offset = 0, append = false, preserveLoaded = false, silent = false) => {
      if (append && loadingMoreRef.current) return;
      if (append) loadingMoreRef.current = true;
      if (!silent) setListLoading(true);
      try {
        const res = await api.listMessages({
          view: selection.kind === 'unified' ? selection.view : undefined,
          folderId: selection.kind === 'folder' ? selection.folderId : undefined,
          q: debouncedSearch || undefined,
          filter,
          limit: 50,
          offset,
        });
        setMessages((prev) => {
          if (append) {
            const seen = new Set(prev.map((m) => m.id));
            const extra = res.messages.filter((m) => !seen.has(m.id));
            return [...prev, ...extra];
          }
          if (preserveLoaded && prev.length > 50) {
            // Merge freshly synced top page without discarding older pages the user already scrolled through
            const freshIds = new Set(res.messages.map((m) => m.id));
            const keptTail = prev.filter((m) => !freshIds.has(m.id));
            return [...res.messages, ...keptTail];
          }
          return res.messages;
        });
        setTotalMessages(append && res.messages.length === 0 ? offset : res.total);
      } catch (err: any) {
        if (!silent) showToast(err.message || '加载邮件列表失败', 'err');
      } finally {
        if (append) loadingMoreRef.current = false;
        if (!silent) setListLoading(false);
      }
    },
    [selection, debouncedSearch, filter, showToast]
  );

  const handleLoadMoreMessages = useCallback(() => {
    if (loadingMoreRef.current || listLoading || messages.length >= totalMessages) return;
    loadMessages(messages.length, true);
  }, [listLoading, messages.length, totalMessages, loadMessages]);

  // Load initial data when authenticated
  useEffect(() => {
    if (!authenticated) return;
    refreshAccountsAndCounts();
    refreshDrafts();
    refreshRemoteImageWhitelist();
    refreshContacts();
  }, [authenticated, refreshAccountsAndCounts, refreshDrafts, refreshRemoteImageWhitelist, refreshContacts]);

  useEffect(() => {
    if (!authenticated) return;
    loadMessages(0, false);
  }, [authenticated, loadMessages]);

  // Subscribe to Server-Sent Events for real-time sync updates
  useEffect(() => {
    if (!authenticated) return;
    const es = new EventSource('/api/events');
    es.addEventListener('mail', (ev: MessageEvent) => {
      try {
        const data = JSON.parse(ev.data);
        if (data.type === 'sync_start') {
          setAccounts((prev) =>
            prev.map((a) => (a.id === data.accountId ? { ...a, syncing: true } : a))
          );
        } else if (data.type === 'sync_progress') {
          const now = Date.now();
          if (now - lastSyncRefreshRef.current >= 2500) {
            lastSyncRefreshRef.current = now;
            refreshAccountsAndCounts();
            loadMessages(0, false, true, true);
          }
        } else if (data.type === 'sync_complete') {
          lastSyncRefreshRef.current = Date.now();
          refreshAccountsAndCounts();
          loadMessages(0, false, true, true);
          if (data.newCount > 0) {
            showToast(`同步完成，收到 ${data.newCount} 封新邮件`);
          }
        } else if (data.type === 'sync_error') {
          refreshAccountsAndCounts();
          showToast(`邮箱同步异常：${data.message}`, 'err');
        } else if (data.type === 'accounts_changed') {
          refreshAccountsAndCounts();
          loadMessages(0, false);
        }
      } catch {
        // ignore
      }
    });
    return () => es.close();
  }, [authenticated, refreshAccountsAndCounts, loadMessages, showToast]);

  const handleSelectMessage = useCallback(
    async (msg: MessageSummary) => {
      setSelectedId(msg.id);
      setDetailLoading(true);
      try {
        const res = await api.getMessage(msg.id, true);
        setActiveCachedImages(res.cachedRemoteImages || {});
        setActiveMessage(res.message);
        if (!msg.isSeen) {
          setMessages((prev) => prev.map((m) => (m.id === msg.id ? { ...m, isSeen: true } : m)));
          refreshAccountsAndCounts();
        }
      } catch (err: any) {
        showToast(err.message || '读取邮件失败', 'err');
      } finally {
        setDetailLoading(false);
      }
    },
    [refreshAccountsAndCounts, showToast]
  );

  // Thunderbird keyboard shortcuts (j/k, c, /)
  useEffect(() => {
    if (!authenticated) return;
    const onKeyDown = (e: KeyboardEvent) => {
      const tag = (e.target as HTMLElement)?.tagName;
      const isEditable =
        tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || (e.target as HTMLElement)?.isContentEditable;
      if (
        isEditable ||
        composeOpen ||
        addAccountOpen ||
        managingAccount ||
        contactsOpen ||
        settingsOpen ||
        logsOpen ||
        deletingAccount
      )
        return;

      if (e.key === '/') {
        e.preventDefault();
        searchInputRef.current?.focus();
      } else if (e.key === 'c') {
        e.preventDefault();
        setComposePrefill(null);
        setComposeOpen(true);
      } else if (e.key === 'j' || e.key === 'ArrowDown') {
        if (messages.length === 0) return;
        e.preventDefault();
        const idx = messages.findIndex((m) => m.id === selectedId);
        const next = messages[Math.min(messages.length - 1, idx + 1)];
        if (next && next.id !== selectedId) handleSelectMessage(next);
      } else if (e.key === 'k' || e.key === 'ArrowUp') {
        if (messages.length === 0) return;
        e.preventDefault();
        const idx = messages.findIndex((m) => m.id === selectedId);
        const prev = messages[Math.max(0, idx - 1)];
        if (prev && prev.id !== selectedId) handleSelectMessage(prev);
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [
    authenticated,
    composeOpen,
    addAccountOpen,
    managingAccount,
    contactsOpen,
    settingsOpen,
    logsOpen,
    deletingAccount,
    messages,
    selectedId,
    handleSelectMessage,
  ]);

  const handleToggleStar = async (msg: MessageSummary | MessageDetail, e?: React.MouseEvent) => {
    e?.stopPropagation();
    const nextVal = !msg.isFlagged;
    setMessages((prev) => prev.map((m) => (m.id === msg.id ? { ...m, isFlagged: nextVal } : m)));
    if (activeMessage?.id === msg.id) {
      setActiveMessage({ ...activeMessage, isFlagged: nextVal });
    }
    await api.updateFlags(msg.id, { isFlagged: nextVal });
    refreshAccountsAndCounts();
  };

  const handleToggleSeen = async (msg: MessageSummary) => {
    const nextVal = !msg.isSeen;
    setMessages((prev) => {
      if (filter === 'unread' && nextVal) {
        return prev.filter((m) => m.id !== msg.id);
      }
      return prev.map((m) => (m.id === msg.id ? { ...m, isSeen: nextVal } : m));
    });
    if (activeMessage?.id === msg.id) {
      setActiveMessage({ ...activeMessage, isSeen: nextVal });
    }
    await api.updateFlags(msg.id, { isSeen: nextVal });
    refreshAccountsAndCounts();
  };

  const handleMarkAllRead = async (
    scope: { view?: string; accountId?: string; folderId?: string },
    label: string
  ) => {
    if (markingAllRead) return;
    setMarkingAllRead(true);
    try {
      const res = await api.markAllRead(scope);
      const updated = res.updated || 0;
      if (updated === 0) {
        showToast(`「${label}」当前没有未读邮件`);
        return;
      }
      const matchesMsg = (m: MessageSummary) => {
        if (scope.folderId) return m.folderId === scope.folderId;
        if (scope.accountId) return m.accountId === scope.accountId;
        if (scope.view === 'unified:starred') return m.isFlagged;
        if (scope.view === 'unified:inbox') return m.folderRole === 'inbox';
        if (scope.view === 'unified:junk') return m.folderRole === 'junk';
        if (scope.view === 'unified:trash') return m.folderRole === 'trash';
        if (scope.view === 'unified:sent') return m.folderRole === 'sent';
        return true;
      };
      setMessages((prev) => {
        if (filter === 'unread') {
          return prev.filter((m) => !matchesMsg(m));
        }
        return prev.map((m) => (matchesMsg(m) ? { ...m, isSeen: true } : m));
      });
      if (activeMessage && matchesMsg(activeMessage)) {
        setActiveMessage({ ...activeMessage, isSeen: true });
      }
      await refreshAccountsAndCounts();
      showToast(`已将「${label}」中 ${updated} 封未读邮件全部标为已读`);
    } catch (err: any) {
      showToast(err.message || '一键已读失败', 'err');
    } finally {
      setMarkingAllRead(false);
    }
  };

  const handleMarkCurrentSelectionAllRead = () => {
    if (selection.kind === 'folder') {
      handleMarkAllRead({ folderId: selection.folderId }, selection.title);
    } else {
      handleMarkAllRead({ view: selection.view }, selection.title);
    }
  };

  const handleReplySummary = async (msg: MessageSummary, replyAll: boolean) => {
    try {
      const detail =
        activeMessage?.id === msg.id ? activeMessage : (await api.getMessage(msg.id, false)).message;
      handleReply(detail, replyAll);
    } catch (err: any) {
      showToast(err.message || '加载邮件正文失败', 'err');
    }
  };

  const handleForwardSummary = async (msg: MessageSummary) => {
    try {
      const detail =
        activeMessage?.id === msg.id ? activeMessage : (await api.getMessage(msg.id, false)).message;
      handleForward(detail);
    } catch (err: any) {
      showToast(err.message || '加载邮件正文失败', 'err');
    }
  };

  const handleMoveMessage = async (msg: MessageDetail, targetFolderId: string) => {
    try {
      await api.moveMessage(msg.id, targetFolderId);
      setMessages((prev) => prev.filter((m) => m.id !== msg.id));
      setActiveMessage(null);
      setSelectedId(null);
      refreshAccountsAndCounts();
      showToast('邮件已移动');
    } catch (err: any) {
      showToast(err.message || '移动失败', 'err');
    }
  };

  const handleMarkJunk = async (msg: MessageSummary, isJunk: boolean) => {
    try {
      await api.markJunk(msg.id, isJunk);
      setMessages((prev) => prev.filter((m) => m.id !== msg.id));
      if (activeMessage?.id === msg.id) {
        setActiveMessage(null);
        setSelectedId(null);
      }
      refreshAccountsAndCounts();
      showToast(isJunk ? '已标记为垃圾邮件并移至垃圾邮件文件夹' : '已标记为非垃圾邮件并移回收件箱');
    } catch (err: any) {
      showToast(err.message || '操作失败', 'err');
    }
  };

  const handleDeleteMessage = async (msg: MessageSummary) => {
    try {
      const permanent = msg.folderRole === 'trash';
      if (permanent && !window.confirm('确定要永久删除这封邮件吗？此操作无法撤销。')) return;
      await api.deleteMessage(msg.id, permanent);
      setMessages((prev) => prev.filter((m) => m.id !== msg.id));
      if (activeMessage?.id === msg.id) {
        setActiveMessage(null);
        setSelectedId(null);
      }
      refreshAccountsAndCounts();
      showToast(permanent ? '已永久删除邮件' : '已移至已删除');
    } catch (err: any) {
      showToast(err.message || '删除失败', 'err');
    }
  };

  const handleReply = (msg: MessageDetail, replyAll: boolean) => {
    const replyToAddr = msg.replyTo || msg.fromEmail;
    let ccList = '';
    if (replyAll) {
      const selfEmail = msg.accountEmail.toLowerCase();
      const others = [...(msg.to || []), ...(msg.cc || [])]
        .map((a) => a.email)
        .filter((e) => e && e.toLowerCase() !== selfEmail && e.toLowerCase() !== replyToAddr.toLowerCase());
      ccList = Array.from(new Set(others)).join(', ');
    }
    const subj = /^re:/i.test(msg.subject) ? msg.subject : `Re: ${msg.subject}`;
    const quote = `<br/><br/><blockquote><p>在 ${formatFullDate(msg.date)}，${msg.fromName || msg.fromEmail} 写道：</p>${
      msg.bodyHtml || `<pre>${msg.bodyText}</pre>`
    }</blockquote>`;

    setComposePrefill({
      accountId: msg.accountId,
      to: replyToAddr,
      cc: ccList,
      subject: subj,
      bodyHtml: quote,
      inReplyTo: msg.messageIdHeader,
      referencesHeader: [msg.referencesHeader, msg.messageIdHeader].filter(Boolean).join(' '),
    });
    setComposeOpen(true);
  };

  const handleForward = (msg: MessageDetail) => {
    const subj = /^fwd:/i.test(msg.subject) ? msg.subject : `Fwd: ${msg.subject}`;
    const quote = `<br/><br/><blockquote><p>---------- 转发邮件 ----------<br/>发件人: ${msg.fromName} &lt;${msg.fromEmail}&gt;<br/>日期: ${formatFullDate(msg.date)}<br/>主题: ${msg.subject}</p>${
      msg.bodyHtml || `<pre>${msg.bodyText}</pre>`
    }</blockquote>`;
    setComposePrefill({
      accountId: msg.accountId,
      subject: subj,
      bodyHtml: quote,
    });
    setComposeOpen(true);
  };

  const handleOpenDraft = (d: Draft) => {
    setComposePrefill({
      draftId: d.id,
      accountId: d.accountId,
      to: (d.to || []).map((x) => x.email).join(', '),
      cc: (d.cc || []).map((x) => x.email).join(', '),
      bcc: (d.bcc || []).map((x) => x.email).join(', '),
      subject: d.subject,
      bodyHtml: d.bodyHtml || d.bodyText,
      inReplyTo: d.inReplyTo,
      referencesHeader: d.referencesHeader,
    });
    setComposeOpen(true);
  };

  const handleDeleteDraft = async (id: string, e: React.MouseEvent) => {
    e.stopPropagation();
    await api.deleteDraft(id);
    refreshDrafts();
    refreshAccountsAndCounts();
  };

  const handleDeleteAccount = async (acc: Account) => {
    try {
      await api.deleteAccount(acc.id);
      setActiveMessage(null);
      setSelectedId(null);
      refreshAccountsAndCounts();
      loadMessages(0, false);
      showToast(`已移除账号 ${acc.email}`);
    } catch (err: any) {
      showToast(err.message || '移除失败', 'err');
    }
  };

  const handleReorderAccounts = async (accountIds: string[]) => {
    // Optimistically reorder in UI immediately
    setAccounts((prev) => {
      const byId = new Map(prev.map((a) => [a.id, a]));
      const ordered: Account[] = [];
      for (const id of accountIds) {
        const item = byId.get(id);
        if (item) ordered.push(item);
      }
      for (const a of prev) {
        if (!accountIds.includes(a.id)) ordered.push(a);
      }
      return ordered;
    });
    try {
      await api.reorderAccounts(accountIds);
    } catch (err: any) {
      showToast(err.message || '保存账号顺序失败', 'err');
      refreshAccountsAndCounts();
    }
  };

  const handleLogout = async () => {
    await api.authLogout();
    setAuthenticated(false);
    setActiveMessage(null);
    setSelectedId(null);
  };

  if (authLoading) {
    return (
      <div className="h-screen flex items-center justify-center text-sm" style={{ color: 'var(--text-muted)' }}>
        正在启动 WebMail…
      </div>
    );
  }

  if (!authenticated) {
    return (
      <AuthScreen
        onAuthenticated={() => {
          setAuthenticated(true);
        }}
      />
    );
  }

  const syncingAny = accounts.some((a) => a.syncing);
  const hasMobileDetail = Boolean(selectedId || activeMessage || detailLoading);

  return (
    <div className="h-dvh w-screen flex overflow-hidden relative">
      <Sidebar
        accounts={accounts}
        unified={unified}
        selection={selection}
        darkMode={darkMode}
        syncingAny={syncingAny}
        mobileOpen={mobileSidebarOpen}
        onCloseMobile={() => setMobileSidebarOpen(false)}
        onSelect={(sel) => {
          setSelection(sel);
          setSelectedId(null);
          setActiveMessage(null);
        }}
        onCompose={() => {
          setComposePrefill(null);
          setComposeOpen(true);
        }}
        onSyncAll={() => {
          api.syncAll();
          showToast('已开始同步全部邮箱…');
        }}
        onSyncAccount={(id) => {
          api.syncAccount(id);
          showToast('正在后台同步邮箱…');
        }}
        onMarkAllRead={handleMarkAllRead}
        onManageAccount={(acc) => setManagingAccount(acc)}
        onReorderAccounts={handleReorderAccounts}
        onDeleteAccount={(acc) => setDeletingAccount(acc)}
        onOpenAddAccount={() => setAddAccountOpen(true)}
        onOpenContacts={() => setContactsOpen(true)}
        onOpenSettings={() => openSettingsAt('overview')}
        onOpenLogs={() => setLogsOpen(true)}
        onToggleTheme={() => setDarkMode((d) => !d)}
        onLogout={handleLogout}
      />

      <div className={`${hasMobileDetail ? 'hidden lg:flex' : 'flex'} w-full lg:w-[360px] shrink-0 h-full min-w-0`}>
        <MessageList
          selection={selection}
          messages={messages}
          drafts={drafts}
          total={totalMessages}
          loading={listLoading}
          selectedMessageId={selectedId}
          searchQuery={searchQuery}
          filter={filter}
          searchInputRef={searchInputRef}
          syncingAny={syncingAny}
          onOpenMobileSidebar={() => setMobileSidebarOpen(true)}
          onMobileSyncAll={() => {
            api.syncAll();
            showToast('已开始同步全部邮箱…');
          }}
          onMobileCompose={() => {
            setComposePrefill(null);
            setComposeOpen(true);
          }}
          onSearchChange={setSearchQuery}
          onFilterChange={setFilter}
          onSelectMessage={handleSelectMessage}
          onToggleStar={handleToggleStar}
          onToggleSeen={handleToggleSeen}
          onReplyMessage={handleReplySummary}
          onForwardMessage={handleForwardSummary}
          onMarkJunk={handleMarkJunk}
          onDeleteMessage={handleDeleteMessage}
          onMarkAllRead={handleMarkCurrentSelectionAllRead}
          markingAllRead={markingAllRead}
          onOpenDraft={handleOpenDraft}
          onDeleteDraft={handleDeleteDraft}
          onLoadMore={handleLoadMoreMessages}
        />
      </div>

      <div className={`${hasMobileDetail ? 'flex' : 'hidden lg:flex'} flex-1 min-w-0 h-full`}>
        <ReadingPane
          message={activeMessage}
          initialCachedRemoteImages={activeCachedImages}
          loading={detailLoading}
          accounts={accounts}
          darkMode={darkMode}
          contacts={contacts}
          remoteImageRules={remoteImageRules}
          onAddRemoteImageWhitelist={handleAddRemoteImageWhitelist}
          onOpenRemoteImageSettings={() => openSettingsAt('remoteImages')}
          onSaveSenderContact={handleSaveSenderContact}
          onSaveBatchContacts={handleSaveBatchContacts}
          onReply={handleReply}
          onForward={handleForward}
          onToggleSeen={handleToggleSeen}
          onToggleStar={handleToggleStar}
          onMove={handleMoveMessage}
          onMarkJunk={handleMarkJunk}
          onDelete={handleDeleteMessage}
          onOpenAddAccount={() => setAddAccountOpen(true)}
          onMobileBack={() => {
            setSelectedId(null);
            setActiveMessage(null);
          }}
        />
      </div>

      <ComposeModal
        open={composeOpen}
        accounts={accounts}
        contacts={contacts}
        prefill={composePrefill}
        onClose={() => setComposeOpen(false)}
        onSent={(msg) => showToast(msg)}
        onDraftSaved={() => {
          refreshDrafts();
          refreshAccountsAndCounts();
        }}
        onContactsRefresh={refreshContacts}
      />

      <AccountModal
        open={addAccountOpen}
        onClose={() => setAddAccountOpen(false)}
        onCreated={() => {
          refreshAccountsAndCounts();
          showToast('邮箱账号已添加，正在同步文件夹与最新邮件…');
        }}
        onOpenSettings={() => openSettingsAt('overview')}
      />

      <AccountManageModal
        account={managingAccount}
        onClose={() => setManagingAccount(null)}
        onUpdated={(msg) => {
          refreshAccountsAndCounts();
          showToast(msg);
        }}
        onSyncAccount={(id) => {
          api.syncAccount(id);
          showToast('正在后台同步邮箱…');
        }}
        onOpenOAuthSettings={() => openSettingsAt('oauth')}
        onContactsChanged={setContacts}
      />

      <ContactsModal
        open={contactsOpen}
        accounts={accounts}
        onClose={() => setContactsOpen(false)}
        onComposeTo={handleComposeToContact}
        onManageAccount={(acc) => setManagingAccount(acc)}
        onContactsChanged={setContacts}
        onToast={showToast}
      />

      <SettingsModal
        open={settingsOpen}
        initialTab={settingsInitialTab}
        onClose={() => setSettingsOpen(false)}
        onSaved={(msg) => showToast(msg)}
        onWhitelistChanged={(rules) => setRemoteImageRules(rules)}
      />

      <LogsModal open={logsOpen} onClose={() => setLogsOpen(false)} />

      <DeleteAccountModal
        account={deletingAccount}
        onClose={() => setDeletingAccount(null)}
        onConfirmDelete={handleDeleteAccount}
      />

      {toast && (
        <div
          role="status"
          className={`fixed bottom-4 left-4 right-4 sm:left-auto sm:bottom-5 sm:right-5 z-50 sm:max-w-lg px-4 py-3 rounded-xl text-xs font-medium shadow-xl border flex items-start gap-3 ${
            toast.kind === 'err'
              ? 'bg-red-600 text-white border-red-500'
              : 'bg-slate-900 text-white dark:bg-slate-100 dark:text-slate-900 border-black/10'
          }`}
        >
          <span className="flex-1 break-all select-text leading-relaxed">{toast.text}</span>
          {toast.kind === 'err' && (
            <button
              type="button"
              onClick={() => {
                setLogsOpen(true);
                setToast(null);
              }}
              className="px-2 py-0.5 rounded bg-white/20 hover:bg-white/30 text-white shrink-0 cursor-pointer"
            >
              查看日志
            </button>
          )}
          <button
            type="button"
            onClick={() => setToast(null)}
            aria-label="关闭提示"
            className="opacity-80 hover:opacity-100 shrink-0 cursor-pointer font-bold"
          >
            ✕
          </button>
        </div>
      )}
    </div>
  );
}
