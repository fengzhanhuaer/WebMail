import React, { useEffect, useState } from 'react';
import {
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  ExternalLink,
  KeyRound,
  Loader2,
  Settings,
  ShieldCheck,
} from 'lucide-react';
import type { AuthMethod, ProviderPreset, SecurityMode } from '../types/mail';
import { api } from '../lib/api';
import { ModalDialog } from './ModalDialog';

interface AccountModalProps {
  open: boolean;
  onClose: () => void;
  onCreated: () => void;
  onOpenSettings: () => void;
}

export const AccountModal: React.FC<AccountModalProps> = ({
  open,
  onClose,
  onCreated,
  onOpenSettings,
}) => {
  const [presets, setPresets] = useState<ProviderPreset[]>([]);
  const [oauthStatus, setOauthStatus] = useState<Record<string, { configured: boolean; redirectUri: string }>>({});
  const [selectedId, setSelectedId] = useState('outlook');
  const [authMethod, setAuthMethod] = useState<AuthMethod>('oauth2');

  const [displayName, setDisplayName] = useState('');
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [color, setColor] = useState('#0078D4');

  // Advanced IMAP/SMTP fields
  const [showAdvanced, setShowAdvanced] = useState(false);
  const [imapHost, setImapHost] = useState('');
  const [imapPort, setImapPort] = useState(993);
  const [imapSecurity, setImapSecurity] = useState<SecurityMode>('tls');
  const [smtpHost, setSmtpHost] = useState('');
  const [smtpPort, setSmtpPort] = useState(465);
  const [smtpSecurity, setSmtpSecurity] = useState<SecurityMode>('tls');
  const [carddavUrl, setCarddavUrl] = useState('');
  const [qiyeRegion, setQiyeRegion] = useState<'default' | 'hz'>('default');
  const [requiresImapId, setRequiresImapId] = useState(false);

  const [testing, setTesting] = useState(false);
  const [saving, setSaving] = useState(false);
  const [statusMsg, setStatusMsg] = useState<{ type: 'ok' | 'err'; text: string } | null>(null);

  useEffect(() => {
    if (!open) return;
    setStatusMsg(null);
    api.getProviders().then((res) => {
      setPresets(res.presets);
      setOauthStatus(res.oauthStatus || {});
      const initial = res.presets.find((p) => p.id === selectedId) || res.presets[0];
      if (initial) applyPreset(initial);
    });
  }, [open]);

  const activePreset = presets.find((p) => p.id === selectedId);

  const applyPreset = (p: ProviderPreset) => {
    setSelectedId(p.id);
    setAuthMethod(p.defaultAuth);
    setColor(p.color);
    setImapHost(p.imapHost);
    setImapPort(p.imapPort);
    setImapSecurity(p.imapSecurity);
    setSmtpHost(p.smtpHost);
    setSmtpPort(p.smtpPort);
    setSmtpSecurity(p.smtpSecurity);
    setCarddavUrl(p.carddavUrl || '');
    setQiyeRegion('default');
    setRequiresImapId(p.requiresImapId);
    setShowAdvanced(p.id === 'custom');
    setStatusMsg(null);
  };

  const applyQiye163Region = (region: 'default' | 'hz') => {
    setQiyeRegion(region);
    if (region === 'hz') {
      setImapHost('imaphz.qiye.163.com');
      setSmtpHost('smtphz.qiye.163.com');
      setCarddavUrl('https://contactshz.qiye.163.com/');
    } else {
      setImapHost('imap.qiye.163.com');
      setSmtpHost('smtp.qiye.163.com');
      setCarddavUrl('https://contacts.qiye.163.com/');
    }
  };

  const handleOAuthConnect = async () => {
    setStatusMsg(null);
    setSaving(true);
    // Open the new tab synchronously inside the click gesture so mobile/desktop popup blockers allow it
    const authWin = window.open('about:blank', '_blank');
    if (authWin) {
      try {
        authWin.document.write(
          '<!doctype html><meta charset="utf-8"><title>正在前往授权登录...</title><body style="font-family:sans-serif;display:flex;align-items:center;justify-content:center;height:100vh;color:#475569">正在跳转至 OAuth 2.0 授权页面，请稍候…</body>'
        );
      } catch {
        // ignore cross-origin restrictions
      }
    }
    try {
      const res = await api.startOAuth(selectedId);
      if (authWin && !authWin.closed) {
        authWin.location.href = res.authUrl;
        setStatusMsg({
          type: 'ok',
          text: '已在新页面打开授权登录，请在新标签页完成授权，成功后当前页面将自动刷新。',
        });
        setSaving(false);
      } else {
        window.location.href = res.authUrl;
      }
    } catch (err: any) {
      try {
        authWin?.close();
      } catch {
        // ignore
      }
      setStatusMsg({ type: 'err', text: err.message || '无法发起 OAuth 2.0 授权' });
      setSaving(false);
    }
  };

  const buildPayload = () => ({
    provider: selectedId,
    displayName: displayName.trim() || email.split('@')[0],
    email: email.trim(),
    username: email.trim(),
    password,
    color,
    authMethod: 'password',
    imapHost: imapHost.trim(),
    imapPort: Number(imapPort),
    imapSecurity,
    smtpHost: smtpHost.trim(),
    smtpPort: Number(smtpPort),
    smtpSecurity,
    carddavUrl: carddavUrl.trim(),
    requiresImapId,
  });

  const handleTest = async () => {
    setStatusMsg(null);
    if (!email.trim() || !password) {
      setStatusMsg({ type: 'err', text: '请先填写邮箱地址和授权码/密码' });
      return;
    }
    setTesting(true);
    try {
      const res = await api.testAccount(buildPayload());
      setStatusMsg({ type: 'ok', text: res.message || '连接验证成功！' });
    } catch (err: any) {
      setStatusMsg({ type: 'err', text: err.message || '连接测试失败' });
    } finally {
      setTesting(false);
    }
  };

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    setStatusMsg(null);
    setSaving(true);
    try {
      await api.createAccount(buildPayload());
      setEmail('');
      setPassword('');
      setDisplayName('');
      onCreated();
      onClose();
    } catch (err: any) {
      setStatusMsg({ type: 'err', text: err.message || '添加邮箱失败' });
    } finally {
      setSaving(false);
    }
  };

  const isOAuthProvider = activePreset?.authMethods.includes('oauth2');
  const oauthReady = Boolean(oauthStatus[selectedId]?.configured);

  return (
    <ModalDialog
      open={open}
      onClose={onClose}
      title="添加邮箱账号"
      subtitle="内置 Outlook、Gmail、QQ、网易 163 与网易企业邮预设，支持 OAuth 2.0 与 IMAP/SMTP/CardDAV"
      widthClass="w-[min(680px,95vw)]"
    >
      <div className="p-5 space-y-5">
        {/* Provider Selector Cards */}
        <div className="grid grid-cols-2 sm:grid-cols-3 gap-2">
          {presets.map((p) => {
            const active = p.id === selectedId;
            return (
              <button
                key={p.id}
                type="button"
                onClick={() => applyPreset(p)}
                className="p-2.5 rounded-xl border text-left transition-all cursor-pointer flex items-center gap-2"
                style={{
                  borderColor: active ? p.color : 'var(--border-subtle)',
                  background: active ? `${p.color}14` : 'var(--bg-app)',
                }}
              >
                <span className="w-3 h-3 rounded-full shrink-0" style={{ background: p.color }} />
                <span className="text-xs font-semibold leading-tight truncate">
                  {p.id === 'outlook'
                    ? 'Outlook'
                    : p.id === 'gmail'
                      ? 'Gmail'
                      : p.id === 'qq'
                        ? 'QQ 邮箱'
                        : p.id === '163'
                          ? '网易 163'
                          : p.id === 'qiye163'
                            ? '网易企业邮'
                            : '自定义 IMAP'}
                </span>
              </button>
            );
          })}
        </div>

        {/* Region Switcher for NetEase Enterprise Mail */}
        {selectedId === 'qiye163' && (
          <div className="flex items-center gap-2 p-1 rounded-xl" style={{ background: 'var(--bg-app)' }}>
            <button
              type="button"
              onClick={() => applyQiye163Region('default')}
              className="flex-1 py-1.5 px-3 rounded-lg text-xs font-semibold transition-colors cursor-pointer"
              style={{
                background: qiyeRegion === 'default' ? 'var(--bg-surface)' : 'transparent',
                color: qiyeRegion === 'default' ? 'var(--accent)' : 'var(--text-secondary)',
                boxShadow: qiyeRegion === 'default' ? '0 1px 3px rgba(0,0,0,0.1)' : 'none',
              }}
            >
              华北 / 通用节点 (qiye.163.com)
            </button>
            <button
              type="button"
              onClick={() => applyQiye163Region('hz')}
              className="flex-1 py-1.5 px-3 rounded-lg text-xs font-semibold transition-colors cursor-pointer"
              style={{
                background: qiyeRegion === 'hz' ? 'var(--bg-surface)' : 'transparent',
                color: qiyeRegion === 'hz' ? 'var(--accent)' : 'var(--text-secondary)',
                boxShadow: qiyeRegion === 'hz' ? '0 1px 3px rgba(0,0,0,0.1)' : 'none',
              }}
            >
              华东 / 杭州节点 (hz.qiye.163.com)
            </button>
          </div>
        )}

        {/* Auth Method Toggle when provider supports both OAuth2 and App Password */}
        {isOAuthProvider && (
          <div className="flex items-center gap-2 p-1 rounded-xl" style={{ background: 'var(--bg-app)' }}>
            <button
              type="button"
              onClick={() => {
                setAuthMethod('oauth2');
                setStatusMsg(null);
              }}
              className="flex-1 py-2 px-3 rounded-lg text-xs font-semibold transition-colors cursor-pointer flex items-center justify-center gap-1.5"
              style={{
                background: authMethod === 'oauth2' ? 'var(--bg-surface)' : 'transparent',
                color: authMethod === 'oauth2' ? 'var(--accent)' : 'var(--text-secondary)',
                boxShadow: authMethod === 'oauth2' ? '0 1px 3px rgba(0,0,0,0.1)' : 'none',
              }}
            >
              <ShieldCheck size={14} />
              <span>OAuth 2.0 一键授权（推荐）</span>
            </button>
            <button
              type="button"
              onClick={() => {
                setAuthMethod('password');
                setStatusMsg(null);
              }}
              className="flex-1 py-2 px-3 rounded-lg text-xs font-semibold transition-colors cursor-pointer flex items-center justify-center gap-1.5"
              style={{
                background: authMethod === 'password' ? 'var(--bg-surface)' : 'transparent',
                color: authMethod === 'password' ? 'var(--accent)' : 'var(--text-secondary)',
                boxShadow: authMethod === 'password' ? '0 1px 3px rgba(0,0,0,0.1)' : 'none',
              }}
            >
              <KeyRound size={14} />
              <span>应用专用密码 / IMAP</span>
            </button>
          </div>
        )}

        {/* OAuth 2.0 Mode */}
        {authMethod === 'oauth2' && isOAuthProvider ? (
          <div
            className="p-4 rounded-xl border space-y-3"
            style={{ background: 'var(--bg-app)', borderColor: 'var(--border-subtle)' }}
          >
            <div className="flex items-center justify-between gap-2">
              <div className="text-sm font-semibold">
                {selectedId === 'outlook' ? '连接 Microsoft / Outlook 账号' : '连接 Google / Gmail 账号'}
              </div>
              <span
                className="text-[11px] px-2 py-0.5 rounded-full font-medium"
                style={{
                  background: oauthReady ? 'rgba(22,163,74,0.15)' : 'rgba(245,158,11,0.15)',
                  color: oauthReady ? 'var(--success)' : 'var(--warning)',
                }}
              >
                {oauthReady ? 'OAuth 应用已配置' : '待配置 OAuth Client ID'}
              </span>
            </div>

            <p className="text-xs leading-relaxed" style={{ color: 'var(--text-secondary)' }}>
              授权后 WebMail 将自动获取并加密保存 Refresh Token，通过标准 XOAUTH2 协议安全收发 IMAP / SMTP 邮件，无需保存账号密码。
            </p>

            {!oauthReady && (
              <div
                className="p-3 rounded-lg border text-xs space-y-2"
                style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-subtle)' }}
              >
                <div style={{ color: 'var(--text-secondary)' }}>
                  请先在「系统设置 → OAuth 2.0 配置」填入您的{' '}
                  <strong>{selectedId === 'outlook' ? 'Microsoft Azure Client ID' : 'Google OAuth Client ID 与 Secret'}</strong>。
                </div>
                <button
                  type="button"
                  onClick={() => {
                    onClose();
                    onOpenSettings();
                  }}
                  className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg text-xs font-semibold text-white cursor-pointer"
                  style={{ background: 'var(--accent)' }}
                >
                  <Settings size={13} />
                  <span>前往配置 OAuth 2.0</span>
                </button>
              </div>
            )}

            <button
              type="button"
              disabled={!oauthReady || saving}
              onClick={handleOAuthConnect}
              className="w-full py-2.5 px-4 rounded-xl text-sm font-semibold text-white transition-opacity cursor-pointer disabled:opacity-50 flex items-center justify-center gap-2"
              style={{ background: activePreset?.color || 'var(--accent)' }}
            >
              {saving && <Loader2 size={15} className="animate-spin" />}
              <span>
                {selectedId === 'outlook' ? '使用 Microsoft 账号登录授权' : '使用 Google 账号登录授权'}
              </span>
            </button>
          </div>
        ) : (
          /* Password / App Password Form */
          <form onSubmit={handleSave} className="space-y-3.5">
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
              <div>
                <label className="block text-xs font-medium mb-1" style={{ color: 'var(--text-secondary)' }}>
                  邮箱地址 *
                </label>
                <input
                  type="email"
                  required
                  value={email}
                  onChange={(e) => setEmail(e.target.value)}
                  placeholder={
                    selectedId === 'qq'
                      ? '123456@qq.com'
                      : selectedId === '163'
                        ? 'name@163.com'
                        : selectedId === 'gmail'
                          ? 'name@gmail.com'
                          : 'user@example.com'
                  }
                  className="w-full px-3 py-2 text-sm rounded-lg border outline-none focus:ring-2 focus:ring-blue-500/35"
                  style={{
                    background: 'var(--bg-app)',
                    borderColor: 'var(--border-strong)',
                    color: 'var(--text-primary)',
                  }}
                />
              </div>

              <div>
                <label className="block text-xs font-medium mb-1" style={{ color: 'var(--text-secondary)' }}>
                  显示名称（可选）
                </label>
                <input
                  type="text"
                  value={displayName}
                  onChange={(e) => setDisplayName(e.target.value)}
                  placeholder="例如：我的 QQ 邮箱 / 工作邮箱"
                  className="w-full px-3 py-2 text-sm rounded-lg border outline-none"
                  style={{
                    background: 'var(--bg-app)',
                    borderColor: 'var(--border-strong)',
                    color: 'var(--text-primary)',
                  }}
                />
              </div>
            </div>

            <div>
              <label className="block text-xs font-medium mb-1" style={{ color: 'var(--text-secondary)' }}>
                {selectedId === 'qq' || selectedId === '163'
                  ? '16 位 IMAP/SMTP 授权码 *'
                  : selectedId === 'gmail'
                    ? '16 位 Google 应用专用密码 (App Password) *'
                    : '密码 / 授权码 *'}
              </label>
              <input
                type="password"
                required
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                placeholder={
                  selectedId === 'qq' || selectedId === '163'
                    ? '请输入邮箱网页端生成的授权码（非登录密码）'
                    : '请输入密码或应用专用密码'
                }
                className="w-full px-3 py-2 text-sm rounded-lg border outline-none focus:ring-2 focus:ring-blue-500/35"
                style={{
                  background: 'var(--bg-app)',
                  borderColor: 'var(--border-strong)',
                  color: 'var(--text-primary)',
                }}
              />
            </div>

            {/* Collapsible Advanced Server Settings */}
            <div>
              <button
                type="button"
                onClick={() => setShowAdvanced((v) => !v)}
                className="inline-flex items-center gap-1 text-xs font-medium cursor-pointer"
                style={{ color: 'var(--text-secondary)' }}
              >
                {showAdvanced ? <ChevronDown size={14} /> : <ChevronRight size={14} />}
                <span>高级服务器设置 (IMAP: {imapHost || '未设置'}:{imapPort} / SMTP: {smtpHost || '未设置'}:{smtpPort})</span>
              </button>

              {showAdvanced && (
                <div
                  className="mt-2 p-3.5 rounded-xl border grid grid-cols-1 sm:grid-cols-3 gap-2.5 text-xs"
                  style={{ background: 'var(--bg-app)', borderColor: 'var(--border-subtle)' }}
                >
                  <div className="sm:col-span-2">
                    <label className="block mb-1" style={{ color: 'var(--text-muted)' }}>IMAP 主机</label>
                    <input
                      value={imapHost}
                      onChange={(e) => setImapHost(e.target.value)}
                      className="w-full px-2.5 py-1.5 rounded border"
                      style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
                    />
                  </div>
                  <div className="grid grid-cols-2 gap-1.5">
                    <div>
                      <label className="block mb-1" style={{ color: 'var(--text-muted)' }}>端口</label>
                      <input
                        type="number"
                        value={imapPort}
                        onChange={(e) => setImapPort(Number(e.target.value))}
                        className="w-full px-2 py-1.5 rounded border"
                        style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
                      />
                    </div>
                    <div>
                      <label className="block mb-1" style={{ color: 'var(--text-muted)' }}>加密</label>
                      <select
                        value={imapSecurity}
                        onChange={(e) => setImapSecurity(e.target.value as SecurityMode)}
                        className="w-full px-1.5 py-1.5 rounded border"
                        style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
                      >
                        <option value="tls">SSL/TLS</option>
                        <option value="starttls">STARTTLS</option>
                      </select>
                    </div>
                  </div>

                  <div className="sm:col-span-2">
                    <label className="block mb-1" style={{ color: 'var(--text-muted)' }}>SMTP 主机</label>
                    <input
                      value={smtpHost}
                      onChange={(e) => setSmtpHost(e.target.value)}
                      className="w-full px-2.5 py-1.5 rounded border"
                      style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
                    />
                  </div>
                  <div className="grid grid-cols-2 gap-1.5">
                    <div>
                      <label className="block mb-1" style={{ color: 'var(--text-muted)' }}>端口</label>
                      <input
                        type="number"
                        value={smtpPort}
                        onChange={(e) => setSmtpPort(Number(e.target.value))}
                        className="w-full px-2 py-1.5 rounded border"
                        style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
                      />
                    </div>
                    <div>
                      <label className="block mb-1" style={{ color: 'var(--text-muted)' }}>加密</label>
                      <select
                        value={smtpSecurity}
                        onChange={(e) => setSmtpSecurity(e.target.value as SecurityMode)}
                        className="w-full px-1.5 py-1.5 rounded border"
                        style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
                      >
                        <option value="tls">SSL/TLS</option>
                        <option value="starttls">STARTTLS</option>
                      </select>
                    </div>
                  </div>

                  <div className="sm:col-span-3">
                    <label className="block mb-1" style={{ color: 'var(--text-muted)' }}>
                      CardDAV 远程通讯录地址（知名邮箱与企业邮已自动预填默认值，可按需修改）
                    </label>
                    <input
                      value={carddavUrl}
                      onChange={(e) => setCarddavUrl(e.target.value)}
                      placeholder="留空自动识别（如 https://contacts.qiye.163.com/、https://dav.exmail.qq.com/carddav/、https://dav.qq.com/）"
                      className="w-full px-2.5 py-1.5 rounded border"
                      style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
                    />
                  </div>

                  <label className="sm:col-span-3 flex items-center gap-2 pt-1 cursor-pointer">
                    <input
                      type="checkbox"
                      checked={requiresImapId}
                      onChange={(e) => setRequiresImapId(e.target.checked)}
                    />
                    <span>发送 RFC 2971 IMAP ID 握手（网易 163 / 126 邮箱必选）</span>
                  </label>
                </div>
              )}
            </div>

            <div className="flex items-center justify-end gap-2 pt-1">
              <button
                type="button"
                disabled={testing || saving}
                onClick={handleTest}
                className="px-4 py-2 rounded-lg text-xs font-medium border cursor-pointer hover:bg-black/5 dark:hover:bg-white/5 disabled:opacity-60"
                style={{ borderColor: 'var(--border-strong)', color: 'var(--text-primary)' }}
              >
                {testing ? '正在验证连接…' : '测试连接'}
              </button>
              <button
                type="submit"
                disabled={saving || testing}
                className="inline-flex items-center gap-1.5 px-5 py-2 rounded-lg text-xs font-semibold text-white cursor-pointer disabled:opacity-60"
                style={{ background: 'var(--accent)' }}
              >
                {saving && <Loader2 size={14} className="animate-spin" />}
                <span>{saving ? '验证并保存中…' : '添加并同步邮箱'}</span>
              </button>
            </div>
          </form>
        )}

        {/* Status Feedback */}
        {statusMsg && (
          <div
            className={`text-xs px-3.5 py-2.5 rounded-lg border flex items-center gap-2 ${
              statusMsg.type === 'ok'
                ? 'bg-emerald-500/10 text-emerald-600 dark:text-emerald-400 border-emerald-500/25'
                : 'bg-red-500/10 text-red-500 border-red-500/25'
            }`}
          >
            {statusMsg.type === 'ok' && <CheckCircle2 size={15} className="shrink-0" />}
            <span>{statusMsg.text}</span>
          </div>
        )}

        {/* Provider Setup Guide */}
        {activePreset && (
          <div
            className="p-3.5 rounded-xl border text-xs space-y-1.5"
            style={{ background: 'var(--bg-app)', borderColor: 'var(--border-subtle)' }}
          >
            <div className="flex items-center justify-between gap-2">
              <span className="font-semibold" style={{ color: 'var(--text-primary)' }}>
                {activePreset.guideTitle}
              </span>
              {activePreset.helpUrl && (
                <a
                  href={activePreset.helpUrl}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="inline-flex items-center gap-1 font-medium hover:underline"
                  style={{ color: 'var(--accent)' }}
                >
                  <span>打开官方设置</span>
                  <ExternalLink size={12} />
                </a>
              )}
            </div>
            <ol className="list-decimal pl-4 space-y-1 leading-relaxed" style={{ color: 'var(--text-secondary)' }}>
              {activePreset.guideSteps.map((step, i) => (
                <li key={i}>{step}</li>
              ))}
            </ol>
          </div>
        )}
      </div>
    </ModalDialog>
  );
};
