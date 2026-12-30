import React, { useEffect, useState } from 'react';
import {
  ArrowUpCircle,
  Check,
  CheckCircle2,
  Copy,
  KeyRound,
  Loader2,
  Lock,
  RefreshCw,
  Shield,
  Wifi,
  XCircle,
} from 'lucide-react';
import type { SettingsData } from '../types/mail';
import { api } from '../lib/api';
import { ModalDialog } from './ModalDialog';

interface SettingsModalProps {
  open: boolean;
  onClose: () => void;
  onSaved: (msg: string) => void;
}

export const SettingsModal: React.FC<SettingsModalProps> = ({ open, onClose, onSaved }) => {
  const [tab, setTab] = useState<'oauth' | 'sync' | 'security' | 'update'>('oauth');
  const [settings, setSettings] = useState<SettingsData | null>(null);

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
              window.location.reload();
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

  useEffect(() => {
    if (!open) return;
    setMessage(null);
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
    api.getVersion().then(setVerInfo).catch(() => {});
  }, [open]);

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
      subtitle="配置 Outlook / Gmail OAuth 2.0 应用凭证、后台同步周期与主密码"
      widthClass="w-[min(660px,95vw)]"
    >
      <div className="p-5 space-y-4">
        {/* Tabs */}
        <div className="flex gap-1.5 border-b pb-2.5 flex-wrap" style={{ borderColor: 'var(--border-subtle)' }}>
          <TabBtn active={tab === 'oauth'} icon={Shield} label="OAuth 2.0 配置" onClick={() => { setTab('oauth'); setMessage(null); }} />
          <TabBtn active={tab === 'sync'} icon={RefreshCw} label="同步周期" onClick={() => { setTab('sync'); setMessage(null); }} />
          <TabBtn active={tab === 'security'} icon={Lock} label="账号与密码" onClick={() => { setTab('security'); setMessage(null); }} />
          <TabBtn active={tab === 'update'} icon={ArrowUpCircle} label="系统更新" onClick={() => { setTab('update'); setMessage(null); }} />
        </div>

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

                {verInfo?.supported ? (
                  <div className="flex justify-end">
                    <button
                      type="button"
                      disabled={applyingUpdate}
                      onClick={handleApplyUpdate}
                      className="inline-flex items-center gap-1.5 px-4 py-2 rounded-lg text-xs font-semibold text-white cursor-pointer disabled:opacity-60"
                      style={{ background: updateCheck.updateAvailable ? '#16a34a' : 'var(--accent)' }}
                    >
                      {applyingUpdate ? <Loader2 size={14} className="animate-spin" /> : <ArrowUpCircle size={14} />}
                      <span>
                        {applyingUpdate
                          ? '正在下载校验并重启…'
                          : updateCheck.updateAvailable
                            ? '一键更新并原地重启'
                            : '重新下载并覆盖当前版本'}
                      </span>
                    </button>
                  </div>
                ) : (
                  <div style={{ color: 'var(--text-muted)' }}>
                    当前运行平台（{verInfo?.goos}/{verInfo?.goarch}）暂不支持一键自更新，仅支持 Linux amd64/arm64。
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
