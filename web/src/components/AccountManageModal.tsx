import React, { useCallback, useEffect, useState } from 'react';
import {
  AlertCircle,
  BookUser,
  Check,
  CheckCircle2,
  Copy,
  Database,
  ExternalLink,
  Eye,
  EyeOff,
  HardDrive,
  Image as ImageIcon,
  KeyRound,
  Loader2,
  Paperclip,
  RefreshCw,
  Shield,
  SlidersHorizontal,
  Trash2,
  Wifi,
} from 'lucide-react';
import type { Account, AccountStatsResponse, Contact, SecurityMode } from '../types/mail';
import { api } from '../lib/api';
import { formatBytes, formatFullDate, providerLabel } from '../lib/format';
import { ModalDialog } from './ModalDialog';

interface AccountManageModalProps {
  account: Account | null;
  onClose: () => void;
  onUpdated: (msg: string) => void;
  onSyncAccount: (accountId: string) => void;
  onOpenOAuthSettings: () => void;
  onContactsChanged?: (contacts: Contact[]) => void;
}

const COLOR_PRESETS = ['#0A84FF', '#0078D4', '#EA4335', '#12B7F5', '#D92B2B', '#10B981', '#F59E0B', '#8B5CF6'];

export const AccountManageModal: React.FC<AccountManageModalProps> = ({
  account,
  onClose,
  onUpdated,
  onSyncAccount,
  onOpenOAuthSettings,
  onContactsChanged,
}) => {
  const [tab, setTab] = useState<'status' | 'settings' | 'auth'>('status');
  const [stats, setStats] = useState<AccountStatsResponse | null>(null);
  const [loadingStats, setLoadingStats] = useState(false);

  // Editable settings state
  const [displayName, setDisplayName] = useState('');
  const [color, setColor] = useState('#0A84FF');
  const [syncEnabled, setSyncEnabled] = useState(true);
  const [username, setUsername] = useState('');
  const [imapHost, setImapHost] = useState('');
  const [imapPort, setImapPort] = useState(993);
  const [imapSecurity, setImapSecurity] = useState<SecurityMode>('tls');
  const [smtpHost, setSmtpHost] = useState('');
  const [smtpPort, setSmtpPort] = useState(465);
  const [smtpSecurity, setSmtpSecurity] = useState<SecurityMode>('tls');
  const [carddavUrl, setCarddavUrl] = useState('');
  const [requiresImapId, setRequiresImapId] = useState(false);

  // Auth update state
  const [newPassword, setNewPassword] = useState('');
  const [showNewPassword, setShowNewPassword] = useState(false);
  const [revealedPassword, setRevealedPassword] = useState<string | null>(null);
  const [loadingPassword, setLoadingPassword] = useState(false);
  const [copiedPassword, setCopiedPassword] = useState(false);

  // Action states
  const [saving, setSaving] = useState(false);
  const [testing, setTesting] = useState(false);
  const [syncingContacts, setSyncingContacts] = useState(false);
  const [clearingImg, setClearingImg] = useState(false);
  const [oauthRedirecting, setOauthRedirecting] = useState(false);
  const [feedback, setFeedback] = useState<{ type: 'ok' | 'err'; text: string } | null>(null);

  const loadStats = useCallback(async (accId: string) => {
    setLoadingStats(true);
    try {
      const res = await api.getAccountStats(accId);
      setStats(res);
      const isNativeOAuthContacts =
        res.account.authMethod === 'oauth2' &&
        (res.account.provider === 'gmail' || res.account.provider === 'outlook');
      if (!isNativeOAuthContacts && !res.account.carddavUrl && res.defaultCarddavUrl) {
        setCarddavUrl(res.defaultCarddavUrl);
      }
    } catch (err: any) {
      setFeedback({ type: 'err', text: err.message || '加载账号状态与存储统计失败' });
    } finally {
      setLoadingStats(false);
    }
  }, []);

  useEffect(() => {
    if (!account) return;
    setTab('status');
    setFeedback(null);
    setNewPassword('');
    setShowNewPassword(false);
    setRevealedPassword(null);
    setCopiedPassword(false);
    setDisplayName(account.displayName);
    setColor(account.color || '#0A84FF');
    setSyncEnabled(account.syncEnabled);
    setUsername(account.username || account.email);
    setImapHost(account.imapHost);
    setImapPort(account.imapPort);
    setImapSecurity(account.imapSecurity);
    setSmtpHost(account.smtpHost);
    setSmtpPort(account.smtpPort);
    setSmtpSecurity(account.smtpSecurity);
    const isNativeOAuthContacts =
      account.authMethod === 'oauth2' &&
      (account.provider === 'gmail' || account.provider === 'outlook');
    setCarddavUrl(account.carddavUrl || (isNativeOAuthContacts ? '' : account.defaultCarddavUrl || ''));
    setRequiresImapId(account.requiresImapId);
    setStats(null);
    loadStats(account.id);
  }, [account, loadStats]);

  if (!account) return null;

  const liveAccount = stats?.account || account;
  const storage = stats?.storage;
  const summary = stats?.summary;

  const handleTestConnection = async (withNewPassword = false) => {
    setTesting(true);
    setFeedback(null);
    try {
      const payload: Record<string, any> = {
        imapHost,
        imapPort: Number(imapPort),
        imapSecurity,
        username,
        requiresImapId,
      };
      if (withNewPassword && newPassword) {
        payload.password = newPassword;
      }
      const res = await api.testExistingAccount(account.id, payload);
      setFeedback({ type: 'ok', text: res.message || 'IMAP 连接验证成功！' });
    } catch (err: any) {
      setFeedback({ type: 'err', text: err.message || '连接测试失败' });
    } finally {
      setTesting(false);
    }
  };

  const handleSaveSettings = async (e: React.FormEvent) => {
    e.preventDefault();
    setSaving(true);
    setFeedback(null);
    try {
      await api.updateAccount(account.id, {
        displayName: displayName.trim() || account.displayName,
        color,
        syncEnabled,
        username: username.trim() || account.email,
        imapHost: imapHost.trim(),
        imapPort: Number(imapPort),
        imapSecurity,
        smtpHost: smtpHost.trim(),
        smtpPort: Number(smtpPort),
        smtpSecurity,
        carddavUrl: carddavUrl.trim(),
        requiresImapId,
      });
      await loadStats(account.id);
      setFeedback({ type: 'ok', text: '账号配置已保存！' });
      onUpdated(`已更新账号 ${account.email} 的配置`);
    } catch (err: any) {
      setFeedback({ type: 'err', text: err.message || '保存配置失败' });
    } finally {
      setSaving(false);
    }
  };

  const copyStringToClipboard = async (text: string): Promise<boolean> => {
    try {
      if (navigator.clipboard?.writeText) {
        await navigator.clipboard.writeText(text);
        return true;
      }
    } catch {
      // fallback below
    }
    try {
      const ta = document.createElement('textarea');
      ta.value = text;
      ta.style.position = 'fixed';
      ta.style.opacity = '0';
      document.body.appendChild(ta);
      ta.select();
      const ok = document.execCommand('copy');
      document.body.removeChild(ta);
      return ok;
    } catch {
      return false;
    }
  };

  const handleToggleRevealPassword = async () => {
    if (revealedPassword !== null) {
      setRevealedPassword(null);
      return;
    }
    setLoadingPassword(true);
    setFeedback(null);
    try {
      const res = await api.getAccountPassword(account.id);
      setRevealedPassword(res.password);
    } catch (err: any) {
      setFeedback({ type: 'err', text: err.message || '读取已保存密码失败' });
    } finally {
      setLoadingPassword(false);
    }
  };

  const handleCopySavedPassword = async () => {
    setLoadingPassword(true);
    setFeedback(null);
    try {
      const pwd = revealedPassword !== null ? revealedPassword : (await api.getAccountPassword(account.id)).password;
      const ok = await copyStringToClipboard(pwd);
      if (ok) {
        setCopiedPassword(true);
        setFeedback({ type: 'ok', text: '已将邮箱密码 / 授权码复制到剪贴板' });
        window.setTimeout(() => setCopiedPassword(false), 2000);
      } else {
        setRevealedPassword(pwd);
        setFeedback({ type: 'err', text: '浏览器限制自动复制，已为您显示密码，请手动选中复制' });
      }
    } catch (err: any) {
      setFeedback({ type: 'err', text: err.message || '获取密码失败' });
    } finally {
      setLoadingPassword(false);
    }
  };

  const handleUpdatePassword = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!newPassword.trim()) {
      setFeedback({ type: 'err', text: '请输入新的密码或客户端授权码' });
      return;
    }
    setSaving(true);
    setFeedback(null);
    try {
      await api.updateAccount(account.id, {
        authMethod: 'password',
        password: newPassword,
      });
      setNewPassword('');
      setRevealedPassword(null);
      await loadStats(account.id);
      onSyncAccount(account.id);
      setFeedback({ type: 'ok', text: '密码 / 授权码已更新并触发同步验证！' });
      onUpdated(`已更新 ${account.email} 的登录授权码`);
    } catch (err: any) {
      setFeedback({ type: 'err', text: err.message || '更新授权码失败' });
    } finally {
      setSaving(false);
    }
  };

  const handleReauthorizeOAuth = async () => {
    setOauthRedirecting(true);
    setFeedback(null);
    // Open the new tab synchronously inside the click gesture so mobile/desktop popup blockers allow it
    const authWin = window.open('about:blank', '_blank');
    if (authWin) {
      try {
        authWin.document.write(
          '<!doctype html><meta charset="utf-8"><title>正在前往授权登录...</title><body style="font-family:sans-serif;display:flex;align-items:center;justify-content:center;height:100vh;color:#475569">正在跳转至 OAuth 2.0 授权页面，请稍候…</body>'
        );
      } catch {
        // ignore
      }
    }
    try {
      const res = await api.startOAuth(account.provider, account.id);
      if (authWin && !authWin.closed) {
        authWin.location.href = res.authUrl;
        setFeedback({
          type: 'ok',
          text: '已在新页面打开 OAuth 2.0 授权登录，请在新标签页完成授权，成功后将自动更新此账号。',
        });
        setOauthRedirecting(false);
      } else {
        window.location.href = res.authUrl;
      }
    } catch (err: any) {
      try {
        authWin?.close();
      } catch {
        // ignore
      }
      setFeedback({ type: 'err', text: err.message || '发起 OAuth 2.0 授权失败' });
      setOauthRedirecting(false);
    }
  };

  const handleSyncRemoteContacts = async () => {
    setSyncingContacts(true);
    setFeedback(null);
    try {
      const res = await api.syncRemoteContacts(account.id);
      onContactsChanged?.(res.contacts || []);
      const r = res.results?.[0];
      if (r && r.ok) {
        setFeedback({ type: 'ok', text: `远程通讯录${r.message}` });
      } else {
        setFeedback({ type: 'err', text: r?.message || '同步远程通讯录失败' });
      }
    } catch (err: any) {
      setFeedback({ type: 'err', text: err.message || '同步远程通讯录失败' });
    } finally {
      setSyncingContacts(false);
    }
  };

  const handleClearAccountImages = async () => {
    if (!window.confirm(`确定要清理 ${account.email} 已缓存到本地的远程图片吗？（不影响邮件正文、附件与域名白名单）`)) {
      return;
    }
    setClearingImg(true);
    setFeedback(null);
    try {
      const res = await api.clearRemoteImageCache(account.id);
      await loadStats(account.id);
      setFeedback({
        type: 'ok',
        text: `已清理 ${res.deletedCount} 张图片缓存，释放 ${formatBytes(res.freedBytes)} 空间。`,
      });
    } catch (err: any) {
      setFeedback({ type: 'err', text: err.message || '清理缓存失败' });
    } finally {
      setClearingImg(false);
    }
  };

  const totalBytes = storage?.totalBytes || 0;
  const pct = (part: number) => (totalBytes > 0 ? Math.max(part > 0 ? 2 : 0, Math.round((part / totalBytes) * 100)) : 0);

  return (
    <ModalDialog
      open={Boolean(account)}
      onClose={onClose}
      title={`${liveAccount.displayName}`}
      subtitle={`${liveAccount.email} · ${providerLabel(liveAccount.provider)}`}
      widthClass="w-[min(700px,95vw)]"
    >
      <div className="p-5 space-y-4">
        {/* Tabs */}
        <div className="flex gap-1.5 border-b pb-2.5 flex-wrap" style={{ borderColor: 'var(--border-subtle)' }}>
          <TabBtn
            active={tab === 'status'}
            icon={HardDrive}
            label="状态与存储容量"
            onClick={() => {
              setTab('status');
              setFeedback(null);
            }}
          />
          <TabBtn
            active={tab === 'settings'}
            icon={SlidersHorizontal}
            label="二次设置"
            onClick={() => {
              setTab('settings');
              setFeedback(null);
            }}
          />
          <TabBtn
            active={tab === 'auth'}
            icon={KeyRound}
            label="授权与认证"
            onClick={() => {
              setTab('auth');
              setFeedback(null);
            }}
          />
        </div>

        {/* TAB 1: Status & Storage */}
        {tab === 'status' && (
          <div className="space-y-4">
            {/* Account Health & Sync Status */}
            <div
              className="p-4 rounded-xl border space-y-3 text-xs"
              style={{ background: 'var(--bg-app)', borderColor: 'var(--border-subtle)' }}
            >
              <div className="flex items-center justify-between gap-2 flex-wrap">
                <div className="flex items-center gap-2">
                  <span className="w-3 h-3 rounded-full shrink-0" style={{ backgroundColor: liveAccount.color }} />
                  <span className="text-sm font-semibold">运行状态</span>
                  {stats?.syncing || account.syncing ? (
                    <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full bg-blue-500/15 text-blue-500 font-medium">
                      <Loader2 size={11} className="animate-spin" /> 同步中
                    </span>
                  ) : liveAccount.lastError ? (
                    <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full bg-red-500/15 text-red-500 font-medium">
                      <AlertCircle size={11} /> 同步异常
                    </span>
                  ) : (
                    <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full bg-emerald-500/15 text-emerald-500 font-medium">
                      <CheckCircle2 size={11} /> 正常
                    </span>
                  )}
                </div>
                <div className="flex items-center gap-1.5 flex-wrap">
                  <button
                    type="button"
                    disabled={syncingContacts}
                    onClick={handleSyncRemoteContacts}
                    className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border cursor-pointer hover:bg-black/5 dark:hover:bg-white/5 disabled:opacity-50"
                    style={{ borderColor: 'var(--border-strong)', color: 'var(--text-primary)' }}
                  >
                    {syncingContacts ? <Loader2 size={12} className="animate-spin" /> : <BookUser size={12} />}
                    <span>同步通讯录</span>
                  </button>
                  <button
                    type="button"
                    disabled={testing}
                    onClick={() => handleTestConnection(false)}
                    className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border cursor-pointer hover:bg-black/5 dark:hover:bg-white/5 disabled:opacity-50"
                    style={{ borderColor: 'var(--border-strong)', color: 'var(--text-primary)' }}
                  >
                    {testing ? <Loader2 size={12} className="animate-spin" /> : <Wifi size={12} />}
                    <span>测试连接</span>
                  </button>
                  <button
                    type="button"
                    onClick={() => {
                      onSyncAccount(account.id);
                      setTimeout(() => loadStats(account.id), 1200);
                    }}
                    className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg text-white font-medium cursor-pointer"
                    style={{ background: 'var(--accent)' }}
                  >
                    <RefreshCw size={12} />
                    <span>立即同步</span>
                  </button>
                </div>
              </div>

              <div className="grid grid-cols-1 sm:grid-cols-2 gap-2" style={{ color: 'var(--text-secondary)' }}>
                <div>
                  认证方式：
                  <strong style={{ color: 'var(--text-primary)' }}>
                    {liveAccount.authMethod === 'oauth2' ? 'OAuth 2.0 (XOAUTH2)' : '密码 / 授权码'}
                  </strong>
                </div>
                <div>
                  自动同步：
                  <strong style={{ color: liveAccount.syncEnabled ? '#10b981' : 'var(--text-muted)' }}>
                    {liveAccount.syncEnabled ? '已开启' : '已暂停'}
                  </strong>
                </div>
                <div>
                  最近同步：
                  <span style={{ color: 'var(--text-primary)' }}>
                    {liveAccount.lastSyncAt ? formatFullDate(liveAccount.lastSyncAt) : '尚未完成首次同步'}
                  </span>
                </div>
                {liveAccount.authMethod === 'oauth2' ? (
                  <div>
                    Access Token 到期：
                    <span style={{ color: 'var(--text-primary)' }}>
                      {liveAccount.tokenExpiry ? formatFullDate(liveAccount.tokenExpiry) : '自动刷新中'}
                    </span>
                  </div>
                ) : (
                  <div>
                    服务器：<code>{liveAccount.imapHost}:{liveAccount.imapPort}</code>
                  </div>
                )}
              </div>

              {liveAccount.lastError && (
                <div className="p-2.5 rounded-lg bg-red-500/10 border border-red-500/25 text-red-500 flex items-start justify-between gap-2">
                  <div className="break-all leading-relaxed">
                    <strong>最近错误：</strong>
                    {liveAccount.lastError}
                  </div>
                  <button
                    type="button"
                    onClick={() => setTab('auth')}
                    className="px-2 py-1 rounded bg-red-500 text-white text-[11px] font-semibold shrink-0 cursor-pointer hover:bg-red-600"
                  >
                    去重新授权
                  </button>
                </div>
              )}

              {summary && (
                <div className="grid grid-cols-3 gap-2 pt-1">
                  <StatTile label="本地邮件数" value={String(summary.totalMessages)} />
                  <StatTile label="未读邮件" value={String(summary.unreadMessages)} />
                  <StatTile
                    label="文件夹 / 历史同步"
                    value={`${summary.folderCount} 个 · ${summary.historySynced ? '已完成' : '同步中'}`}
                  />
                </div>
              )}
            </div>

            {/* Storage Capacity Breakdown */}
            <div
              className="p-4 rounded-xl border space-y-3 text-xs"
              style={{ background: 'var(--bg-app)', borderColor: 'var(--border-subtle)' }}
            >
              <div className="flex items-center justify-between gap-2">
                <div className="flex items-center gap-2 text-sm font-semibold">
                  <Database size={15} style={{ color: 'var(--accent)' }} />
                  <span>本地存储容量统计</span>
                </div>
                <div className="flex items-center gap-2">
                  {storage && (
                    <span className="text-sm font-bold" style={{ color: 'var(--accent)' }}>
                      共 {formatBytes(storage.totalBytes)}
                    </span>
                  )}
                  <button
                    type="button"
                    disabled={loadingStats}
                    onClick={() => loadStats(account.id)}
                    title="刷新存储统计"
                    className="p-1 rounded-md border cursor-pointer hover:bg-black/5 dark:hover:bg-white/5"
                    style={{ borderColor: 'var(--border-strong)', color: 'var(--text-secondary)' }}
                  >
                    <RefreshCw size={12} className={loadingStats ? 'animate-spin' : ''} />
                  </button>
                </div>
              </div>

              {loadingStats && !storage ? (
                <div className="py-6 text-center" style={{ color: 'var(--text-muted)' }}>
                  <Loader2 size={16} className="animate-spin inline mr-1.5" />
                  正在统计账号磁盘占用…
                </div>
              ) : storage ? (
                <>
                  <div className="text-[11px] truncate" style={{ color: 'var(--text-muted)' }}>
                    独立数据目录：<code>accounts/{storage.dbDir}/</code>
                  </div>

                  {/* Multi-segment capacity bar */}
                  <div
                    className="h-2.5 w-full rounded-full overflow-hidden flex"
                    style={{ background: 'var(--border-subtle)' }}
                  >
                    {storage.mailDbBytes > 0 && (
                      <div
                        style={{ width: `${pct(storage.mailDbBytes)}%`, background: '#0b6ef3' }}
                        title={`邮件分库: ${formatBytes(storage.mailDbBytes)}`}
                      />
                    )}
                    {storage.attachmentsBytes > 0 && (
                      <div
                        style={{ width: `${pct(storage.attachmentsBytes)}%`, background: '#8b5cf6' }}
                        title={`本地附件: ${formatBytes(storage.attachmentsBytes)}`}
                      />
                    )}
                    {storage.remoteImagesBytes > 0 && (
                      <div
                        style={{ width: `${pct(storage.remoteImagesBytes)}%`, background: '#f59e0b' }}
                        title={`远程图片缓存: ${formatBytes(storage.remoteImagesBytes)}`}
                      />
                    )}
                    {storage.metaDbBytes > 0 && (
                      <div
                        style={{ width: `${pct(storage.metaDbBytes)}%`, background: '#64748b' }}
                        title={`元数据 meta.db: ${formatBytes(storage.metaDbBytes)}`}
                      />
                    )}
                  </div>

                  {/* Category cards */}
                  <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                    <div
                      className="p-2.5 rounded-lg border flex items-center justify-between"
                      style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-subtle)' }}
                    >
                      <span className="flex items-center gap-2">
                        <span className="w-2.5 h-2.5 rounded-sm bg-[#0b6ef3]" />
                        <span>邮件分库 ({storage.shards.length} 个)</span>
                      </span>
                      <strong>{formatBytes(storage.mailDbBytes)}</strong>
                    </div>

                    <div
                      className="p-2.5 rounded-lg border flex items-center justify-between"
                      style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-subtle)' }}
                    >
                      <span className="flex items-center gap-2">
                        <Paperclip size={12} className="text-violet-500" />
                        <span>本地附件 ({storage.attachmentsCount} 个)</span>
                      </span>
                      <strong>{formatBytes(storage.attachmentsBytes)}</strong>
                    </div>

                    <div
                      className="p-2.5 rounded-lg border flex items-center justify-between gap-2"
                      style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-subtle)' }}
                    >
                      <span className="flex items-center gap-2 min-w-0">
                        <ImageIcon size={12} className="text-amber-500 shrink-0" />
                        <span className="truncate">远程图片 ({storage.remoteImagesCount} 张)</span>
                      </span>
                      <div className="flex items-center gap-2 shrink-0">
                        <strong>{formatBytes(storage.remoteImagesBytes)}</strong>
                        {storage.remoteImagesCount > 0 && (
                          <button
                            type="button"
                            disabled={clearingImg}
                            onClick={handleClearAccountImages}
                            title="清理此账号的远程图片缓存"
                            className="p-1 rounded hover:bg-red-500/10 text-red-500 cursor-pointer disabled:opacity-50"
                          >
                            {clearingImg ? <Loader2 size={12} className="animate-spin" /> : <Trash2 size={12} />}
                          </button>
                        )}
                      </div>
                    </div>

                    <div
                      className="p-2.5 rounded-lg border flex items-center justify-between"
                      style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-subtle)' }}
                    >
                      <span className="flex items-center gap-2">
                        <span className="w-2.5 h-2.5 rounded-sm bg-slate-500" />
                        <span>索引与元数据 (meta.db)</span>
                      </span>
                      <strong>{formatBytes(storage.metaDbBytes)}</strong>
                    </div>
                  </div>

                  {/* Per-shard details */}
                  {storage.shards.length > 0 && (
                    <div className="space-y-1.5 pt-1">
                      <div className="text-[11px] font-medium" style={{ color: 'var(--text-muted)' }}>
                        邮件分库明细（单库上限 {formatBytes(storage.maxShardBytes)}，超出自动切分新库）
                      </div>
                      <div
                        className="rounded-lg border divide-y"
                        style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-subtle)' }}
                      >
                        {storage.shards.map((sh) => {
                          const ratio =
                            storage.maxShardBytes > 0
                              ? Math.min(100, (sh.sizeBytes / storage.maxShardBytes) * 100)
                              : 0;
                          return (
                            <div
                              key={sh.shardIndex}
                              className="px-3 py-2 flex items-center justify-between gap-3"
                              style={{ borderColor: 'var(--border-subtle)' }}
                            >
                              <div className="flex items-center gap-2 min-w-0">
                                <code className="font-mono font-semibold">{sh.fileName}</code>
                                <span
                                  className="text-[10px] px-1.5 py-0.5 rounded-full"
                                  style={{
                                    background: sh.isActive ? 'rgba(16,185,129,0.12)' : 'var(--border-subtle)',
                                    color: sh.isActive ? '#10b981' : 'var(--text-muted)',
                                  }}
                                >
                                  {sh.isActive ? '写入中' : '已封存'}
                                </span>
                                <span style={{ color: 'var(--text-muted)' }}>{sh.messageCount} 封</span>
                              </div>
                              <div className="flex items-center gap-2 shrink-0">
                                <div className="w-20 h-1.5 rounded-full overflow-hidden" style={{ background: 'var(--border-subtle)' }}>
                                  <div className="h-full bg-blue-500" style={{ width: `${Math.max(ratio, sh.sizeBytes > 0 ? 2 : 0)}%` }} />
                                </div>
                                <span className="font-mono w-16 text-right">{formatBytes(sh.sizeBytes)}</span>
                              </div>
                            </div>
                          );
                        })}
                      </div>
                    </div>
                  )}
                </>
              ) : null}
            </div>
          </div>
        )}

        {/* TAB 2: Secondary Settings */}
        {tab === 'settings' && (
          <form onSubmit={handleSaveSettings} className="space-y-4 text-xs">
            <div
              className="p-4 rounded-xl border space-y-3"
              style={{ background: 'var(--bg-app)', borderColor: 'var(--border-subtle)' }}
            >
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                <div>
                  <label className="block mb-1 font-medium" style={{ color: 'var(--text-secondary)' }}>
                    显示名称
                  </label>
                  <input
                    value={displayName}
                    onChange={(e) => setDisplayName(e.target.value)}
                    className="w-full px-2.5 py-2 rounded-lg border"
                    style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
                  />
                </div>
                <div>
                  <label className="block mb-1 font-medium" style={{ color: 'var(--text-secondary)' }}>
                    登录用户名
                  </label>
                  <input
                    value={username}
                    onChange={(e) => setUsername(e.target.value)}
                    className="w-full px-2.5 py-2 rounded-lg border"
                    style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
                  />
                </div>
              </div>

              <div>
                <label className="block mb-1.5 font-medium" style={{ color: 'var(--text-secondary)' }}>
                  账号标识颜色
                </label>
                <div className="flex items-center gap-2 flex-wrap">
                  {COLOR_PRESETS.map((c) => (
                    <button
                      key={c}
                      type="button"
                      onClick={() => setColor(c)}
                      className={`w-6 h-6 rounded-full cursor-pointer transition-transform ${
                        color.toLowerCase() === c.toLowerCase() ? 'ring-2 ring-offset-2 ring-blue-500 scale-110' : ''
                      }`}
                      style={{ backgroundColor: c }}
                    />
                  ))}
                  <input
                    type="color"
                    value={color}
                    onChange={(e) => setColor(e.target.value)}
                    className="w-7 h-7 rounded border cursor-pointer"
                    style={{ borderColor: 'var(--border-strong)' }}
                  />
                </div>
              </div>

              <div className="flex items-center gap-6 pt-1 flex-wrap">
                <label className="inline-flex items-center gap-2 cursor-pointer">
                  <input
                    type="checkbox"
                    checked={syncEnabled}
                    onChange={(e) => setSyncEnabled(e.target.checked)}
                    className="rounded"
                  />
                  <span>启用后台定时自动同步</span>
                </label>
                <label className="inline-flex items-center gap-2 cursor-pointer">
                  <input
                    type="checkbox"
                    checked={requiresImapId}
                    onChange={(e) => setRequiresImapId(e.target.checked)}
                    className="rounded"
                  />
                  <span>发送 RFC 2971 IMAP ID（网易 163/126 必填）</span>
                </label>
              </div>
            </div>

            <div
              className="p-4 rounded-xl border space-y-3"
              style={{ background: 'var(--bg-app)', borderColor: 'var(--border-subtle)' }}
            >
              <div className="text-sm font-semibold">IMAP / SMTP 服务器配置</div>
              <div className="grid grid-cols-12 gap-2.5">
                <div className="col-span-6">
                  <label className="block mb-1" style={{ color: 'var(--text-secondary)' }}>IMAP 服务器</label>
                  <input
                    value={imapHost}
                    onChange={(e) => setImapHost(e.target.value)}
                    className="w-full px-2.5 py-2 rounded-lg border"
                    style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
                  />
                </div>
                <div className="col-span-3">
                  <label className="block mb-1" style={{ color: 'var(--text-secondary)' }}>端口</label>
                  <input
                    type="number"
                    value={imapPort}
                    onChange={(e) => setImapPort(Number(e.target.value))}
                    className="w-full px-2.5 py-2 rounded-lg border"
                    style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
                  />
                </div>
                <div className="col-span-3">
                  <label className="block mb-1" style={{ color: 'var(--text-secondary)' }}>加密</label>
                  <select
                    value={imapSecurity}
                    onChange={(e) => setImapSecurity(e.target.value as SecurityMode)}
                    className="w-full px-2 py-2 rounded-lg border"
                    style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
                  >
                    <option value="tls">SSL/TLS</option>
                    <option value="starttls">STARTTLS</option>
                  </select>
                </div>

                <div className="col-span-6">
                  <label className="block mb-1" style={{ color: 'var(--text-secondary)' }}>SMTP 服务器</label>
                  <input
                    value={smtpHost}
                    onChange={(e) => setSmtpHost(e.target.value)}
                    className="w-full px-2.5 py-2 rounded-lg border"
                    style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
                  />
                </div>
                <div className="col-span-3">
                  <label className="block mb-1" style={{ color: 'var(--text-secondary)' }}>端口</label>
                  <input
                    type="number"
                    value={smtpPort}
                    onChange={(e) => setSmtpPort(Number(e.target.value))}
                    className="w-full px-2.5 py-2 rounded-lg border"
                    style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
                  />
                </div>
                <div className="col-span-3">
                  <label className="block mb-1" style={{ color: 'var(--text-secondary)' }}>加密</label>
                  <select
                    value={smtpSecurity}
                    onChange={(e) => setSmtpSecurity(e.target.value as SecurityMode)}
                    className="w-full px-2 py-2 rounded-lg border"
                    style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
                  >
                    <option value="tls">SSL/TLS</option>
                    <option value="starttls">STARTTLS</option>
                  </select>
                </div>

                <div className="col-span-12 pt-1">
                  <label className="block mb-1" style={{ color: 'var(--text-secondary)' }}>
                    CardDAV 远程通讯录地址
                    {liveAccount.authMethod === 'oauth2' && (liveAccount.provider === 'gmail' || liveAccount.provider === 'outlook')
                      ? '（OAuth 账号已自动使用官方 API，留空即可）'
                      : stats?.defaultCarddavUrl && !liveAccount.carddavUrl
                        ? '（已自动填入该服务商默认地址，可按需修改）'
                        : '（知名邮箱/企业邮已自动匹配默认值，支持自定义修改）'}
                  </label>
                  <input
                    value={carddavUrl}
                    onChange={(e) => setCarddavUrl(e.target.value)}
                    placeholder={
                      stats?.defaultCarddavUrl ||
                      '例如：https://contacts.qiye.163.com/、https://dav.exmail.qq.com/carddav/ 或 https://dav.qq.com/'
                    }
                    className="w-full px-2.5 py-2 rounded-lg border"
                    style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
                  />
                </div>
              </div>
            </div>

            <div className="flex items-center justify-between gap-2">
              <button
                type="button"
                disabled={testing}
                onClick={() => handleTestConnection(false)}
                className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-lg border font-medium cursor-pointer hover:bg-black/5 dark:hover:bg-white/5 disabled:opacity-50"
                style={{ borderColor: 'var(--border-strong)', color: 'var(--text-primary)' }}
              >
                {testing ? <Loader2 size={13} className="animate-spin" /> : <Wifi size={13} />}
                <span>测试当前服务器连接</span>
              </button>
              <button
                type="submit"
                disabled={saving}
                className="px-5 py-2 rounded-lg font-semibold text-white cursor-pointer disabled:opacity-60"
                style={{ background: 'var(--accent)' }}
              >
                {saving ? '保存中…' : '保存账号设置'}
              </button>
            </div>
          </form>
        )}

        {/* TAB 3: Re-Authorization & Credentials */}
        {tab === 'auth' && (
          <div className="space-y-4 text-xs">
            {(stats?.oauthSupported ?? (account.provider === 'gmail' || account.provider === 'outlook')) && (
              <div
                className="p-4 rounded-xl border space-y-3"
                style={{ background: 'var(--bg-app)', borderColor: 'var(--border-subtle)' }}
              >
                <div className="flex items-center justify-between gap-2">
                  <div className="flex items-center gap-2 text-sm font-semibold">
                    <Shield size={15} style={{ color: 'var(--accent)' }} />
                    <span>OAuth 2.0 授权（{providerLabel(account.provider)}）</span>
                  </div>
                  <span
                    className="px-2 py-0.5 rounded-full text-[11px] font-medium"
                    style={{
                      background:
                        liveAccount.authMethod === 'oauth2' ? 'rgba(16,185,129,0.12)' : 'var(--border-subtle)',
                      color: liveAccount.authMethod === 'oauth2' ? '#10b981' : 'var(--text-muted)',
                    }}
                  >
                    {liveAccount.authMethod === 'oauth2' ? '当前使用 OAuth 2.0' : '当前使用密码模式'}
                  </span>
                </div>

                <p style={{ color: 'var(--text-secondary)' }} className="leading-relaxed">
                  如果遇到 Token 过期、密码修改或权限不足，可直接点击下方按钮重新授权；授权成功后将原地更新此账号的
                  Token，不会丢失本地邮件数据。
                </p>

                {liveAccount.authMethod === 'oauth2' && (
                  <div className="flex items-center gap-4 flex-wrap" style={{ color: 'var(--text-secondary)' }}>
                    <span>
                      Refresh Token：
                      <strong style={{ color: stats?.hasRefreshToken ? '#10b981' : '#ef4444' }}>
                        {stats?.hasRefreshToken ? '已保存' : '缺失（需重新授权）'}
                      </strong>
                    </span>
                    {liveAccount.tokenExpiry && (
                      <span>Access Token 到期：{formatFullDate(liveAccount.tokenExpiry)}</span>
                    )}
                  </div>
                )}

                {stats && !stats.oauthConfigured ? (
                  <div className="flex items-center justify-between gap-2 p-2.5 rounded-lg bg-amber-500/10 border border-amber-500/30">
                    <span className="text-amber-600 dark:text-amber-400">
                      尚未在系统设置中配置 {providerLabel(account.provider)} 的 OAuth Client ID / Secret。
                    </span>
                    <button
                      type="button"
                      onClick={() => {
                        onClose();
                        onOpenOAuthSettings();
                      }}
                      className="px-2.5 py-1 rounded-md bg-amber-500 text-white font-semibold shrink-0 cursor-pointer"
                    >
                      去配置 OAuth
                    </button>
                  </div>
                ) : (
                  <button
                    type="button"
                    disabled={oauthRedirecting}
                    onClick={handleReauthorizeOAuth}
                    className="inline-flex items-center gap-1.5 px-4 py-2 rounded-lg text-white font-semibold cursor-pointer disabled:opacity-60"
                    style={{ background: 'var(--accent)' }}
                  >
                    {oauthRedirecting ? <Loader2 size={14} className="animate-spin" /> : <ExternalLink size={14} />}
                    <span>
                      {liveAccount.authMethod === 'oauth2' ? '重新进行 OAuth 2.0 授权' : '切换为 OAuth 2.0 一键授权'}
                    </span>
                  </button>
                )}
              </div>
            )}

            {account.provider !== 'outlook' && (
              <form
                onSubmit={handleUpdatePassword}
                className="p-4 rounded-xl border space-y-3"
                style={{ background: 'var(--bg-app)', borderColor: 'var(--border-subtle)' }}
              >
                <div className="flex items-center gap-2 text-sm font-semibold">
                  <KeyRound size={15} style={{ color: 'var(--accent)' }} />
                  <span>
                    {account.provider === 'gmail' ? 'Google 应用专用密码' : '邮箱密码 / 客户端授权码'}
                  </span>
                </div>

                {stats?.hasPassword && (
                  <div
                    className="p-2.5 rounded-lg border space-y-2"
                    style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-subtle)' }}
                  >
                    <div className="flex items-center justify-between gap-2 flex-wrap">
                      <span className="text-[11px] font-medium" style={{ color: 'var(--text-muted)' }}>
                        当前已保存的密码 / 授权码
                      </span>
                      <div className="flex items-center gap-1.5">
                        <button
                          type="button"
                          disabled={loadingPassword}
                          onClick={handleToggleRevealPassword}
                          className="inline-flex items-center gap-1 px-2 py-1 rounded-md border text-[11px] font-medium cursor-pointer hover:bg-black/5 dark:hover:bg-white/5 disabled:opacity-50"
                          style={{ borderColor: 'var(--border-strong)', color: 'var(--text-secondary)' }}
                        >
                          {loadingPassword ? (
                            <Loader2 size={12} className="animate-spin" />
                          ) : revealedPassword !== null ? (
                            <EyeOff size={12} />
                          ) : (
                            <Eye size={12} />
                          )}
                          <span>{revealedPassword !== null ? '隐藏' : '查看'}</span>
                        </button>
                        <button
                          type="button"
                          disabled={loadingPassword}
                          onClick={handleCopySavedPassword}
                          className="inline-flex items-center gap-1 px-2.5 py-1 rounded-md text-[11px] font-semibold cursor-pointer transition-colors disabled:opacity-50"
                          style={{
                            background: copiedPassword ? 'rgba(16, 185, 129, 0.14)' : 'var(--accent-soft)',
                            color: copiedPassword ? '#10b981' : 'var(--accent)',
                          }}
                        >
                          {copiedPassword ? <Check size={12} /> : <Copy size={12} />}
                          <span>{copiedPassword ? '已复制' : '复制密码'}</span>
                        </button>
                      </div>
                    </div>
                    <div
                      className="px-2.5 py-1.5 rounded-md font-mono text-xs break-all select-all"
                      style={{ background: 'var(--bg-app)', color: 'var(--text-primary)' }}
                    >
                      {revealedPassword !== null ? revealedPassword : '••••••••••••••••'}
                    </div>
                  </div>
                )}

                <p style={{ color: 'var(--text-secondary)' }}>
                  如果邮箱修改了密码或重新生成了 16 位 IMAP/SMTP 授权码，可在此处直接更新（使用 AES-256-GCM 加密存储）。
                </p>
                <div className="relative">
                  <input
                    type={showNewPassword ? 'text' : 'password'}
                    value={newPassword}
                    onChange={(e) => setNewPassword(e.target.value)}
                    placeholder="输入新的密码或 16 位客户端授权码"
                    className="w-full pl-3 pr-9 py-2 rounded-lg border"
                    style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
                  />
                  <button
                    type="button"
                    onClick={() => setShowNewPassword((v) => !v)}
                    title={showNewPassword ? '隐藏输入' : '显示输入'}
                    aria-label={showNewPassword ? '隐藏输入' : '显示输入'}
                    className="absolute right-2.5 top-1/2 -translate-y-1/2 p-1 rounded cursor-pointer hover:bg-black/5 dark:hover:bg-white/5"
                    style={{ color: 'var(--text-muted)' }}
                  >
                    {showNewPassword ? <EyeOff size={14} /> : <Eye size={14} />}
                  </button>
                </div>
                <div className="flex items-center justify-between gap-2">
                  <button
                    type="button"
                    disabled={testing || !newPassword.trim()}
                    onClick={() => handleTestConnection(true)}
                    className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-lg border font-medium cursor-pointer hover:bg-black/5 dark:hover:bg-white/5 disabled:opacity-50"
                    style={{ borderColor: 'var(--border-strong)', color: 'var(--text-primary)' }}
                  >
                    {testing ? <Loader2 size={13} className="animate-spin" /> : <Wifi size={13} />}
                    <span>测试新授权码</span>
                  </button>
                  <button
                    type="submit"
                    disabled={saving || !newPassword.trim()}
                    className="px-4 py-2 rounded-lg font-semibold text-white cursor-pointer disabled:opacity-50"
                    style={{ background: 'var(--accent)' }}
                  >
                    {saving ? '更新中…' : '保存并重新同步'}
                  </button>
                </div>
              </form>
            )}
          </div>
        )}

        {feedback && (
          <div
            className={`text-xs px-3.5 py-2.5 rounded-lg border ${
              feedback.type === 'ok'
                ? 'bg-emerald-500/10 text-emerald-600 dark:text-emerald-400 border-emerald-500/25'
                : 'bg-red-500/10 text-red-500 border-red-500/25'
            }`}
          >
            {feedback.text}
          </div>
        )}
      </div>
    </ModalDialog>
  );
};

const StatTile: React.FC<{ label: string; value: string }> = ({ label, value }) => (
  <div
    className="p-2.5 rounded-lg border"
    style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-subtle)' }}
  >
    <div className="text-[11px]" style={{ color: 'var(--text-muted)' }}>
      {label}
    </div>
    <div className="text-sm font-bold mt-0.5 truncate">{value}</div>
  </div>
);

const TabBtn: React.FC<{
  active: boolean;
  icon: React.ComponentType<{ size?: number }>;
  label: string;
  onClick: () => void;
}> = ({ active, icon: Icon, label, onClick }) => (
  <button
    type="button"
    onClick={onClick}
    className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg text-xs font-semibold transition-colors cursor-pointer"
    style={{
      background: active ? 'var(--accent-soft)' : 'transparent',
      color: active ? 'var(--accent)' : 'var(--text-secondary)',
    }}
  >
    <Icon size={14} />
    <span>{label}</span>
  </button>
);
