import React, { useCallback, useEffect, useRef, useState } from 'react';
import {
  CheckCheck,
  FileEdit,
  Forward,
  Inbox,
  Loader2,
  Mail,
  MailOpen,
  Menu,
  Paperclip,
  PenSquare,
  RefreshCw,
  Reply,
  ReplyAll,
  Search,
  ShieldAlert,
  Star,
  Trash2,
  X,
} from 'lucide-react';
import type { ActiveSelection, Draft, MessageSummary } from '../types/mail';
import { formatListDate, providerLabel } from '../lib/format';
import { ContextMenu, type ContextMenuState } from './ContextMenu';

interface MessageListProps {
  selection: ActiveSelection;
  messages: MessageSummary[];
  drafts: Draft[];
  total: number;
  loading: boolean;
  selectedMessageId: string | null;
  searchQuery: string;
  filter: 'all' | 'unread' | 'starred' | 'attachments';
  searchInputRef: React.RefObject<HTMLInputElement | null>;
  onSearchChange: (q: string) => void;
  onFilterChange: (f: 'all' | 'unread' | 'starred' | 'attachments') => void;
  onSelectMessage: (msg: MessageSummary) => void;
  onToggleStar: (msg: MessageSummary, e: React.MouseEvent) => void;
  onToggleSeen: (msg: MessageSummary) => void;
  onReplyMessage: (msg: MessageSummary, replyAll: boolean) => void;
  onForwardMessage: (msg: MessageSummary) => void;
  onMarkJunk: (msg: MessageSummary, isJunk: boolean) => void;
  onDeleteMessage: (msg: MessageSummary) => void;
  onMarkAllRead: () => void;
  markingAllRead?: boolean;
  onOpenDraft: (draft: Draft) => void;
  onDeleteDraft: (id: string, e: React.MouseEvent) => void;
  onLoadMore: () => void;
  syncingAny?: boolean;
  onOpenMobileSidebar?: () => void;
  onMobileSyncAll?: () => void;
  onMobileCompose?: () => void;
}

const FILTERS: Array<{ id: 'all' | 'unread' | 'starred' | 'attachments'; label: string }> = [
  { id: 'all', label: '全部' },
  { id: 'unread', label: '未读' },
  { id: 'starred', label: '星标' },
  { id: 'attachments', label: '有附件' },
];

export const MessageList: React.FC<MessageListProps> = ({
  selection,
  messages,
  drafts,
  total,
  loading,
  selectedMessageId,
  searchQuery,
  filter,
  searchInputRef,
  onSearchChange,
  onFilterChange,
  onSelectMessage,
  onToggleStar,
  onToggleSeen,
  onReplyMessage,
  onForwardMessage,
  onMarkJunk,
  onDeleteMessage,
  onMarkAllRead,
  markingAllRead = false,
  onOpenDraft,
  onDeleteDraft,
  onLoadMore,
  syncingAny = false,
  onOpenMobileSidebar,
  onMobileSyncAll,
  onMobileCompose,
}) => {
  const showDrafts = selection.kind === 'unified' && selection.view === 'unified:drafts';
  const showAccountBadge = selection.kind === 'unified';
  const hasMore = messages.length < total;

  const scrollRef = useRef<HTMLDivElement | null>(null);
  const sentinelRef = useRef<HTMLDivElement | null>(null);
  const onLoadMoreRef = useRef(onLoadMore);
  onLoadMoreRef.current = onLoadMore;
  const [contextMenu, setContextMenu] = useState<ContextMenuState | null>(null);

  // Reset scroll to top when switching folder/view/filter
  const selectionKey =
    selection.kind === 'unified' ? `u:${selection.view}` : `f:${selection.folderId}`;
  useEffect(() => {
    if (scrollRef.current) {
      scrollRef.current.scrollTop = 0;
    }
  }, [selectionKey, filter]);

  // Reliable scroll-distance check (works across all browsers, zoom levels, and fast drags)
  const checkNearBottom = useCallback(() => {
    const el = scrollRef.current;
    if (!el || !hasMore || loading) return;
    const remaining = el.scrollHeight - el.scrollTop - el.clientHeight;
    if (remaining <= 320) {
      onLoadMoreRef.current();
    }
  }, [hasMore, loading]);

  // Trigger another page if the user is already sitting near the bottom after a page completes
  useEffect(() => {
    if (!hasMore || loading || messages.length === 0) return;
    const raf = requestAnimationFrame(() => checkNearBottom());
    return () => cancelAnimationFrame(raf);
  }, [hasMore, loading, messages.length, checkNearBottom]);

  // Viewport-based IntersectionObserver automatically handles any scroll container clipping
  useEffect(() => {
    const sentinel = sentinelRef.current;
    if (!sentinel || !hasMore || loading) return;

    const observer = new IntersectionObserver(
      (entries) => {
        if (entries[0]?.isIntersecting) {
          onLoadMoreRef.current();
        }
      },
      { root: null, rootMargin: '0px 0px 320px 0px', threshold: 0 }
    );
    observer.observe(sentinel);
    return () => observer.disconnect();
  }, [hasMore, loading, messages.length]);

  return (
    <section
      className="w-full flex flex-col lg:border-r h-full min-w-0"
      style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-subtle)' }}
    >
      {/* Folder Title & Search */}
      <div className="p-3 border-b space-y-2.5 shrink-0" style={{ borderColor: 'var(--border-subtle)' }}>
        <div className="flex items-center justify-between gap-2">
          <div className="flex items-center gap-2 min-w-0">
            {onOpenMobileSidebar && (
              <button
                type="button"
                onClick={onOpenMobileSidebar}
                aria-label="打开文件夹与账号菜单"
                className="lg:hidden p-1.5 -ml-1 rounded-lg cursor-pointer hover:bg-black/5 dark:hover:bg-white/5 shrink-0"
                style={{ color: 'var(--text-primary)' }}
              >
                <Menu size={19} />
              </button>
            )}
            <div className="min-w-0">
              <h1 className="text-[15px] font-bold truncate">{selection.title}</h1>
              {selection.kind === 'folder' && (
                <p className="text-[11px] truncate" style={{ color: 'var(--text-muted)' }}>
                  {selection.accountEmail}
                </p>
              )}
            </div>
          </div>
          <div className="flex items-center gap-1.5 shrink-0">
            <span className="text-xs" style={{ color: 'var(--text-muted)' }}>
              {total + (showDrafts ? drafts.length : 0)} 封
            </span>
            {onMobileSyncAll && (
              <button
                type="button"
                onClick={onMobileSyncAll}
                title="同步全部邮箱"
                aria-label="同步全部邮箱"
                className="lg:hidden p-1.5 rounded-lg cursor-pointer hover:bg-black/5 dark:hover:bg-white/5"
                style={{ color: 'var(--text-secondary)' }}
              >
                <RefreshCw size={16} className={syncingAny ? 'animate-spin text-blue-500' : ''} />
              </button>
            )}
            {onMobileCompose && (
              <button
                type="button"
                onClick={onMobileCompose}
                title="写邮件"
                aria-label="写邮件"
                className="lg:hidden inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg text-xs font-semibold text-white cursor-pointer"
                style={{ background: 'var(--accent)' }}
              >
                <PenSquare size={14} />
                <span>写信</span>
              </button>
            )}
          </div>
        </div>

        {/* Full-text Search Box */}
        <div className="relative">
          <Search
            size={14}
            className="absolute left-2.5 top-1/2 -translate-y-1/2"
            style={{ color: 'var(--text-muted)' }}
          />
          <input
            ref={searchInputRef}
            type="search"
            value={searchQuery}
            onChange={(e) => onSearchChange(e.target.value)}
            placeholder="全文搜索主题、发件人、正文… (按 / 聚焦)"
            className="w-full pl-8 pr-7 py-1.5 text-xs rounded-lg border outline-none focus:ring-2 focus:ring-blue-500/35"
            style={{
              background: 'var(--bg-app)',
              borderColor: 'var(--border-subtle)',
              color: 'var(--text-primary)',
            }}
          />
          {searchQuery && (
            <button
              type="button"
              onClick={() => onSearchChange('')}
              aria-label="清空搜索"
              className="absolute right-2 top-1/2 -translate-y-1/2 cursor-pointer"
              style={{ color: 'var(--text-muted)' }}
            >
              <X size={13} />
            </button>
          )}
        </div>

        {/* Quick Filter Chips + One-Click Mark All Read */}
        <div className="flex items-center justify-between gap-1.5">
          <div className="flex items-center gap-1.5 overflow-x-auto no-scrollbar">
            {FILTERS.map((f) => {
              const active = filter === f.id;
              return (
                <button
                  key={f.id}
                  type="button"
                  onClick={() => onFilterChange(f.id)}
                  className="px-2.5 py-1 rounded-md text-[11.5px] font-medium transition-colors cursor-pointer shrink-0"
                  style={{
                    background: active ? 'var(--accent-soft)' : 'transparent',
                    color: active ? 'var(--accent)' : 'var(--text-secondary)',
                  }}
                >
                  {f.label}
                </button>
              );
            })}
          </div>
          {!showDrafts && (
            <button
              type="button"
              onClick={onMarkAllRead}
              disabled={markingAllRead || total === 0}
              title={`将当前「${selection.title}」中所有未读邮件一键标为已读`}
              className="inline-flex items-center gap-1 px-2 py-1 rounded-md text-[11.5px] font-medium transition-colors cursor-pointer shrink-0 hover:bg-black/5 dark:hover:bg-white/10 disabled:opacity-45 disabled:cursor-not-allowed"
              style={{ color: 'var(--accent)' }}
            >
              {markingAllRead ? <Loader2 size={12.5} className="animate-spin" /> : <CheckCheck size={13.5} />}
              <span>全部已读</span>
            </button>
          )}
        </div>
      </div>

      {/* Scrollable Message List */}
      <div
        ref={scrollRef}
        onScroll={checkNearBottom}
        className="flex-1 min-h-0 overflow-y-auto divide-y"
        style={{ borderColor: 'var(--border-subtle)' }}
      >
        {/* Local Drafts Section when viewing Unified Drafts */}
        {showDrafts && drafts.length > 0 && (
          <div>
            <div
              className="px-3 py-1.5 text-[11px] font-semibold"
              style={{ background: 'var(--bg-app)', color: 'var(--text-muted)' }}
            >
              本地草稿 ({drafts.length})
            </div>
            {drafts.map((d) => (
              <div
                key={d.id}
                onClick={() => onOpenDraft(d)}
                className="px-3 py-2.5 cursor-pointer flex items-start gap-2 hover:bg-black/5 dark:hover:bg-white/5 border-b"
                style={{ borderColor: 'var(--border-subtle)' }}
              >
                <FileEdit size={15} className="mt-0.5 shrink-0 text-amber-500" />
                <div className="flex-1 min-w-0">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-[12.5px] font-semibold truncate">
                      {d.subject || '(无主题草稿)'}
                    </span>
                    <span className="text-[11px] shrink-0" style={{ color: 'var(--text-muted)' }}>
                      {formatListDate(d.updatedAt)}
                    </span>
                  </div>
                  <p className="text-xs truncate mt-0.5" style={{ color: 'var(--text-muted)' }}>
                    收件人: {d.to?.map((x) => x.email).join(', ') || '(未填写)'}
                  </p>
                </div>
                <button
                  type="button"
                  onClick={(e) => onDeleteDraft(d.id, e)}
                  title="删除草稿"
                  className="p-1 rounded hover:bg-red-500/15 text-red-500 cursor-pointer"
                >
                  <Trash2 size={13} />
                </button>
              </div>
            ))}
          </div>
        )}

        {loading && messages.length === 0 ? (
          <div className="p-8 text-center text-xs" style={{ color: 'var(--text-muted)' }}>
            正在加载邮件…
          </div>
        ) : messages.length === 0 && (!showDrafts || drafts.length === 0) ? (
          <div className="p-10 text-center space-y-2">
            <p className="text-sm font-medium" style={{ color: 'var(--text-secondary)' }}>
              {searchQuery ? '未找到匹配的邮件' : '此文件夹暂无邮件'}
            </p>
            <p className="text-xs" style={{ color: 'var(--text-muted)' }}>
              {searchQuery ? '尝试更换关键词或清除筛选条件' : '添加账号后点击左上角刷新即可同步最新邮件'}
            </p>
          </div>
        ) : (
          <>
            {messages.map((msg) => {
              const isSelected = msg.id === selectedMessageId;
              const unread = !msg.isSeen;
              return (
                <div
                  key={msg.id}
                  onClick={() => onSelectMessage(msg)}
                  onContextMenu={(e) => {
                    e.preventDefault();
                    const isJunk = msg.folderRole === 'junk';
                    const isTrash = msg.folderRole === 'trash';
                    setContextMenu({
                      x: e.clientX,
                      y: e.clientY,
                      title: msg.subject || '(无主题)',
                      items: [
                        {
                          id: 'toggle-seen',
                          label: msg.isSeen ? '标为未读' : '标为已读',
                          icon: msg.isSeen ? <Mail size={14} /> : <MailOpen size={14} />,
                          onSelect: () => onToggleSeen(msg),
                        },
                        {
                          id: 'toggle-star',
                          label: msg.isFlagged ? '取消星标' : '添加星标',
                          icon: <Star size={14} className={msg.isFlagged ? 'fill-amber-400 text-amber-400' : ''} />,
                          onSelect: () => onToggleStar(msg, e),
                        },
                        { id: 'div-reply', divider: true },
                        {
                          id: 'reply',
                          label: '回复发件人',
                          icon: <Reply size={14} />,
                          onSelect: () => onReplyMessage(msg, false),
                        },
                        {
                          id: 'reply-all',
                          label: '全部回复',
                          icon: <ReplyAll size={14} />,
                          onSelect: () => onReplyMessage(msg, true),
                        },
                        {
                          id: 'forward',
                          label: '转发邮件',
                          icon: <Forward size={14} />,
                          onSelect: () => onForwardMessage(msg),
                        },
                        { id: 'div-folder', divider: true },
                        {
                          id: 'junk',
                          label: isJunk ? '标为非垃圾邮件（移回收件箱）' : '标为垃圾邮件',
                          icon: isJunk ? <Inbox size={14} /> : <ShieldAlert size={14} />,
                          onSelect: () => onMarkJunk(msg, !isJunk),
                        },
                        ...(!showDrafts
                          ? [
                              {
                                id: 'mark-all-read',
                                label: `全部已读（${selection.title}）`,
                                icon: <CheckCheck size={14} />,
                                onSelect: onMarkAllRead,
                              },
                            ]
                          : []),
                        { id: 'div-del', divider: true },
                        {
                          id: 'delete',
                          label: isTrash ? '永久删除' : '移至已删除',
                          icon: <Trash2 size={14} />,
                          danger: true,
                          onSelect: () => onDeleteMessage(msg),
                        },
                      ],
                    });
                  }}
                  className="px-3.5 py-3 lg:px-3 lg:py-2.5 cursor-pointer transition-colors relative border-b"
                  style={{
                    background: isSelected ? 'var(--bg-selected)' : 'transparent',
                    borderColor: 'var(--border-subtle)',
                  }}
                >
                  {/* Unread left bar */}
                  {unread && (
                    <span
                      className="absolute left-0 top-2 bottom-2 w-[3px] rounded-r"
                      style={{ background: 'var(--accent)' }}
                    />
                  )}

                  <div className="flex items-center justify-between gap-2">
                    <div className="flex items-center gap-1.5 min-w-0">
                      {unread && (
                        <span className="w-2 h-2 rounded-full shrink-0" style={{ background: 'var(--accent)' }} />
                      )}
                      <span
                        className={`text-[13px] truncate ${unread ? 'font-bold' : 'font-medium'}`}
                        style={{ color: 'var(--text-primary)' }}
                      >
                        {msg.fromName || msg.fromEmail || '(未知发件人)'}
                      </span>
                    </div>
                    <div className="flex items-center gap-1.5 shrink-0">
                      {msg.hasAttachments && (
                        <Paperclip size={12} style={{ color: 'var(--text-muted)' }} />
                      )}
                      <span
                        className="text-[11px]"
                        style={{ color: unread ? 'var(--accent)' : 'var(--text-muted)', fontWeight: unread ? 600 : 400 }}
                      >
                        {formatListDate(msg.date)}
                      </span>
                    </div>
                  </div>

                  <div className="flex items-center justify-between gap-2 mt-0.5">
                    <div
                      className={`text-[12.5px] truncate ${unread ? 'font-semibold' : ''}`}
                      style={{ color: unread ? 'var(--text-primary)' : 'var(--text-secondary)' }}
                    >
                      {msg.subject || '(无主题)'}
                    </div>
                    <button
                      type="button"
                      onClick={(e) => onToggleStar(msg, e)}
                      aria-label={msg.isFlagged ? '取消星标' : '加星标'}
                      className="shrink-0 p-0.5 cursor-pointer"
                    >
                      <Star
                        size={13.5}
                        className={msg.isFlagged ? 'fill-amber-400 text-amber-400' : 'text-slate-400 hover:text-amber-400'}
                      />
                    </button>
                  </div>

                  <div className="flex items-center justify-between gap-2 mt-1">
                    <p className="text-[11.5px] truncate flex-1" style={{ color: 'var(--text-muted)' }}>
                      {msg.snippet || '（无正文预览）'}
                    </p>
                    {showAccountBadge && (
                      <span
                        className="text-[10px] px-1.5 py-0.5 rounded shrink-0 font-medium"
                        style={{
                          background: `${msg.accountColor}1A`,
                          color: msg.accountColor,
                        }}
                        title={`${msg.accountEmail} (${providerLabel(msg.provider)})`}
                      >
                        {msg.accountName}
                      </span>
                    )}
                  </div>
                </div>
              );
            })}

            {hasMore ? (
              <div ref={sentinelRef} className="p-3 text-center">
                <button
                  type="button"
                  onClick={onLoadMore}
                  disabled={loading}
                  className="inline-flex items-center gap-1.5 px-4 py-1.5 text-xs font-medium rounded-lg border cursor-pointer hover:bg-black/5 dark:hover:bg-white/5 disabled:opacity-70"
                  style={{ borderColor: 'var(--border-strong)', color: 'var(--text-secondary)' }}
                >
                  {loading && <Loader2 size={12} className="animate-spin" />}
                  <span>
                    {loading
                      ? `正在加载更多… (${messages.length}/${total})`
                      : `加载更多 (${messages.length}/${total})`}
                  </span>
                </button>
              </div>
            ) : (
              total > 50 && (
                <div className="py-3 text-center text-[11px]" style={{ color: 'var(--text-muted)' }}>
                  已加载全部 {total} 封邮件
                </div>
              )
            )}
          </>
        )}
      </div>
      <ContextMenu menu={contextMenu} onClose={() => setContextMenu(null)} />
    </section>
  );
};
