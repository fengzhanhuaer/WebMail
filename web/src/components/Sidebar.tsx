import React, { useState } from 'react';
import {
  AlertCircle,
  Archive,
  ArrowDown,
  ArrowUp,
  BookUser,
  CheckCheck,
  ChevronDown,
  ChevronRight,
  FileText,
  Folder as FolderIcon,
  FolderOpen,
  GripVertical,
  Inbox,
  LogOut,
  Mail,
  Moon,
  PenSquare,
  Plus,
  RefreshCw,
  ScrollText,
  Send,
  Settings,
  ShieldAlert,
  SlidersHorizontal,
  Star,
  Sun,
  Trash2,
  X,
} from 'lucide-react';
import type { Account, ActiveSelection, Folder, UnifiedCounts } from '../types/mail';
import { providerLabel } from '../lib/format';
import { ContextMenu, type ContextMenuState } from './ContextMenu';

interface SidebarProps {
  accounts: Account[];
  unified: UnifiedCounts;
  selection: ActiveSelection;
  darkMode: boolean;
  syncingAny: boolean;
  mobileOpen?: boolean;
  onCloseMobile?: () => void;
  onSelect: (sel: ActiveSelection) => void;
  onCompose: () => void;
  onSyncAll: () => void;
  onSyncAccount: (accountId: string) => void;
  onMarkAllRead: (scope: { view?: string; accountId?: string; folderId?: string }, label: string) => void;
  onManageAccount: (account: Account) => void;
  onReorderAccounts: (accountIds: string[]) => void;
  onDeleteAccount: (account: Account) => void;
  onOpenAddAccount: () => void;
  onOpenContacts: () => void;
  onOpenSettings: () => void;
  onOpenLogs: () => void;
  onToggleTheme: () => void;
  onLogout: () => void;
}

type UnifiedCountKey = keyof UnifiedCounts;

const UNIFIED_ITEMS: Array<{
  view: string;
  label: string;
  icon: React.ComponentType<{ size?: number; className?: string }>;
  countKey?: UnifiedCountKey;
  accent?: boolean;
}> = [
  { view: 'unified:inbox', label: '统一收件箱', icon: Inbox, countKey: 'inboxUnread', accent: true },
  { view: 'unified:starred', label: '星标邮件', icon: Star },
  { view: 'unified:sent', label: '已发送', icon: Send },
  { view: 'unified:drafts', label: '草稿箱', icon: FileText, countKey: 'draftsTotal' },
  { view: 'unified:junk', label: '垃圾邮件', icon: ShieldAlert, countKey: 'junkUnread' },
  { view: 'unified:trash', label: '已删除', icon: Trash2 },
];

function folderIcon(role: Folder['role']) {
  switch (role) {
    case 'inbox':
      return Inbox;
    case 'sent':
      return Send;
    case 'drafts':
      return FileText;
    case 'trash':
      return Trash2;
    case 'junk':
      return ShieldAlert;
    case 'archive':
      return Archive;
    default:
      return FolderIcon;
  }
}

export const Sidebar: React.FC<SidebarProps> = ({
  accounts,
  unified,
  selection,
  darkMode,
  syncingAny,
  mobileOpen = false,
  onCloseMobile,
  onSelect,
  onCompose,
  onSyncAll,
  onSyncAccount,
  onMarkAllRead,
  onManageAccount,
  onReorderAccounts,
  onDeleteAccount,
  onOpenAddAccount,
  onOpenContacts,
  onOpenSettings,
  onOpenLogs,
  onToggleTheme,
  onLogout,
}) => {
  const [expanded, setExpanded] = useState<Record<string, boolean>>({});
  const [draggingId, setDraggingId] = useState<string | null>(null);
  const [dragOverId, setDragOverId] = useState<string | null>(null);
  const [reordering, setReordering] = useState(false);
  const [contextMenu, setContextMenu] = useState<ContextMenuState | null>(null);

  const toggleAccount = (id: string) => {
    setExpanded((prev) => ({ ...prev, [id]: !prev[id] }));
  };

  const moveAccountByIndex = (fromIdx: number, toIdx: number) => {
    if (fromIdx === toIdx || fromIdx < 0 || toIdx < 0 || fromIdx >= accounts.length || toIdx >= accounts.length) {
      return;
    }
    const next = accounts.map((a) => a.id);
    const [moved] = next.splice(fromIdx, 1);
    next.splice(toIdx, 0, moved);
    onReorderAccounts(next);
  };

  const handleDropOnAccount = (targetId: string) => {
    if (!draggingId || draggingId === targetId) {
      setDraggingId(null);
      setDragOverId(null);
      return;
    }
    const fromIdx = accounts.findIndex((a) => a.id === draggingId);
    const toIdx = accounts.findIndex((a) => a.id === targetId);
    moveAccountByIndex(fromIdx, toIdx);
    setDraggingId(null);
    setDragOverId(null);
  };

  const closeThen = (fn: () => void) => () => {
    onCloseMobile?.();
    fn();
  };

  return (
    <>
      {/* Mobile Drawer Backdrop */}
      {mobileOpen && (
        <div
          onClick={onCloseMobile}
          aria-hidden="true"
          className="fixed inset-0 z-40 bg-black/45 backdrop-blur-[2px] lg:hidden"
        />
      )}

      <aside
        className={`${
          mobileOpen ? 'translate-x-0' : '-translate-x-full'
        } lg:translate-x-0 fixed inset-y-0 left-0 z-50 w-[min(300px,85vw)] shadow-2xl lg:static lg:z-auto lg:w-[252px] lg:shadow-none shrink-0 flex flex-col border-r select-none h-full transition-transform duration-200 ease-out`}
        style={{ background: 'var(--bg-sidebar)', borderColor: 'var(--border-subtle)' }}
      >
        {/* Brand + Sync Header */}
        <div className="px-3.5 pt-3.5 pb-2.5 flex items-center justify-between">
          <div className="flex items-center gap-2">
            <div
              className="w-7 h-7 rounded-lg flex items-center justify-center text-white shadow-sm"
              style={{ background: 'linear-gradient(135deg, #0ea5e9, #2563eb)' }}
            >
              <Mail size={15} />
            </div>
            <span className="font-bold text-[15px] tracking-tight">WebMail</span>
          </div>
          <div className="flex items-center gap-1">
            <button
              type="button"
              onClick={onSyncAll}
              title="同步所有邮箱"
              className="p-1.5 rounded-lg transition-colors cursor-pointer hover:bg-black/10 dark:hover:bg-white/10"
              style={{ color: 'var(--text-secondary)' }}
            >
              <RefreshCw size={15} className={syncingAny ? 'animate-spin text-blue-500' : ''} />
            </button>
            {onCloseMobile && (
              <button
                type="button"
                onClick={onCloseMobile}
                aria-label="关闭侧边栏"
                className="lg:hidden p-1.5 rounded-lg transition-colors cursor-pointer hover:bg-black/10 dark:hover:bg-white/10"
                style={{ color: 'var(--text-secondary)' }}
              >
                <X size={16} />
              </button>
            )}
          </div>
        </div>

        {/* Primary Compose Button */}
        <div className="px-3 pb-3">
          <button
            type="button"
            onClick={closeThen(onCompose)}
            className="w-full flex items-center justify-center gap-2 py-2.5 px-3 rounded-xl text-sm font-semibold text-white shadow-sm transition-all cursor-pointer active:scale-[0.99]"
            style={{ background: 'var(--accent)' }}
          >
            <PenSquare size={16} />
            <span>写邮件</span>
          </button>
        </div>

      {/* Scrollable Tree */}
      <div className="flex-1 overflow-y-auto px-2 pb-3 space-y-4">
        {/* Unified Folders (Thunderbird signature feature) */}
        <div>
          <div
            className="px-2 pb-1 text-[11px] font-semibold uppercase tracking-wider"
            style={{ color: 'var(--text-muted)' }}
          >
            统一文件夹
          </div>
          <nav className="space-y-0.5">
            {UNIFIED_ITEMS.map((item) => {
              const Icon = item.icon;
              const isActive = selection.kind === 'unified' && selection.view === item.view;
              const count = item.countKey ? unified[item.countKey] || 0 : 0;
              return (
                <button
                  key={item.view}
                  type="button"
                  onClick={() => {
                    onCloseMobile?.();
                    onSelect({ kind: 'unified', view: item.view, title: item.label });
                  }}
                  onContextMenu={(e) => {
                    e.preventDefault();
                    setContextMenu({
                      x: e.clientX,
                      y: e.clientY,
                      title: item.label,
                      items: [
                        ...(item.view !== 'unified:drafts'
                          ? [
                              {
                                id: 'mark-all-read',
                                label: '全部标为已读',
                                icon: <CheckCheck size={14} />,
                                onSelect: () => onMarkAllRead({ view: item.view }, item.label),
                              },
                            ]
                          : []),
                        {
                          id: 'open',
                          label: '打开此视图',
                          icon: <FolderOpen size={14} />,
                          onSelect: () => {
                            onCloseMobile?.();
                            onSelect({ kind: 'unified', view: item.view, title: item.label });
                          },
                        },
                        { id: 'div-1', divider: true },
                        {
                          id: 'sync-all',
                          label: '同步全部邮箱',
                          icon: <RefreshCw size={14} />,
                          onSelect: onSyncAll,
                        },
                      ],
                    });
                  }}
                  className="w-full flex items-center gap-2.5 px-2.5 py-1.5 rounded-lg text-[13px] transition-colors cursor-pointer"
                  style={{
                    background: isActive ? 'var(--bg-selected)' : 'transparent',
                    color: isActive ? 'var(--accent)' : 'var(--text-primary)',
                    fontWeight: isActive || (item.accent && count > 0) ? 600 : 400,
                  }}
                >
                  <Icon size={15} className="shrink-0" />
                  <span className="truncate flex-1 text-left">{item.label}</span>
                  {count > 0 && (
                    <span
                      className="text-[11px] px-1.5 py-0.5 rounded-full font-semibold leading-none"
                      style={{
                        background: item.accent ? 'var(--accent)' : 'var(--border-subtle)',
                        color: item.accent ? '#fff' : 'var(--text-secondary)',
                      }}
                    >
                      {count > 999 ? '999+' : count}
                    </span>
                  )}
                </button>
              );
            })}
          </nav>
        </div>

        {/* Per-Account Folder Trees */}
        <div>
          <div className="px-2 pb-1 flex items-center justify-between">
            <span
              className="text-[11px] font-semibold uppercase tracking-wider"
              style={{ color: 'var(--text-muted)' }}
            >
              邮箱账号 ({accounts.length})
            </span>
            <div className="flex items-center gap-0.5">
              {accounts.length > 1 && (
                <button
                  type="button"
                  onClick={() => setReordering((v) => !v)}
                  title={reordering ? '完成排序' : '调整账号排列顺序（也可直接拖拽）'}
                  className="px-1.5 py-0.5 rounded text-[10.5px] font-medium hover:bg-black/10 dark:hover:bg-white/10 cursor-pointer"
                  style={{
                    color: reordering ? 'var(--accent)' : 'var(--text-muted)',
                    background: reordering ? 'var(--accent-soft)' : 'transparent',
                  }}
                >
                  {reordering ? '完成' : '排序'}
                </button>
              )}
              <button
                type="button"
                onClick={onOpenAddAccount}
                title="添加邮箱账号"
                className="p-0.5 rounded hover:bg-black/10 dark:hover:bg-white/10 cursor-pointer"
                style={{ color: 'var(--accent)' }}
              >
                <Plus size={15} />
              </button>
            </div>
          </div>

          {accounts.length === 0 ? (
            <button
              type="button"
              onClick={onOpenAddAccount}
              className="w-full mt-1 p-3 rounded-xl border border-dashed text-xs text-center transition-colors cursor-pointer hover:border-blue-500"
              style={{ borderColor: 'var(--border-strong)', color: 'var(--text-secondary)' }}
            >
              + 添加 Outlook / Gmail / QQ / 163 邮箱
            </button>
          ) : (
            <div className="space-y-1.5">
              {accounts.map((acc, idx) => {
                const isExpanded = !!expanded[acc.id];
                const visibleFolders = (acc.folders || []).filter((f) => f.role !== 'all');
                const inboxUnread = visibleFolders.find((f) => f.role === 'inbox')?.unreadCount ?? 0;
                const isDragOver = dragOverId === acc.id && draggingId !== acc.id;
                return (
                  <div
                    key={acc.id}
                    draggable={accounts.length > 1}
                    onDragStart={(e) => {
                      setDraggingId(acc.id);
                      e.dataTransfer.effectAllowed = 'move';
                      e.dataTransfer.setData('text/plain', acc.id);
                    }}
                    onDragOver={(e) => {
                      if (!draggingId || draggingId === acc.id) return;
                      e.preventDefault();
                      e.dataTransfer.dropEffect = 'move';
                      setDragOverId(acc.id);
                    }}
                    onDragLeave={() => {
                      if (dragOverId === acc.id) setDragOverId(null);
                    }}
                    onDrop={(e) => {
                      e.preventDefault();
                      handleDropOnAccount(acc.id);
                    }}
                    onDragEnd={() => {
                      setDraggingId(null);
                      setDragOverId(null);
                    }}
                    className={draggingId === acc.id ? 'opacity-50' : ''}
                    style={{
                      borderTop: isDragOver ? '2px solid var(--accent)' : '2px solid transparent',
                    }}
                  >
                    <div
                      onContextMenu={(e) => {
                        e.preventDefault();
                        setContextMenu({
                          x: e.clientX,
                          y: e.clientY,
                          title: acc.email,
                          items: [
                            {
                              id: 'mark-account-read',
                              label: '此账号全部标为已读',
                              icon: <CheckCheck size={14} />,
                              onSelect: () => onMarkAllRead({ accountId: acc.id }, acc.email),
                            },
                            {
                              id: 'toggle-expand',
                              label: isExpanded ? '折叠文件夹' : '展开文件夹',
                              icon: isExpanded ? <ChevronRight size={14} /> : <ChevronDown size={14} />,
                              onSelect: () => toggleAccount(acc.id),
                            },
                            {
                              id: 'sync-account',
                              label: '立即同步此账号',
                              icon: <RefreshCw size={14} />,
                              onSelect: () => onSyncAccount(acc.id),
                            },
                            {
                              id: 'manage-account',
                              label: '账号设置与存储',
                              icon: <SlidersHorizontal size={14} />,
                              onSelect: closeThen(() => onManageAccount(acc)),
                            },
                            { id: 'div-del', divider: true },
                            {
                              id: 'delete-account',
                              label: '移除此账号',
                              icon: <Trash2 size={14} />,
                              danger: true,
                              onSelect: closeThen(() => onDeleteAccount(acc)),
                            },
                          ],
                        });
                      }}
                      className="group flex items-center gap-1 px-1.5 py-1 rounded-lg hover:bg-black/5 dark:hover:bg-white/5"
                    >
                      {reordering ? (
                        <span className="cursor-grab p-0.5" style={{ color: 'var(--text-muted)' }} title="拖拽调整顺序">
                          <GripVertical size={13} />
                        </span>
                      ) : (
                        <button
                          type="button"
                          onClick={() => toggleAccount(acc.id)}
                          aria-expanded={isExpanded}
                          className="p-0.5 cursor-pointer"
                          style={{ color: 'var(--text-muted)' }}
                        >
                          {isExpanded ? <ChevronDown size={13} /> : <ChevronRight size={13} />}
                        </button>
                      )}
                      <span
                        className="w-2.5 h-2.5 rounded-full shrink-0"
                        style={{ backgroundColor: acc.color }}
                        title={providerLabel(acc.provider)}
                      />
                      <button
                        type="button"
                        onClick={() => toggleAccount(acc.id)}
                        aria-expanded={isExpanded}
                        className="flex-1 min-w-0 text-left cursor-pointer"
                      >
                        <div className="text-[12.5px] font-semibold truncate">{acc.displayName}</div>
                        <div className="text-[10.5px] truncate" style={{ color: 'var(--text-muted)' }}>
                          {acc.email}
                        </div>
                      </button>
                      {!reordering && !isExpanded && inboxUnread > 0 && (
                        <span
                          className="text-[10.5px] font-semibold px-1.5 py-0.5 rounded-full shrink-0 group-hover:hidden"
                          style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
                          title={`收件箱未读 ${inboxUnread} 封`}
                        >
                          {inboxUnread}
                        </span>
                      )}
                      {reordering ? (
                        <div className="flex items-center gap-0.5 shrink-0">
                          <button
                            type="button"
                            disabled={idx === 0}
                            onClick={() => moveAccountByIndex(idx, idx - 1)}
                            title="上移"
                            className="p-1 rounded hover:bg-black/10 dark:hover:bg-white/10 cursor-pointer disabled:opacity-30"
                            style={{ color: 'var(--text-primary)' }}
                          >
                            <ArrowUp size={12} />
                          </button>
                          <button
                            type="button"
                            disabled={idx === accounts.length - 1}
                            onClick={() => moveAccountByIndex(idx, idx + 1)}
                            title="下移"
                            className="p-1 rounded hover:bg-black/10 dark:hover:bg-white/10 cursor-pointer disabled:opacity-30"
                            style={{ color: 'var(--text-primary)' }}
                          >
                            <ArrowDown size={12} />
                          </button>
                        </div>
                      ) : (
                        <>
                          {acc.lastError && (
                            <button
                              type="button"
                              onClick={() => onManageAccount(acc)}
                              title={`同步异常: ${acc.lastError}（点击查看详情与重新授权）`}
                              className="text-red-500 shrink-0 cursor-pointer"
                            >
                              <AlertCircle size={13} />
                            </button>
                          )}
                          <button
                            type="button"
                            onClick={closeThen(() => onManageAccount(acc))}
                            title="账号设置、授权与存储容量"
                            className="opacity-85 lg:opacity-0 lg:group-hover:opacity-100 focus:opacity-100 p-1 rounded hover:bg-black/10 dark:hover:bg-white/10 cursor-pointer transition-opacity"
                            style={{ color: 'var(--text-secondary)' }}
                          >
                            <SlidersHorizontal size={12} />
                          </button>
                          <button
                            type="button"
                            onClick={() => onSyncAccount(acc.id)}
                            title="同步此账号"
                            className="opacity-85 lg:opacity-0 lg:group-hover:opacity-100 focus:opacity-100 p-1 rounded hover:bg-black/10 dark:hover:bg-white/10 cursor-pointer transition-opacity"
                            style={{ color: 'var(--text-secondary)' }}
                          >
                            <RefreshCw size={12} className={acc.syncing ? 'animate-spin opacity-100 text-blue-500' : ''} />
                          </button>
                          <button
                            type="button"
                            onClick={closeThen(() => onDeleteAccount(acc))}
                            title="移除此账号"
                            className="opacity-85 lg:opacity-0 lg:group-hover:opacity-100 focus:opacity-100 p-1 rounded hover:bg-red-500/15 text-red-500 cursor-pointer transition-opacity"
                          >
                            <Trash2 size={12} />
                          </button>
                        </>
                      )}
                    </div>

                    {isExpanded && (
                      <div className="pl-5 pr-1 mt-0.5 space-y-0.5">
                        {visibleFolders.length === 0 ? (
                          <div className="text-[11px] py-1 px-2" style={{ color: 'var(--text-muted)' }}>
                            {acc.syncing ? '正在同步文件夹…' : '暂无文件夹，点击刷新同步'}
                          </div>
                        ) : (
                          visibleFolders.map((folder) => {
                            const Icon = folderIcon(folder.role);
                            const isActive = selection.kind === 'folder' && selection.folderId === folder.id;
                            return (
                              <button
                                key={folder.id}
                                type="button"
                                onClick={() => {
                                  onCloseMobile?.();
                                  onSelect({
                                    kind: 'folder',
                                    accountId: acc.id,
                                    folderId: folder.id,
                                    title: folder.displayName,
                                    accountEmail: acc.email,
                                  });
                                }}
                                onContextMenu={(e) => {
                                  e.preventDefault();
                                  setContextMenu({
                                    x: e.clientX,
                                    y: e.clientY,
                                    title: `${acc.displayName} · ${folder.displayName}`,
                                    items: [
                                      {
                                        id: 'mark-folder-read',
                                        label: '此文件夹全部标为已读',
                                        icon: <CheckCheck size={14} />,
                                        disabled: folder.unreadCount === 0,
                                        onSelect: () =>
                                          onMarkAllRead({ folderId: folder.id }, `${acc.displayName} / ${folder.displayName}`),
                                      },
                                      {
                                        id: 'open-folder',
                                        label: '打开文件夹',
                                        icon: <FolderOpen size={14} />,
                                        onSelect: () => {
                                          onCloseMobile?.();
                                          onSelect({
                                            kind: 'folder',
                                            accountId: acc.id,
                                            folderId: folder.id,
                                            title: folder.displayName,
                                            accountEmail: acc.email,
                                          });
                                        },
                                      },
                                      { id: 'div-sync', divider: true },
                                      {
                                        id: 'sync-acc',
                                        label: '同步此账号',
                                        icon: <RefreshCw size={14} />,
                                        onSelect: () => onSyncAccount(acc.id),
                                      },
                                    ],
                                  });
                                }}
                                className="w-full flex items-center gap-2 px-2 py-1.5 lg:py-1 rounded-md text-[12.5px] transition-colors cursor-pointer"
                                style={{
                                  background: isActive ? 'var(--bg-selected)' : 'transparent',
                                  color: isActive ? 'var(--accent)' : 'var(--text-secondary)',
                                  fontWeight: isActive || folder.unreadCount > 0 ? 600 : 400,
                                }}
                              >
                                <Icon size={13.5} className="shrink-0" />
                                <span className="truncate flex-1 text-left">{folder.displayName}</span>
                                {folder.unreadCount > 0 && (
                                  <span
                                    className="text-[10.5px] font-semibold"
                                    style={{ color: isActive ? 'var(--accent)' : 'var(--text-primary)' }}
                                  >
                                    {folder.unreadCount}
                                  </span>
                                )}
                              </button>
                            );
                          })
                        )}
                      </div>
                    )}
                  </div>
                );
              })}
            </div>
          )}
        </div>
      </div>

      {/* Bottom Utility Bar */}
      <div
        className="px-2.5 py-2 border-t flex items-center justify-between gap-1"
        style={{ borderColor: 'var(--border-subtle)' }}
      >
        <button
          type="button"
          onClick={closeThen(onOpenAddAccount)}
          className="flex items-center gap-1.5 px-2 py-1.5 rounded-lg text-xs font-medium transition-colors cursor-pointer hover:bg-black/5 dark:hover:bg-white/5"
          style={{ color: 'var(--text-secondary)' }}
        >
          <Plus size={14} />
          <span>添加账号</span>
        </button>
        <div className="flex items-center gap-0.5">
          <button
            type="button"
            onClick={closeThen(onOpenContacts)}
            title="通讯录"
            className="p-1.5 rounded-lg transition-colors cursor-pointer hover:bg-black/5 dark:hover:bg-white/5"
            style={{ color: 'var(--text-secondary)' }}
          >
            <BookUser size={15} />
          </button>
          <button
            type="button"
            onClick={onToggleTheme}
            title={darkMode ? '切换到浅色模式' : '切换到深色模式'}
            className="p-1.5 rounded-lg transition-colors cursor-pointer hover:bg-black/5 dark:hover:bg-white/5"
            style={{ color: 'var(--text-secondary)' }}
          >
            {darkMode ? <Sun size={15} /> : <Moon size={15} />}
          </button>
          <button
            type="button"
            onClick={closeThen(onOpenLogs)}
            title="查看运行日志"
            className="p-1.5 rounded-lg transition-colors cursor-pointer hover:bg-black/5 dark:hover:bg-white/5"
            style={{ color: 'var(--text-secondary)' }}
          >
            <ScrollText size={15} />
          </button>
          <button
            type="button"
            onClick={closeThen(onOpenSettings)}
            title="系统与 OAuth 设置"
            className="p-1.5 rounded-lg transition-colors cursor-pointer hover:bg-black/5 dark:hover:bg-white/5"
            style={{ color: 'var(--text-secondary)' }}
          >
            <Settings size={15} />
          </button>
          <button
            type="button"
            onClick={closeThen(onLogout)}
            title="锁定退出"
            className="p-1.5 rounded-lg transition-colors cursor-pointer hover:bg-red-500/10 hover:text-red-500"
            style={{ color: 'var(--text-secondary)' }}
          >
            <LogOut size={15} />
          </button>
        </div>
      </div>
    </aside>
    <ContextMenu menu={contextMenu} onClose={() => setContextMenu(null)} />
    </>
  );
};
