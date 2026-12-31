import React, { useEffect, useState } from 'react';
import {
  AlertCircle,
  ArrowUpCircle,
  BarChart3,
  BookUser,
  Check,
  CheckCircle2,
  Copy,
  Database,
  Globe,
  HardDrive,
  Image as ImageIcon,
  KeyRound,
  Loader2,
  Lock,
  Mail,
  Paperclip,
  Plus,
  RefreshCw,
  Shield,
  Trash2,
  Wifi,
  XCircle,
} from 'lucide-react';
import type { RemoteImageCacheStats, RemoteImageRule, RemoteImageRuleKind, SettingsData, SystemStats } from '../types/mail';
import { api } from '../lib/api';
import { formatBytes, formatFullDate, providerLabel } from '../lib/format';
import { ModalDialog } from './ModalDialog';

export type SettingsTab = 'overview' | 'oauth' | 'remoteImages' | 'sync' | 'security' | 'update';

interface SettingsModalProps {
  open: boolean;
  initialTab?: SettingsTab;
  onClose: () => void;
  onSaved: (msg: string) => void;
  onWhitelistChanged?: (rules: RemoteImageRule[]) => void;
}

export const SettingsModal: React.FC<SettingsModalProps> = ({
  open,
  initialTab = 'overview',
  onClose,
  onSaved,
  onWhitelistChanged,
}) => {
  const [tab, setTab] = useState<SettingsTab>(initialTab);
  const [settings, setSettings] = useState<SettingsData | null>(null);
  const [sysStats, setSysStats] = useState<SystemStats | null>(null);
  const [loadingStats, setLoadingStats] = useState(false);

  // Remote image whitelist & cache
  const [whitelistRules, setWhitelistRules] = useState<RemoteImageRule[]>([]);
  const [cacheStats, setCacheStats] = useState<RemoteImageCacheStats>({ count: 0, totalBytes: 0 });
  const [newWhitelistDomain, setNewWhitelistDomain] = useState('');
  const [newWhitelistKind, setNewWhitelistKind] = useState<RemoteImageRuleKind>('domain');
  const [clearingCache, setClearingCache] = useState(false);

  // OAuth fields
  const [outlookClientId, setOutlookClientId] = useState('');
  const [outlookClientSecret, setOutlookClientSecret] = useState('');
  const [outlookTenantId, setOutlookTenantId] = useState('common');
  const [gmailClientId, setGmailClientId] = useState('');
  const [gmailClientSecret, setGmailClientSecret] = useState('');

  // Sync
  const [syncInterval, setSyncInterval] = useState(180);

  // Password & Account
  const [newUsername, setNewUsername] = useState('');
  const [curPass, setCurPass] = useState('');
  const [newPass, setNewPass] = useState('');
  const [confirmPass, setConfirmPass] = useState('');

  const [saving, setSaving] = useState(false);
  const [copiedKey, setCopiedKey] = useState('');
  const [message, setMessage] = useState<{ type: 'ok' | 'err'; text: string } | null>(null);
  const [testingProv, setTestingProv] = useState<string | null>(null);
  const [testResults, setTestResults] = useState<
    Record<
      string,
      {
        allOk: boolean;
        proxyDetected?: string;
        dnsServers?: string[];
        checks: Array<{
          name: string;
          target: string;
          ok: boolean;
          latencyMs: number;
          resolvedIps?: string[];
          remoteAddr?: string;
          isFakeIp?: boolean;
          detail?: string;
        }>;
      }
    >
  >({});

  // Self-Update state
  const [verInfo, setVerInfo] = useState<Awaited<ReturnType<typeof api.getVersion>> | null>(null);
  const [updateCheck, setUpdateCheck] = useState<Awaited<ReturnType<typeof api.checkUpdate>> | null>(null);
  const [checkingUpdate, setCheckingUpdate] = useState(false);
  const [applyingUpdate, setApplyingUpdate] = useState(false);

  const handleCheckUpdate = async () => {
    setCheckingUpdate(true);
    setMessage(null);
    try {
      const res = await api.checkUpdate();
      setUpdateCheck(res);
      setVerInfo(res.current);
    } catch (err: any) {
      setMessage({ type: 'err', text: err.message || '检查更新失败' });
    } finally {
      setCheckingUpdate(false);
    }
  };

  const handleApplyUpdate = async () => {
    setApplyingUpdate(true);
    setMessage({ type: 'ok', text: '正在下载新版二进制并做 SHA-256 校验，请稍候…' });
    try {
      const res = await api.applyUpdate();
      setMessage({ type: 'ok', text: `${res.message}（目标版本 ${res.version}），等待服务重新上线后将自动刷新页面…` });
      // Poll /api/health until the restarted process comes back online
      const started = Date.now();
      const poll = async () => {
        await new Promise((r) => setTimeout(r, 1500));
        while (Date.now() - started < 45000) {
          try {
            const h = await fetch('/api/health', { cache: 'no-store' });
            if (h.ok) {
              window.location.replace(`/?_u=${Date.now()}`);
              return;
            }
          } catch {
            // restarting...
          }
          await new Promise((r) => setTimeout(r, 1200));
        }
        setMessage({ type: 'err', text: '重启等待超时，请手动刷新页面查看状态。' });
        setApplyingUpdate(false);
      };
      poll();
    } catch (err: any) {
      setMessage({ type: 'err', text: err.message || '更新失败' });
      setApplyingUpdate(false);
    }
  };

  const handleTestOAuth = async (prov: 'outlook' | 'gmail') => {
    setTestingProv(prov);
    setMessage(null);
    try {
      const res = await api.testOAuth(prov, prov === 'outlook' ? { tenantId: outlookTenantId } : undefined);
      setTestResults((prev) => ({ ...prev, [prov]: res }));
    } catch (err: any) {
      setMessage({ type: 'err', text: err.message || '连通性测试失败' });
    } finally {
      setTestingProv(null);
    }
  };

  const loadSystemStats = async () => {
    setLoadingStats(true);
    try {
      const data = await api.getSystemStats();
      setSysStats(data);
    } catch {
      // ignore
    } finally {
      setLoadingStats(false);
    }
  };

  useEffect(() => {
    if (!open) return;
    setTab(initialTab);
    setMessage(null);
    loadSystemStats();
    api.getSettings().then((data) => {
      setSettings(data);
      setNewUsername(data.username || 'admin');
      setOutlookClientId(data.oauth.outlook.clientId || '');
      setOutlookClientSecret('');
      setOutlookTenantId(data.oauth.outlook.tenantId || 'common');
      setGmailClientId(data.oauth.gmail.clientId || '');
      setGmailClientSecret('');
      setSyncInterval(data.syncIntervalSeconds || 180);
    });
    api
      .getRemoteImageWhitelist()
      .then((res) => {
        setWhitelistRules(res.rules || []);
        setCacheStats(res.cache || { count: 0, totalBytes: 0 });
      })
      .catch(() => {});
    api.getVersion().then(setVerInfo).catch(() => {});
  }, [open, initialTab]);

  const handleAddWhitelist = async (e: React.FormEvent) => {
    e.preventDefault();
    const trimmed = newWhitelistDomain.trim();
    if (!trimmed) return;
    setSaving(true);
    setMessage(null);
    try {
      const res = await api.addRemoteImageWhitelist([trimmed], newWhitelistKind);
      setWhitelistRules(res.rules || []);
      setCacheStats(res.cache || cacheStats);
      setNewWhitelistDomain('');
      onWhitelistChanged?.(res.rules || []);
      setMessage({ type: 'ok', text: `已将 ${trimmed} 加入白名单，后续来自该域名的远程图片将自动下载缓存至本地。` });
    } catch (err: any) {
      setMessage({ type: 'err', text: err.message || '添加白名单失败' });
    } finally {
      setSaving(false);
    }
  };

  const handleRemoveWhitelist = async (rule: RemoteImageRule) => {
    setMessage(null);
    try {
      const res = await api.removeRemoteImageWhitelist(rule.domain, rule.kind);
      setWhitelistRules(res.rules || []);
      setCacheStats(res.cache || cacheStats);
      onWhitelistChanged?.(res.rules || []);
      setMessage({ type: 'ok', text: `已从白名单移除 ${rule.domain}` });
    } catch (err: any) {
      setMessage({ type: 'err', text: err.message || '移除失败' });
    }
  };

  const handleClearRemoteCache = async () => {
    if (!window.confirm('确定要清理所有已下载到本地的远程图片缓存吗？（白名单域名规则不会受影响）')) return;
    setClearingCache(true);
    setMessage(null);
    try {
      const res = await api.clearRemoteImageCache();
      setCacheStats(res.cache || { count: 0, totalBytes: 0 });
      setMessage({
        type: 'ok',
        text: `已清理 ${res.deletedCount} 张本地缓存图片，释放 ${formatBytes(res.freedBytes)} 空间。`,
      });
    } catch (err: any) {
      setMessage({ type: 'err', text: err.message || '清理失败' });
    } finally {
      setClearingCache(false);
    }
  };

  const copyText = async (key: string, value: string) => {
    try {
      await navigator.clipboard.writeText(value);
      setCopiedKey(key);
      setTimeout(() => setCopiedKey(''), 1800);
    } catch {
      // ignore
    }
  };

  const handleSaveOAuth = async (e: React.FormEvent) => {
    e.preventDefault();
    setSaving(true);
    setMessage(null);
    try {
      const updated = await api.updateSettings({
        outlook: {
          clientId: outlookClientId,
          clientSecret: outlookClientSecret,
          tenantId: outlookTenantId || 'common',
        },
        gmail: {
          clientId: gmailClientId,
          clientSecret: gmailClientSecret,
        },
      });
      setSettings(updated);
      setOutlookClientSecret('');
      setGmailClientSecret('');
      setMessage({ type: 'ok', text: 'OAuth 2.0 凭证已加密保存！现在可以在「添加账号」中使用一键授权。' });
      onSaved('OAuth 2.0 设置已保存');
    } catch (err: any) {
      setMessage({ type: 'err', text: err.message || '保存失败' });
    } finally {
      setSaving(false);
    }
  };

  const handleSaveSync = async (e: React.FormEvent) => {
    e.preventDefault();
    setSaving(true);
    setMessage(null);
    try {
      const updated = await api.updateSettings({ syncIntervalSeconds: Number(syncInterval) });
      setSettings(updated);
      setMessage({ type: 'ok', text: '后台自动同步间隔已更新。' });
      onSaved('同步设置已更新');
    } catch (err: any) {
      setMessage({ type: 'err', text: err.message || '保存失败' });
    } finally {
      setSaving(false);
    }
  };

  const handleChangePassword = async (e: React.FormEvent) => {
    e.preventDefault();
    setMessage(null);
    if (newPass.length < 6) {
      setMessage({ type: 'err', text: '新密码长度至少 6 位' });
      return;
    }
    if (newPass !== confirmPass) {
      setMessage({ type: 'err', text: '两次输入的新密码不一致' });
      return;
    }
    setSaving(true);
    try {
      await api.changePassword(curPass, newPass, newUsername.trim() || undefined);
      setCurPass('');
      setNewPass('');
      setConfirmPass('');
      setMessage({ type: 'ok', text: '登录账号与密码修改成功！（若后续更改了 docker-compose.yml 中的 AUTH_USERNAME/AUTH_PASSWORD，重启时将以 Compose 配置为准）' });
    } catch (err: any) {
      setMessage({ type: 'err', text: err.message || '修改失败' });
    } finally {
      setSaving(false);
    }
  };

  return (
    <ModalDialog
      open={open}
      onClose={onClose}
      title="系统设置"
      subtitle="全局存储与数据统计、OAuth 2.0 凭证、远程图片白名单、同步周期与系统更新"
      widthClass="w-[min(760px,95vw)]"
    >
      <div className="p-5 space-y-4">
        {/* Tabs */}
        <div className="flex gap-1.5 border-b pb-2.5 flex-wrap" style={{ borderColor: 'var(--border-subtle)' }}>
          <TabBtn active={tab === 'overview'} icon={BarChart3} label="总览统计" onClick={() => { setTab('overview'); setMessage(null); loadSystemStats(); }} />
          <TabBtn active={tab === 'oauth'} icon={Shield} label="OAuth 2.0 配置" onClick={() => { setTab('oauth'); setMessage(null); }} />
          <TabBtn active={tab === 'remoteImages'} icon={ImageIcon} label="远程图片" onClick={() => { setTab('remoteImages'); setMessage(null); }} />
          <TabBtn active={tab === 'sync'} icon={RefreshCw} label="同步周期" onClick={() => { setTab('sync'); setMessage(null); }} />
          <TabBtn active={tab === 'security'} icon={Lock} label="账号与密码" onClick={() => { setTab('security'); setMessage(null); }} />
          <TabBtn active={tab === 'update'} icon={ArrowUpCircle} label="系统更新" onClick={() => { setTab('update'); setMessage(null); }} />
        </div>

        {tab === 'overview' && (
          <div className="space-y-4">
            {/* Header Bar */}
            <div className="flex items-center justify-between gap-2 flex-wrap">
              <div className="text-xs" style={{ color: 'var(--text-muted)' }}>
                数据目录：<code className="font-mono">{sysStats?.dataDir || '-'}</code>
              </div>
              <button
                type="button"
                disabled={loadingStats}
                onClick={loadSystemStats}
                className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg text-xs font-medium border cursor-pointer hover:bg-black/5 dark:hover:bg-white/5 disabled:opacity-60"
                style={{ borderColor: 'var(--border-strong)', color: 'var(--text-primary)' }}
              >
                <RefreshCw size={12} className={loadingStats ? 'animate-spin' : ''} />
                <span>{loadingStats ? '统计中…' : '刷新统计'}</span>
              </button>
            </div>

            {!sysStats && loadingStats ? (
              <div className="py-10 flex items-center justify-center gap-2 text-xs" style={{ color: 'var(--text-muted)' }}>
                <Loader2 size={15} className="animate-spin" />
                <span>正在汇总全部账号数据与磁盘容量…</span>
              </div>
            ) : sysStats ? (
              <>
                {/* Top 4 KPI Cards */}
                <div className="grid grid-cols-2 sm:grid-cols-4 gap-2.5">
                  <StatKpiCard
                    icon={HardDrive}
                    iconColor="#3b82f6"
                    label="总占用空间"
                    value={formatBytes(sysStats.totalBytes)}
                    sub={`${sysStats.accountCount} 个账号 · ${sysStats.totalShards} 个分片库`}
                  />
                  <StatKpiCard
                    icon={Mail}
                    iconColor="#0b6ef3"
                    label="本地邮件总数"
                    value={sysStats.totalMessages.toLocaleString()}
                    sub={`未读 ${sysStats.unreadMessages.toLocaleString()} · 文件夹 ${sysStats.totalFolders}`}
                  />
                  <StatKpiCard
                    icon={Paperclip}
                    iconColor="#10b981"
                    label="附件总容量"
                    value={formatBytes(sysStats.attachmentsBytes)}
                    sub={`共 ${sysStats.attachmentsCount.toLocaleString()} 个文件 · 草稿 ${sysStats.totalDrafts}`}
                  />
                  <StatKpiCard
                    icon={BookUser}
                    iconColor="#f59e0b"
                    label="通讯录与缓存"
                    value={`${sysStats.contactsCount.toLocaleString()} 位`}
                    sub={`图片缓存 ${sysStats.remoteImagesCount} 张 (${formatBytes(sysStats.remoteImagesBytes)})`}
                  />
                </div>

                {/* Stacked Storage Distribution Bar */}
                {(() => {
                  const total = sysStats.totalBytes || 0;
                  const metaAndMaster = sysStats.metaDbBytes + sysStats.masterDbBytes;
                  const pct = (part: number) =>
                    total > 0 ? Math.max(part > 0 ? 2 : 0, Math.round((part / total) * 100)) : 0;
                  return (
                    <div
                      className="p-4 rounded-xl border space-y-2.5 text-xs"
                      style={{ background: 'var(--bg-app)', borderColor: 'var(--border-subtle)' }}
                    >
                      <div className="flex items-center justify-between gap-2">
                        <span className="text-sm font-semibold flex items-center gap-1.5">
                          <Database size={15} style={{ color: 'var(--accent)' }} />
                          存储构成分布
                        </span>
                        <span className="font-mono font-semibold" style={{ color: 'var(--text-primary)' }}>
                          {formatBytes(total)}
                        </span>
                      </div>

                      <div
                        className="h-2.5 w-full rounded-full overflow-hidden flex"
                        style={{ background: 'var(--border-subtle)' }}
                      >
                        {sysStats.mailDbBytes > 0 && (
                          <div
                            title={`邮件正文库：${formatBytes(sysStats.mailDbBytes)}`}
                            style={{ width: `${pct(sysStats.mailDbBytes)}%`, background: '#3b82f6' }}
                          />
                        )}
                        {sysStats.attachmentsBytes > 0 && (
                          <div
                            title={`本地附件：${formatBytes(sysStats.attachmentsBytes)}`}
                            style={{ width: `${pct(sysStats.attachmentsBytes)}%`, background: '#10b981' }}
                          />
                        )}
                        {sysStats.remoteImagesBytes > 0 && (
                          <div
                            title={`远程图片缓存：${formatBytes(sysStats.remoteImagesBytes)}`}
                            style={{ width: `${pct(sysStats.remoteImagesBytes)}%`, background: '#f59e0b' }}
                          />
                        )}
                        {metaAndMaster > 0 && (
                          <div
                            title={`索引与系统库：${formatBytes(metaAndMaster)}`}
                            style={{ width: `${pct(metaAndMaster)}%`, background: '#8b5cf6' }}
                          />
                        )}
                      </div>

                      <div className="grid grid-cols-2 sm:grid-cols-4 gap-2 pt-0.5" style={{ color: 'var(--text-secondary)' }}>
                        <div className="flex items-center gap-1.5">
                          <span className="w-2.5 h-2.5 rounded-sm bg-blue-500 shrink-0" />
                          <span className="truncate">邮件库：{formatBytes(sysStats.mailDbBytes)}</span>
                        </div>
                        <div className="flex items-center gap-1.5">
                          <span className="w-2.5 h-2.5 rounded-sm bg-emerald-500 shrink-0" />
                          <span className="truncate">附件：{formatBytes(sysStats.attachmentsBytes)}</span>
                        </div>
                        <div className="flex items-center gap-1.5">
                          <span className="w-2.5 h-2.5 rounded-sm bg-amber-500 shrink-0" />
                          <span className="truncate">图片缓存：{formatBytes(sysStats.remoteImagesBytes)}</span>
                        </div>
                        <div className="flex items-center gap-1.5">
                          <span className="w-2.5 h-2.5 rounded-sm bg-violet-500 shrink-0" />
                          <span className="truncate">系统/索引：{formatBytes(metaAndMaster)}</span>
                        </div>
                      </div>
                    </div>
                  );
                })()}

                {/* Per-Account Breakdown */}
                <div
                  className="p-4 rounded-xl border space-y-2.5 text-xs"
                  style={{ background: 'var(--bg-app)', borderColor: 'var(--border-subtle)' }}
                >
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-sm font-semibold">各邮箱账号明细（共 {sysStats.accounts.length} 个）</span>
                    <span style={{ color: 'var(--text-muted)' }}>
                      白名单规则 {sysStats.whitelistRulesCount} 条
                      {sysStats.syncingCount > 0 ? ` · ${sysStats.syncingCount} 个正在同步` : ''}
                    </span>
                  </div>

                  {sysStats.accounts.length === 0 ? (
                    <div className="py-4 text-center" style={{ color: 'var(--text-muted)' }}>
                      尚未添加任何邮箱账号
                    </div>
                  ) : (
                    <div className="space-y-2">
                      {sysStats.accounts.map((acc) => {
                        const share =
                          sysStats.totalBytes > 0
                            ? Math.max(acc.totalBytes > 0 ? 2 : 0, Math.round((acc.totalBytes / sysStats.totalBytes) * 100))
                            : 0;
                        return (
                          <div
                            key={acc.id}
                            className="p-3 rounded-lg border space-y-2"
                            style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-subtle)' }}
                          >
                            <div className="flex items-center justify-between gap-2 flex-wrap">
                              <div className="flex items-center gap-2 min-w-0">
                                <span
                                  className="w-2.5 h-2.5 rounded-full shrink-0"
                                  style={{ backgroundColor: acc.color || 'var(--accent)' }}
                                />
                                <span className="font-semibold truncate">{acc.displayName}</span>
                                <span className="truncate font-mono text-[11px]" style={{ color: 'var(--text-muted)' }}>
                                  {acc.email}
                                </span>
                                <span
                                  className="text-[10px] px-1.5 py-0.5 rounded-full shrink-0"
                                  style={{ background: 'var(--bg-app)', color: 'var(--text-secondary)' }}
                                >
                                  {providerLabel(acc.provider)}
                                </span>
                              </div>
                              <div className="flex items-center gap-2 shrink-0">
                                {acc.syncing ? (
                                  <span className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded-full text-[10.5px] bg-blue-500/15 text-blue-500 font-medium">
                                    <Loader2 size={10} className="animate-spin" /> 同步中
                                  </span>
                                ) : acc.lastError ? (
                                  <span
                                    title={acc.lastError}
                                    className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded-full text-[10.5px] bg-red-500/15 text-red-500 font-medium"
                                  >
                                    <AlertCircle size={10} /> 异常
                                  </span>
                                ) : (
                                  <span className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded-full text-[10.5px] bg-emerald-500/15 text-emerald-500 font-medium">
                                    <CheckCircle2 size={10} /> 正常
                                  </span>
                                )}
                                <span className="font-mono font-semibold" style={{ color: 'var(--text-primary)' }}>
                                  {formatBytes(acc.totalBytes)}
                                </span>
                              </div>
                            </div>

                            <div className="h-1.5 w-full rounded-full overflow-hidden" style={{ background: 'var(--border-subtle)' }}>
                              <div
                                className="h-full rounded-full"
                                style={{ width: `${share}%`, backgroundColor: acc.color || 'var(--accent)' }}
                              />
                            </div>

                            <div className="flex items-center justify-between gap-2 flex-wrap text-[11px]" style={{ color: 'var(--text-secondary)' }}>
                              <div className="flex items-center gap-3 flex-wrap">
                                <span>
                                  邮件 <strong style={{ color: 'var(--text-primary)' }}>{acc.totalMessages.toLocaleString()}</strong>
                                  {acc.unreadMessages > 0 ? `（未读 ${acc.unreadMessages.toLocaleString()}）` : ''}
                                </span>
                                <span>文件夹 {acc.folderCount}</span>
                                <span>
                                  附件 {acc.attachmentsCount} ({formatBytes(acc.attachmentsBytes)})
                                </span>
                                <span>
                                  缓存图 {acc.remoteImagesCount} ({formatBytes(acc.remoteImagesBytes)})
                                </span>
                                <span>分片 {acc.shardsCount}</span>
                              </div>
                              <span style={{ color: 'var(--text-muted)' }}>
                                {acc.lastSyncAt ? `同步于 ${formatFullDate(acc.lastSyncAt)}` : '尚未同步'}
                              </span>
                            </div>
                          </div>
                        );
                      })}
                    </div>
                  )}
                </div>
              </>
            ) : null}
          </div>
        )}

        {tab === 'oauth' && (
          <form onSubmit={handleSaveOAuth} className="space-y-4">
            {/* Outlook OAuth Card */}
            <div className="p-4 rounded-xl border space-y-3" style={{ background: 'var(--bg-app)', borderColor: 'var(--border-subtle)' }}>
              <div className="flex items-center justify-between gap-2">
                <h3 className="text-sm font-semibold flex items-center gap-2">
                  <span className="w-2.5 h-2.5 rounded-full bg-[#0078D4]" />
                  Outlook / Microsoft 365 (Azure Entra ID)
                </h3>
                <div className="flex items-center gap-2">
                  {settings?.oauth.outlook.configured && (
                    <span className="text-[11px] px-2 py-0.5 rounded-full bg-emerald-500/15 text-emerald-500 font-medium">
                      已启用
                    </span>
                  )}
                  <button
                    type="button"
                    disabled={testingProv !== null}
                    onClick={() => handleTestOAuth('outlook')}
                    className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg text-[11px] font-medium border cursor-pointer hover:bg-black/5 dark:hover:bg-white/5 disabled:opacity-60"
                    style={{ borderColor: 'var(--border-strong)', color: 'var(--text-primary)' }}
                  >
                    {testingProv === 'outlook' ? <Loader2 size={12} className="animate-spin" /> : <Wifi size={12} />}
                    <span>{testingProv === 'outlook' ? '测试中…' : '测试连通性'}</span>
                  </button>
                </div>
              </div>

              {settings && (
                <div className="text-xs flex items-center justify-between gap-2 px-2.5 py-1.5 rounded-lg border" style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-subtle)' }}>
                  <span className="truncate" style={{ color: 'var(--text-secondary)' }}>
                    回调地址: <code>{settings.oauth.outlook.redirectUri}</code>
                  </span>
                  <button
                    type="button"
                    onClick={() => copyText('outlook', settings.oauth.outlook.redirectUri)}
                    className="inline-flex items-center gap-1 shrink-0 cursor-pointer"
                    style={{ color: 'var(--accent)' }}
                  >
                    {copiedKey === 'outlook' ? <Check size={13} /> : <Copy size={13} />}
                    <span>{copiedKey === 'outlook' ? '已复制' : '复制'}</span>
                  </button>
                </div>
              )}

              <div className="grid grid-cols-1 sm:grid-cols-2 gap-2.5 text-xs">
                <div>
                  <label className="block mb-1" style={{ color: 'var(--text-secondary)' }}>Application (Client) ID</label>
                  <input
                    value={outlookClientId}
                    onChange={(e) => setOutlookClientId(e.target.value)}
                    placeholder="xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx"
                    className="w-full px-2.5 py-2 rounded-lg border"
                    style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
                  />
                </div>
                <div>
                  <label className="block mb-1" style={{ color: 'var(--text-secondary)' }}>
                    Client Secret {settings?.oauth.outlook.hasSecret ? '（已保存，留空不修改）' : '（Web 应用填写）'}
                  </label>
                  <input
                    type="password"
                    value={outlookClientSecret}
                    onChange={(e) => setOutlookClientSecret(e.target.value)}
                    placeholder={settings?.oauth.outlook.hasSecret ? '••••••••••••' : '输入客户端密码'}
                    className="w-full px-2.5 py-2 rounded-lg border"
                    style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
                  />
                </div>
                <div className="sm:col-span-2">
                  <label className="block mb-1" style={{ color: 'var(--text-secondary)' }}>Tenant ID（个人 + 企业通用请保持 common）</label>
                  <input
                    value={outlookTenantId}
                    onChange={(e) => setOutlookTenantId(e.target.value)}
                    placeholder="common"
                    className="w-full px-2.5 py-2 rounded-lg border"
                    style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
                  />
                </div>
              </div>

              {testResults.outlook && <ConnectivityBox result={testResults.outlook} />}
            </div>

            {/* Gmail OAuth Card */}
            <div className="p-4 rounded-xl border space-y-3" style={{ background: 'var(--bg-app)', borderColor: 'var(--border-subtle)' }}>
              <div className="flex items-center justify-between gap-2">
                <h3 className="text-sm font-semibold flex items-center gap-2">
                  <span className="w-2.5 h-2.5 rounded-full bg-[#EA4335]" />
                  Gmail (Google Cloud OAuth 2.0)
                </h3>
                <div className="flex items-center gap-2">
                  {settings?.oauth.gmail.configured && (
                    <span className="text-[11px] px-2 py-0.5 rounded-full bg-emerald-500/15 text-emerald-500 font-medium">
                      已启用
                    </span>
                  )}
                  <button
                    type="button"
                    disabled={testingProv !== null}
                    onClick={() => handleTestOAuth('gmail')}
                    className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg text-[11px] font-medium border cursor-pointer hover:bg-black/5 dark:hover:bg-white/5 disabled:opacity-60"
                    style={{ borderColor: 'var(--border-strong)', color: 'var(--text-primary)' }}
                  >
                    {testingProv === 'gmail' ? <Loader2 size={12} className="animate-spin" /> : <Wifi size={12} />}
                    <span>{testingProv === 'gmail' ? '测试中…' : '测试连通性'}</span>
                  </button>
                </div>
              </div>

              {settings && (
                <div className="text-xs flex items-center justify-between gap-2 px-2.5 py-1.5 rounded-lg border" style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-subtle)' }}>
                  <span className="truncate" style={{ color: 'var(--text-secondary)' }}>
                    回调地址: <code>{settings.oauth.gmail.redirectUri}</code>
                  </span>
                  <button
                    type="button"
                    onClick={() => copyText('gmail', settings.oauth.gmail.redirectUri)}
                    className="inline-flex items-center gap-1 shrink-0 cursor-pointer"
                    style={{ color: 'var(--accent)' }}
                  >
                    {copiedKey === 'gmail' ? <Check size={13} /> : <Copy size={13} />}
                    <span>{copiedKey === 'gmail' ? '已复制' : '复制'}</span>
                  </button>
                </div>
              )}

              <div className="grid grid-cols-1 sm:grid-cols-2 gap-2.5 text-xs">
                <div>
                  <label className="block mb-1" style={{ color: 'var(--text-secondary)' }}>Google Client ID</label>
                  <input
                    value={gmailClientId}
                    onChange={(e) => setGmailClientId(e.target.value)}
                    placeholder="xxxx.apps.googleusercontent.com"
                    className="w-full px-2.5 py-2 rounded-lg border"
                    style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
                  />
                </div>
                <div>
                  <label className="block mb-1" style={{ color: 'var(--text-secondary)' }}>
                    Google Client Secret {settings?.oauth.gmail.hasSecret ? '（已保存，留空不修改）' : ''}
                  </label>
                  <input
                    type="password"
                    value={gmailClientSecret}
                    onChange={(e) => setGmailClientSecret(e.target.value)}
                    placeholder={settings?.oauth.gmail.hasSecret ? '••••••••••••' : 'GOCSPX-...'}
                    className="w-full px-2.5 py-2 rounded-lg border"
                    style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
                  />
                </div>
              </div>

              {testResults.gmail && <ConnectivityBox result={testResults.gmail} />}
            </div>

            <div className="flex justify-end">
              <button
                type="submit"
                disabled={saving}
                className="px-5 py-2 rounded-lg text-xs font-semibold text-white cursor-pointer disabled:opacity-60"
                style={{ background: 'var(--accent)' }}
              >
                {saving ? '保存中…' : '保存 OAuth 2.0 配置'}
              </button>
            </div>
          </form>
        )}

        {tab === 'remoteImages' && (
          <div className="space-y-4">
            {/* Local cache stats */}
            <div
              className="p-4 rounded-xl border space-y-2.5 text-xs"
              style={{ background: 'var(--bg-app)', borderColor: 'var(--border-subtle)' }}
            >
              <div className="flex items-center justify-between gap-2 flex-wrap">
                <div className="flex items-center gap-2 text-sm font-semibold">
                  <HardDrive size={15} style={{ color: 'var(--accent)' }} />
                  <span>本地远程图片缓存</span>
                </div>
                <button
                  type="button"
                  disabled={clearingCache || cacheStats.count === 0}
                  onClick={handleClearRemoteCache}
                  className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg text-xs font-medium border cursor-pointer hover:bg-red-500/10 hover:text-red-500 disabled:opacity-50"
                  style={{ borderColor: 'var(--border-strong)', color: 'var(--text-primary)' }}
                >
                  {clearingCache ? <Loader2 size={12} className="animate-spin" /> : <Trash2 size={12} />}
                  <span>清理本地缓存</span>
                </button>
              </div>
              <div className="flex items-center gap-4 flex-wrap" style={{ color: 'var(--text-secondary)' }}>
                <span>
                  已缓存图片：<strong style={{ color: 'var(--text-primary)' }}>{cacheStats.count}</strong> 张
                </span>
                <span>
                  占用空间：<strong style={{ color: 'var(--text-primary)' }}>{formatBytes(cacheStats.totalBytes)}</strong>
                </span>
              </div>
              <p className="text-[11px] leading-relaxed" style={{ color: 'var(--text-muted)' }}>
                白名单命中的远程图片会在同步新邮件及打开邮件时按邮箱账号隔离下载到本地，并按域名与一级哈希分桶存放（
                <code>accounts/&lt;账号目录&gt;/remote_images/&lt;域名&gt;/&lt;hash前2位&gt;/</code>
                ），防止单目录文件过多且支持单账号打包迁移。
              </p>
            </div>

            {/* Whitelist manager */}
            <div
              className="p-4 rounded-xl border space-y-3"
              style={{ background: 'var(--bg-app)', borderColor: 'var(--border-subtle)' }}
            >
              <div>
                <h3 className="text-sm font-semibold">域名白名单（支持子域名自动匹配）</h3>
                <p className="text-xs mt-0.5" style={{ color: 'var(--text-secondary)' }}>
                  例如添加 <code>github.com</code> 将自动匹配 <code>github.com</code> 及所有子域名（如 <code>cdn.github.com</code>）。
                </p>
              </div>

              <form onSubmit={handleAddWhitelist} className="flex items-center gap-2 flex-wrap sm:flex-nowrap text-xs">
                <select
                  value={newWhitelistKind}
                  onChange={(e) => setNewWhitelistKind(e.target.value as RemoteImageRuleKind)}
                  className="px-2.5 py-2 rounded-lg border shrink-0"
                  style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
                >
                  <option value="domain">图片域名</option>
                  <option value="sender">发件人域名</option>
                </select>
                <input
                  value={newWhitelistDomain}
                  onChange={(e) => setNewWhitelistDomain(e.target.value)}
                  placeholder={newWhitelistKind === 'domain' ? '例如：avatars.githubusercontent.com' : '例如：github.com'}
                  className="flex-1 min-w-0 px-2.5 py-2 rounded-lg border"
                  style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
                />
                <button
                  type="submit"
                  disabled={saving || !newWhitelistDomain.trim()}
                  className="inline-flex items-center gap-1 px-3.5 py-2 rounded-lg font-semibold text-white shrink-0 cursor-pointer disabled:opacity-50"
                  style={{ background: 'var(--accent)' }}
                >
                  <Plus size={13} />
                  <span>添加</span>
                </button>
              </form>

              {whitelistRules.length === 0 ? (
                <div
                  className="text-xs py-6 text-center rounded-lg border border-dashed"
                  style={{ borderColor: 'var(--border-strong)', color: 'var(--text-muted)' }}
                >
                  暂无白名单域名。首次打开含远程图片的邮件时，可在顶部提示条点击「白名单选项」快速添加。
                </div>
              ) : (
                <div
                  className="rounded-lg border divide-y max-h-60 overflow-y-auto"
                  style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-subtle)' }}
                >
                  {whitelistRules.map((rule) => (
                    <div
                      key={`${rule.kind}:${rule.domain}`}
                      className="flex items-center justify-between gap-2 px-3 py-2 text-xs"
                      style={{ borderColor: 'var(--border-subtle)' }}
                    >
                      <div className="flex items-center gap-2 min-w-0">
                        {rule.kind === 'sender' ? (
                          <Mail size={13} className="text-emerald-500 shrink-0" />
                        ) : (
                          <Globe size={13} className="text-amber-500 shrink-0" />
                        )}
                        <code className="font-mono font-medium truncate">
                          {rule.kind === 'sender' ? `@${rule.domain}` : rule.domain}
                        </code>
                        <span
                          className="text-[10px] px-1.5 py-0.5 rounded-full shrink-0"
                          style={{
                            background: rule.kind === 'sender' ? 'rgba(16,185,129,0.12)' : 'rgba(245,158,11,0.12)',
                            color: rule.kind === 'sender' ? '#10b981' : '#d97706',
                          }}
                        >
                          {rule.kind === 'sender' ? '发件人域名' : '图片域名'}
                        </span>
                      </div>
                      <button
                        type="button"
                        onClick={() => handleRemoveWhitelist(rule)}
                        className="inline-flex items-center gap-1 px-2 py-1 rounded text-[11px] cursor-pointer hover:bg-red-500/10 hover:text-red-500 shrink-0"
                        style={{ color: 'var(--text-muted)' }}
                      >
                        <Trash2 size={12} />
                        <span>移除</span>
                      </button>
                    </div>
                  ))}
                </div>
              )}
            </div>
          </div>
        )}

        {tab === 'sync' && (
          <form onSubmit={handleSaveSync} className="space-y-4">
            <div className="p-4 rounded-xl border space-y-3" style={{ background: 'var(--bg-app)', borderColor: 'var(--border-subtle)' }}>
              <label className="block text-sm font-semibold">后台自动同步间隔</label>
              <p className="text-xs" style={{ color: 'var(--text-secondary)' }}>
                WebMail 会在后台定时增量拉取所有已启用的邮箱账号（最低 30 秒，建议 180 秒以避免触发 QQ/163 频控）。
              </p>
              <select
                value={syncInterval}
                onChange={(e) => setSyncInterval(Number(e.target.value))}
                className="w-full px-3 py-2 text-sm rounded-lg border"
                style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
              >
                <option value={60}>每 1 分钟</option>
                <option value={180}>每 3 分钟（推荐）</option>
                <option value={300}>每 5 分钟</option>
                <option value={600}>每 10 分钟</option>
                <option value={900}>每 15 分钟</option>
              </select>
            </div>
            <div className="flex justify-end">
              <button
                type="submit"
                disabled={saving}
                className="px-5 py-2 rounded-lg text-xs font-semibold text-white cursor-pointer disabled:opacity-60"
                style={{ background: 'var(--accent)' }}
              >
                保存同步设置
              </button>
            </div>
          </form>
        )}

        {tab === 'security' && (
          <form onSubmit={handleChangePassword} className="space-y-3.5">
            <div className="p-4 rounded-xl border space-y-3" style={{ background: 'var(--bg-app)', borderColor: 'var(--border-subtle)' }}>
              <div className="flex items-center gap-2 text-sm font-semibold">
                <KeyRound size={15} />
                <span>修改登录账号与密码</span>
              </div>
              <p className="text-xs" style={{ color: 'var(--text-secondary)' }}>
                默认通过 <code>docker-compose.yml</code> 中的 <code>AUTH_USERNAME</code> 与 <code>AUTH_PASSWORD</code> 环境变量配置；修改 Compose 后重启容器也会自动同步生效。
              </p>
              <input
                type="text"
                required
                value={newUsername}
                onChange={(e) => setNewUsername(e.target.value)}
                placeholder="登录账号"
                className="w-full px-3 py-2 text-sm rounded-lg border"
                style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
              />
              <input
                type="password"
                required
                value={curPass}
                onChange={(e) => setCurPass(e.target.value)}
                placeholder="当前密码"
                className="w-full px-3 py-2 text-sm rounded-lg border"
                style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
              />
              <input
                type="password"
                required
                value={newPass}
                onChange={(e) => setNewPass(e.target.value)}
                placeholder="新密码（至少 6 位）"
                className="w-full px-3 py-2 text-sm rounded-lg border"
                style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
              />
              <input
                type="password"
                required
                value={confirmPass}
                onChange={(e) => setConfirmPass(e.target.value)}
                placeholder="确认新密码"
                className="w-full px-3 py-2 text-sm rounded-lg border"
                style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
              />
            </div>
            <div className="flex justify-end">
              <button
                type="submit"
                disabled={saving}
                className="px-5 py-2 rounded-lg text-xs font-semibold text-white cursor-pointer disabled:opacity-60"
                style={{ background: 'var(--accent)' }}
              >
                更新账号密码
              </button>
            </div>
          </form>
        )}

        {tab === 'update' && (
          <div className="space-y-4">
            <div className="p-4 rounded-xl border space-y-2.5 text-xs" style={{ background: 'var(--bg-app)', borderColor: 'var(--border-subtle)' }}>
              <div className="flex items-center justify-between gap-2">
                <span className="text-sm font-semibold">当前版本信息</span>
                <span
                  className="px-2 py-0.5 rounded-full font-mono text-[11px] font-semibold"
                  style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
                >
                  {verInfo?.version || 'dev'}
                </span>
              </div>
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-1.5" style={{ color: 'var(--text-secondary)' }}>
                <div>提交哈希：<code>{verInfo?.commit || '-'}</code></div>
                <div>运行平台：<code>{verInfo ? `${verInfo.goos}/${verInfo.goarch}` : '-'}</code></div>
                <div className="sm:col-span-2">构建时间：<code>{verInfo?.buildTime || '-'}</code></div>
                <div className="sm:col-span-2 truncate">
                  更新落地路径：<code>{verInfo?.targetPath || '-'}</code>
                  {verInfo?.inDocker ? '（持久化数据卷，重启容器不回退）' : ''}
                </div>
              </div>
              <div className="pt-2 flex items-center gap-2">
                <button
                  type="button"
                  disabled={checkingUpdate || applyingUpdate}
                  onClick={handleCheckUpdate}
                  className="inline-flex items-center gap-1.5 px-4 py-2 rounded-lg text-xs font-semibold text-white cursor-pointer disabled:opacity-60"
                  style={{ background: 'var(--accent)' }}
                >
                  {checkingUpdate ? <Loader2 size={14} className="animate-spin" /> : <RefreshCw size={14} />}
                  <span>{checkingUpdate ? '正在检查…' : '检查更新'}</span>
                </button>
              </div>
            </div>

            {updateCheck && (
              <div
                className="p-4 rounded-xl border space-y-3 text-xs"
                style={{
                  background: 'var(--bg-app)',
                  borderColor: updateCheck.updateAvailable ? 'rgba(11,110,243,0.45)' : 'rgba(22,163,74,0.35)',
                }}
              >
                <div className="flex items-center justify-between gap-2">
                  <span className="text-sm font-semibold">
                    {updateCheck.updateAvailable ? '发现新版本！' : '当前已是最新版本'}
                  </span>
                  <span className="font-mono text-[11px] font-semibold" style={{ color: 'var(--accent)' }}>
                    {updateCheck.latest.version} ({updateCheck.latest.commit})
                  </span>
                </div>
                <div style={{ color: 'var(--text-secondary)' }}>
                  发布时间：<code>{updateCheck.latest.buildTime}</code> · 目标包：<code>{updateCheck.assetName}</code>
                </div>
                {updateCheck.latest.notes && (
                  <pre
                    className="whitespace-pre-wrap font-sans text-xs p-2.5 rounded-lg border m-0"
                    style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-subtle)', color: 'var(--text-primary)' }}
                  >
                    {updateCheck.latest.notes}
                  </pre>
                )}

                {updateCheck.updateAvailable ? (
                  verInfo?.supported ? (
                    <div className="flex justify-end">
                      <button
                        type="button"
                        disabled={applyingUpdate}
                        onClick={handleApplyUpdate}
                        className="inline-flex items-center gap-1.5 px-4 py-2 rounded-lg text-xs font-semibold text-white cursor-pointer disabled:opacity-60"
                        style={{ background: '#16a34a' }}
                      >
                        {applyingUpdate ? <Loader2 size={14} className="animate-spin" /> : <ArrowUpCircle size={14} />}
                        <span>
                          {applyingUpdate ? '正在下载校验并重启…' : '一键更新并原地重启'}
                        </span>
                      </button>
                    </div>
                  ) : (
                    <div style={{ color: 'var(--text-muted)' }}>
                      当前运行平台（{verInfo?.goos}/{verInfo?.goarch}）暂不支持一键自更新，仅支持 Linux amd64。
                    </div>
                  )
                ) : (
                  <div className="flex items-center gap-1.5 text-emerald-600 dark:text-emerald-400 font-medium">
                    <CheckCircle2 size={14} />
                    <span>当前已是最新版本，无需更新。</span>
                  </div>
                )}
              </div>
            )}
          </div>
        )}

        {message && (
          <div
            className={`text-xs px-3.5 py-2.5 rounded-lg border ${
              message.type === 'ok'
                ? 'bg-emerald-500/10 text-emerald-600 dark:text-emerald-400 border-emerald-500/25'
                : 'bg-red-500/10 text-red-500 border-red-500/25'
            }`}
          >
            {message.text}
          </div>
        )}
      </div>
    </ModalDialog>
  );
};

const ConnectivityBox: React.FC<{
  result: {
    allOk: boolean;
    proxyDetected?: string;
    dnsServers?: string[];
    checks: Array<{
      name: string;
      target: string;
      ok: boolean;
      latencyMs: number;
      resolvedIps?: string[];
      remoteAddr?: string;
      isFakeIp?: boolean;
      detail?: string;
    }>;
  };
}> = ({ result }) => (
  <div
    className="p-2.5 rounded-lg border text-[11.5px] space-y-2 select-text"
    style={{
      background: 'var(--bg-surface)',
      borderColor: result.allOk ? 'rgba(22,163,74,0.35)' : 'rgba(239,68,68,0.35)',
    }}
  >
    <div className="flex items-center justify-between gap-2 flex-wrap text-[11px]" style={{ color: 'var(--text-muted)' }}>
      <span>DNS：{result.dnsServers?.length ? result.dnsServers.join(', ') : '系统默认'}</span>
      <span>代理：{result.proxyDetected || '无'}</span>
    </div>
    {result.checks.map((ch, idx) => (
      <div key={idx} className="flex items-start gap-2">
        {ch.ok ? (
          <CheckCircle2 size={14} className="text-emerald-500 shrink-0 mt-0.5" />
        ) : (
          <XCircle size={14} className="text-red-500 shrink-0 mt-0.5" />
        )}
        <div className="flex-1 min-w-0">
          <div className="flex items-center justify-between gap-2">
            <span className="font-medium">{ch.name}</span>
            <span style={{ color: 'var(--text-muted)' }}>{ch.latencyMs} ms</span>
          </div>
          <div className="text-[11px] font-mono flex items-center gap-1.5 flex-wrap" style={{ color: 'var(--text-muted)' }}>
            <span>
              解析 IP：{ch.resolvedIps?.length ? ch.resolvedIps.join(', ') : '(解析失败/未获取)'}
            </span>
            {ch.isFakeIp && (
              <span className="px-1.5 py-0.2 rounded bg-amber-500/15 text-amber-500 font-sans font-semibold text-[10px]">
                Fake-IP
              </span>
            )}
            {ch.remoteAddr && <span>→ 连接 {ch.remoteAddr}</span>}
          </div>
          <div className="text-[11px] break-all" style={{ color: ch.ok ? 'var(--text-secondary)' : '#ef4444' }}>
            {ch.detail}
          </div>
        </div>
      </div>
    ))}
  </div>
);

const StatKpiCard: React.FC<{
  icon: React.ComponentType<{ size?: number; style?: React.CSSProperties }>;
  iconColor: string;
  label: string;
  value: string;
  sub: string;
}> = ({ icon: Icon, iconColor, label, value, sub }) => (
  <div
    className="p-3 rounded-xl border space-y-1"
    style={{ background: 'var(--bg-app)', borderColor: 'var(--border-subtle)' }}
  >
    <div className="flex items-center justify-between gap-1 text-[11px]" style={{ color: 'var(--text-muted)' }}>
      <span>{label}</span>
      <Icon size={14} style={{ color: iconColor }} />
    </div>
    <div className="text-base font-bold font-mono tracking-tight" style={{ color: 'var(--text-primary)' }}>
      {value}
    </div>
    <div className="text-[10.5px] truncate" style={{ color: 'var(--text-secondary)' }} title={sub}>
      {sub}
    </div>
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
