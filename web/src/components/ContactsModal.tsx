import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  AlertCircle,
  BookUser,
  CheckCircle2,
  CloudDownload,
  Download,
  Edit3,
  Loader2,
  Mail,
  Plus,
  Search,
  Tag,
  Trash2,
  UserPlus,
  X,
} from 'lucide-react';
import type { Account, Contact, RemoteContactSyncResult } from '../types/mail';
import { api } from '../lib/api';
import { getInitials } from '../lib/format';
import { ModalDialog } from './ModalDialog';

interface ContactsModalProps {
  open: boolean;
  accounts: Account[];
  onClose: () => void;
  onComposeTo: (contact: Contact) => void;
  onManageAccount: (account: Account) => void;
  onContactsChanged: (contacts: Contact[]) => void;
  onToast: (msg: string, kind?: 'info' | 'err') => void;
}

export const ContactsModal: React.FC<ContactsModalProps> = ({
  open,
  accounts,
  onClose,
  onComposeTo,
  onManageAccount,
  onContactsChanged,
  onToast,
}) => {
  const [contacts, setContacts] = useState<Contact[]>([]);
  const [groups, setGroups] = useState<string[]>([]);
  const [loading, setLoading] = useState(false);
  const [importing, setImporting] = useState(false);
  const [syncingRemote, setSyncingRemote] = useState(false);
  const [syncAccountId, setSyncAccountId] = useState<string>('');
  const [syncResults, setSyncResults] = useState<RemoteContactSyncResult[] | null>(null);
  const [query, setQuery] = useState('');
  const [activeGroup, setActiveGroup] = useState<string>('');

  // Add / Edit form state
  const [editorOpen, setEditorOpen] = useState(false);
  const [editingId, setEditingId] = useState<string | null>(null);
  const [formName, setFormName] = useState('');
  const [formEmail, setFormEmail] = useState('');
  const [formGroup, setFormGroup] = useState('');
  const [formNotes, setFormNotes] = useState('');
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');

  const onContactsChangedRef = useRef(onContactsChanged);
  onContactsChangedRef.current = onContactsChanged;

  const loadContacts = useCallback(async () => {
    setLoading(true);
    try {
      const res = await api.listContacts();
      setContacts(res.contacts || []);
      setGroups(res.groups || []);
      onContactsChangedRef.current(res.contacts || []);
    } catch (err: any) {
      setError(err.message || '加载通讯录失败');
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    if (!open) return;
    setError('');
    setSyncResults(null);
    setEditorOpen(false);
    setEditingId(null);
    loadContacts();
  }, [open, loadContacts]);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    return contacts.filter((c) => {
      if (activeGroup && c.groupName !== activeGroup) return false;
      if (!q) return true;
      return (
        c.name.toLowerCase().includes(q) ||
        c.email.toLowerCase().includes(q) ||
        c.groupName.toLowerCase().includes(q) ||
        c.notes.toLowerCase().includes(q)
      );
    });
  }, [contacts, query, activeGroup]);

  const openCreateForm = () => {
    setEditingId(null);
    setFormName('');
    setFormEmail('');
    setFormGroup(activeGroup || '');
    setFormNotes('');
    setError('');
    setEditorOpen(true);
  };

  const openEditForm = (c: Contact) => {
    setEditingId(c.id);
    setFormName(c.name);
    setFormEmail(c.email);
    setFormGroup(c.groupName || '');
    setFormNotes(c.notes || '');
    setError('');
    setEditorOpen(true);
  };

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    if (!formEmail.trim()) {
      setError('请输入联系人邮箱地址');
      return;
    }
    setSaving(true);
    try {
      if (editingId) {
        await api.updateContact(editingId, {
          name: formName.trim(),
          email: formEmail.trim(),
          groupName: formGroup.trim(),
          notes: formNotes.trim(),
        });
        onToast('联系人已更新');
      } else {
        await api.createContact({
          name: formName.trim(),
          email: formEmail.trim(),
          groupName: formGroup.trim(),
          notes: formNotes.trim(),
        });
        onToast('联系人已添加到通讯录');
      }
      setEditorOpen(false);
      await loadContacts();
    } catch (err: any) {
      setError(err.message || '保存联系人失败');
    } finally {
      setSaving(false);
    }
  };

  const handleDelete = async (c: Contact) => {
    if (!window.confirm(`确定要从通讯录删除「${c.name || c.email}」吗？`)) return;
    try {
      await api.deleteContact(c.id);
      await loadContacts();
      onToast(`已删除联系人 ${c.name || c.email}`);
    } catch (err: any) {
      setError(err.message || '删除失败');
    }
  };

  const handleImportFromMail = async () => {
    setImporting(true);
    setError('');
    try {
      const res = await api.importContactsFromMail();
      setContacts(res.contacts || []);
      setGroups(res.groups || []);
      onContactsChanged(res.contacts || []);
      onToast(`扫描了 ${res.scanned} 封本地邮件，新增 ${res.imported} 位联系人`);
    } catch (err: any) {
      setError(err.message || '从邮件提取联系人失败');
    } finally {
      setImporting(false);
    }
  };

  const handleSyncRemote = async () => {
    if (accounts.length === 0) {
      setError('请先添加邮箱账号后再同步远程通讯录');
      return;
    }
    setSyncingRemote(true);
    setError('');
    setSyncResults(null);
    try {
      const res = await api.syncRemoteContacts(syncAccountId || undefined);
      setContacts(res.contacts || []);
      setGroups(res.groups || []);
      setSyncResults(res.results || []);
      onContactsChanged(res.contacts || []);
      const okCount = (res.results || []).filter((r) => r.ok).length;
      if (okCount > 0) {
        onToast(`远程通讯录同步完成：共新增 ${res.totalAdded} 位、更新 ${res.totalUpdated} 位联系人`);
      }
    } catch (err: any) {
      setError(err.message || '同步远程通讯录失败');
    } finally {
      setSyncingRemote(false);
    }
  };

  const protocolLabel = (proto: string) => {
    switch (proto) {
      case 'google-people':
        return 'Google People API';
      case 'microsoft-graph':
        return 'Microsoft Graph';
      case 'carddav':
        return 'CardDAV';
      default:
        return proto;
    }
  };

  return (
    <ModalDialog
      open={open}
      onClose={onClose}
      title="通讯录"
      subtitle={`共 ${contacts.length} 位联系人 · 写信时自动联想补全，发信后自动收集新地址`}
      widthClass="w-[min(780px,95vw)]"
    >
      <div className="p-5 space-y-4">
        {/* Top Toolbar */}
        <div className="flex items-center gap-2 flex-wrap">
          <div className="relative flex-1 min-w-[200px]">
            <Search
              size={14}
              className="absolute left-2.5 top-1/2 -translate-y-1/2 pointer-events-none"
              style={{ color: 'var(--text-muted)' }}
            />
            <input
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="搜索姓名、邮箱、分组或备注…"
              className="w-full pl-8 pr-7 py-2 text-xs rounded-lg border outline-none focus:ring-2 focus:ring-blue-500/30"
              style={{
                background: 'var(--bg-app)',
                borderColor: 'var(--border-subtle)',
                color: 'var(--text-primary)',
              }}
            />
            {query && (
              <button
                type="button"
                onClick={() => setQuery('')}
                className="absolute right-2 top-1/2 -translate-y-1/2 p-0.5 cursor-pointer"
                style={{ color: 'var(--text-muted)' }}
              >
                <X size={13} />
              </button>
            )}
          </div>

          {accounts.length > 0 && (
            <div className="inline-flex items-center rounded-lg border overflow-hidden" style={{ borderColor: 'var(--border-strong)' }}>
              {accounts.length > 1 && (
                <select
                  value={syncAccountId}
                  onChange={(e) => setSyncAccountId(e.target.value)}
                  className="text-xs px-2 py-2 border-r outline-none max-w-[140px]"
                  style={{
                    background: 'var(--bg-app)',
                    borderColor: 'var(--border-subtle)',
                    color: 'var(--text-primary)',
                  }}
                >
                  <option value="">全部账号</option>
                  {accounts.map((a) => (
                    <option key={a.id} value={a.id}>
                      {a.email}
                    </option>
                  ))}
                </select>
              )}
              <button
                type="button"
                disabled={syncingRemote}
                onClick={handleSyncRemote}
                className="inline-flex items-center gap-1.5 px-3 py-2 text-xs font-medium cursor-pointer hover:bg-black/5 dark:hover:bg-white/5 disabled:opacity-50"
                style={{ color: 'var(--accent)' }}
                title="从 Gmail / Outlook / CardDAV 同步远程通讯录"
              >
                {syncingRemote ? <Loader2 size={13} className="animate-spin" /> : <CloudDownload size={13} />}
                <span>{syncingRemote ? '同步中…' : '同步远程通讯录'}</span>
              </button>
            </div>
          )}

          <button
            type="button"
            disabled={importing}
            onClick={handleImportFromMail}
            className="inline-flex items-center gap-1.5 px-3 py-2 rounded-lg text-xs font-medium border cursor-pointer hover:bg-black/5 dark:hover:bg-white/5 disabled:opacity-50"
            style={{ borderColor: 'var(--border-strong)', color: 'var(--text-primary)' }}
          >
            {importing ? <Loader2 size={13} className="animate-spin" /> : <Download size={13} />}
            <span>从邮件提取</span>
          </button>

          <button
            type="button"
            onClick={openCreateForm}
            className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-lg text-xs font-semibold text-white cursor-pointer"
            style={{ background: 'var(--accent)' }}
          >
            <UserPlus size={13} />
            <span>新建联系人</span>
          </button>
        </div>

        {/* Group Filter Chips */}
        {groups.length > 0 && (
          <div className="flex items-center gap-1.5 flex-wrap text-xs">
            <button
              type="button"
              onClick={() => setActiveGroup('')}
              className="px-2.5 py-1 rounded-full cursor-pointer transition-colors"
              style={{
                background: activeGroup === '' ? 'var(--accent)' : 'var(--bg-app)',
                color: activeGroup === '' ? '#fff' : 'var(--text-secondary)',
              }}
            >
              全部 ({contacts.length})
            </button>
            {groups.map((g) => (
              <button
                key={g}
                type="button"
                onClick={() => setActiveGroup(activeGroup === g ? '' : g)}
                className="inline-flex items-center gap-1 px-2.5 py-1 rounded-full cursor-pointer transition-colors"
                style={{
                  background: activeGroup === g ? 'var(--accent)' : 'var(--bg-app)',
                  color: activeGroup === g ? '#fff' : 'var(--text-secondary)',
                }}
              >
                <Tag size={11} />
                <span>{g}</span>
              </button>
            ))}
          </div>
        )}

        {/* Inline Add / Edit Form */}
        {editorOpen && (
          <form
            onSubmit={handleSave}
            className="p-4 rounded-xl border space-y-3 text-xs"
            style={{ background: 'var(--bg-app)', borderColor: 'var(--accent)' }}
          >
            <div className="flex items-center justify-between">
              <span className="text-sm font-semibold">{editingId ? '编辑联系人' : '新建联系人'}</span>
              <button
                type="button"
                onClick={() => setEditorOpen(false)}
                className="p-1 rounded hover:bg-black/10 dark:hover:bg-white/10 cursor-pointer"
                style={{ color: 'var(--text-muted)' }}
              >
                <X size={14} />
              </button>
            </div>
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
              <div>
                <label className="block mb-1" style={{ color: 'var(--text-secondary)' }}>姓名 / 称呼</label>
                <input
                  value={formName}
                  onChange={(e) => setFormName(e.target.value)}
                  placeholder="例如：张三"
                  className="w-full px-2.5 py-2 rounded-lg border"
                  style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
                />
              </div>
              <div>
                <label className="block mb-1" style={{ color: 'var(--text-secondary)' }}>邮箱地址 *</label>
                <input
                  type="email"
                  required
                  value={formEmail}
                  onChange={(e) => setFormEmail(e.target.value)}
                  placeholder="alice@example.com"
                  className="w-full px-2.5 py-2 rounded-lg border"
                  style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
                />
              </div>
              <div>
                <label className="block mb-1" style={{ color: 'var(--text-secondary)' }}>分组（可选）</label>
                <input
                  value={formGroup}
                  onChange={(e) => setFormGroup(e.target.value)}
                  placeholder="例如：同事、客户、家人"
                  list="contact-groups-datalist"
                  className="w-full px-2.5 py-2 rounded-lg border"
                  style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
                />
                <datalist id="contact-groups-datalist">
                  {groups.map((g) => (
                    <option key={g} value={g} />
                  ))}
                </datalist>
              </div>
              <div>
                <label className="block mb-1" style={{ color: 'var(--text-secondary)' }}>备注（可选）</label>
                <input
                  value={formNotes}
                  onChange={(e) => setFormNotes(e.target.value)}
                  placeholder="公司、电话或备注说明"
                  className="w-full px-2.5 py-2 rounded-lg border"
                  style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
                />
              </div>
            </div>
            <div className="flex justify-end gap-2">
              <button
                type="button"
                onClick={() => setEditorOpen(false)}
                className="px-3 py-1.5 rounded-lg cursor-pointer hover:bg-black/5 dark:hover:bg-white/5"
                style={{ color: 'var(--text-secondary)' }}
              >
                取消
              </button>
              <button
                type="submit"
                disabled={saving}
                className="inline-flex items-center gap-1 px-4 py-1.5 rounded-lg font-semibold text-white cursor-pointer disabled:opacity-60"
                style={{ background: 'var(--accent)' }}
              >
                <Plus size={13} />
                <span>{saving ? '保存中…' : editingId ? '保存修改' : '确认添加'}</span>
              </button>
            </div>
          </form>
        )}

        {error && (
          <div className="text-xs px-3 py-2 rounded-lg bg-red-500/10 text-red-500 border border-red-500/25">
            {error}
          </div>
        )}

        {/* Per-account Remote Sync Report */}
        {syncResults && syncResults.length > 0 && (
          <div
            className="p-3 rounded-xl border space-y-2 text-xs"
            style={{ background: 'var(--bg-app)', borderColor: 'var(--border-subtle)' }}
          >
            <div className="flex items-center justify-between">
              <span className="font-semibold">远程通讯录同步结果</span>
              <button
                type="button"
                onClick={() => setSyncResults(null)}
                className="p-0.5 rounded hover:bg-black/10 dark:hover:bg-white/10 cursor-pointer"
                style={{ color: 'var(--text-muted)' }}
              >
                <X size={13} />
              </button>
            </div>
            <div className="space-y-1.5">
              {syncResults.map((r) => {
                const targetAcc = accounts.find((a) => a.id === r.accountId);
                return (
                  <div
                    key={r.accountId}
                    className="p-2 rounded-lg border flex items-start justify-between gap-2"
                    style={{
                      background: 'var(--bg-surface)',
                      borderColor: r.ok ? 'rgba(16,185,129,0.3)' : 'rgba(245,158,11,0.35)',
                    }}
                  >
                    <div className="flex items-start gap-2 min-w-0 flex-1">
                      {r.ok ? (
                        <CheckCircle2 size={14} className="text-emerald-500 shrink-0 mt-0.5" />
                      ) : (
                        <AlertCircle size={14} className="text-amber-500 shrink-0 mt-0.5" />
                      )}
                      <div className="min-w-0 flex-1">
                        <div className="flex items-center gap-1.5 flex-wrap">
                          <span className="font-semibold">{r.accountEmail}</span>
                          <span
                            className="text-[10px] px-1.5 py-0.5 rounded-full"
                            style={{ background: 'var(--border-subtle)', color: 'var(--text-secondary)' }}
                          >
                            {protocolLabel(r.protocol)}
                          </span>
                        </div>
                        <div className="text-[11px] mt-0.5 break-all leading-relaxed" style={{ color: r.ok ? 'var(--text-secondary)' : '#d97706' }}>
                          {r.message}
                        </div>
                      </div>
                    </div>
                    {!r.ok && targetAcc && (
                      <button
                        type="button"
                        onClick={() => {
                          onClose();
                          onManageAccount(targetAcc);
                        }}
                        className="px-2 py-1 rounded text-[11px] font-semibold bg-amber-500 text-white shrink-0 cursor-pointer hover:bg-amber-600"
                      >
                        {r.needsReauth ? '去重新授权' : '账号设置'}
                      </button>
                    )}
                  </div>
                );
              })}
            </div>
          </div>
        )}

        {/* Contact List */}
        {loading && contacts.length === 0 ? (
          <div className="py-12 text-center text-xs" style={{ color: 'var(--text-muted)' }}>
            <Loader2 size={16} className="animate-spin inline mr-1.5" />
            正在加载通讯录…
          </div>
        ) : filtered.length === 0 ? (
          <div
            className="py-12 px-4 text-center rounded-xl border border-dashed space-y-2"
            style={{ borderColor: 'var(--border-strong)', color: 'var(--text-muted)' }}
          >
            <BookUser size={28} className="mx-auto opacity-60" />
            <div className="text-xs">
              {contacts.length === 0
                ? '通讯录暂时为空。点击「新建联系人」或「从历史邮件提取」快速建立通讯录。'
                : '没有匹配的联系人。'}
            </div>
          </div>
        ) : (
          <div
            className="rounded-xl border divide-y max-h-[52vh] overflow-y-auto"
            style={{ borderColor: 'var(--border-subtle)', background: 'var(--bg-app)' }}
          >
            {filtered.map((c) => (
              <div
                key={c.id}
                className="px-3.5 py-2.5 flex items-center justify-between gap-3 hover:bg-black/5 dark:hover:bg-white/5"
                style={{ borderColor: 'var(--border-subtle)' }}
              >
                <div className="flex items-center gap-3 min-w-0 flex-1">
                  <div
                    className="w-8 h-8 rounded-full flex items-center justify-center text-white font-bold text-xs shrink-0"
                    style={{ background: c.source === 'manual' ? 'var(--accent)' : '#64748b' }}
                  >
                    {getInitials(c.name, c.email)}
                  </div>
                  <div className="min-w-0 flex-1">
                    <div className="flex items-center gap-1.5 flex-wrap">
                      <span className="text-xs font-semibold truncate">{c.name || c.email}</span>
                      {c.groupName && (
                        <span
                          className="text-[10px] px-1.5 py-0.5 rounded-full"
                          style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
                        >
                          {c.groupName}
                        </span>
                      )}
                      {c.source === 'remote' && (
                        <span
                          className="text-[10px] px-1.5 py-0.5 rounded-full"
                          style={{ background: 'rgba(11,110,243,0.12)', color: 'var(--accent)' }}
                        >
                          远程同步
                        </span>
                      )}
                      {c.source === 'collected' && (
                        <span
                          className="text-[10px] px-1.5 py-0.5 rounded-full"
                          style={{ background: 'var(--border-subtle)', color: 'var(--text-muted)' }}
                        >
                          自动收集
                        </span>
                      )}
                    </div>
                    <div className="text-[11px] truncate" style={{ color: 'var(--text-secondary)' }}>
                      {c.email}
                      {c.notes ? ` · ${c.notes}` : ''}
                    </div>
                  </div>
                </div>

                <div className="flex items-center gap-1 shrink-0">
                  <button
                    type="button"
                    onClick={() => {
                      onComposeTo(c);
                      onClose();
                    }}
                    title="给此联系人写信"
                    className="inline-flex items-center gap-1 px-2.5 py-1 rounded-md text-xs font-medium cursor-pointer hover:bg-blue-500/15"
                    style={{ color: 'var(--accent)' }}
                  >
                    <Mail size={12} />
                    <span>写信</span>
                  </button>
                  <button
                    type="button"
                    onClick={() => openEditForm(c)}
                    title="编辑联系人"
                    className="p-1.5 rounded-md hover:bg-black/10 dark:hover:bg-white/10 cursor-pointer"
                    style={{ color: 'var(--text-secondary)' }}
                  >
                    <Edit3 size={13} />
                  </button>
                  <button
                    type="button"
                    onClick={() => handleDelete(c)}
                    title="删除联系人"
                    className="p-1.5 rounded-md hover:bg-red-500/10 text-red-500 cursor-pointer"
                  >
                    <Trash2 size={13} />
                  </button>
                </div>
              </div>
            ))}
          </div>
        )}
      </div>
    </ModalDialog>
  );
};
