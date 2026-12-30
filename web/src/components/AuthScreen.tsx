import React, { useState } from 'react';
import { Lock, Mail, User } from 'lucide-react';
import { api } from '../lib/api';

interface AuthScreenProps {
  onAuthenticated: () => void;
}

export const AuthScreen: React.FC<AuthScreenProps> = ({ onAuthenticated }) => {
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [error, setError] = useState('');
  const [loading, setLoading] = useState(false);

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');

    if (!username.trim() || !password) {
      setError('请输入登录账号和密码');
      return;
    }

    setLoading(true);
    try {
      await api.authLogin(username.trim(), password);
      onAuthenticated();
    } catch (err: any) {
      setError(err.message || '账号或密码不正确');
    } finally {
      setLoading(false);
    }
  };

  return (
    <div
      className="min-h-screen flex items-center justify-center p-4"
      style={{
        background:
          'radial-gradient(circle at 20% 20%, rgba(11,110,243,0.14), transparent 45%), radial-gradient(circle at 80% 80%, rgba(14,165,233,0.12), transparent 45%), var(--bg-app)',
      }}
    >
      <div
        className="w-full max-w-md rounded-2xl p-8 border shadow-xl"
        style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-subtle)' }}
      >
        <div className="flex flex-col items-center text-center mb-7">
          <div
            className="w-14 h-14 rounded-2xl flex items-center justify-center text-white shadow-lg mb-4"
            style={{ background: 'linear-gradient(135deg, #0ea5e9, #2563eb)' }}
          >
            <Mail size={28} />
          </div>
          <h1 className="text-2xl font-bold tracking-tight">ThunderWeb</h1>
          <p className="text-sm mt-1.5" style={{ color: 'var(--text-secondary)' }}>
            请使用在 Docker Compose 中配置的账号密码登录
          </p>
        </div>

        <form onSubmit={handleSubmit} className="space-y-4">
          <div>
            <label className="block text-xs font-medium mb-1.5" style={{ color: 'var(--text-secondary)' }}>
              登录账号
            </label>
            <div className="relative">
              <User
                size={16}
                className="absolute left-3 top-1/2 -translate-y-1/2"
                style={{ color: 'var(--text-muted)' }}
              />
              <input
                type="text"
                autoFocus
                autoComplete="username"
                required
                value={username}
                onChange={(e) => setUsername(e.target.value)}
                placeholder="请输入账号（默认 admin）"
                className="w-full pl-9 pr-3 py-2.5 text-sm rounded-lg border outline-none focus:ring-2 focus:ring-blue-500/40"
                style={{
                  background: 'var(--bg-app)',
                  borderColor: 'var(--border-strong)',
                  color: 'var(--text-primary)',
                }}
              />
            </div>
          </div>

          <div>
            <label className="block text-xs font-medium mb-1.5" style={{ color: 'var(--text-secondary)' }}>
              登录密码
            </label>
            <div className="relative">
              <Lock
                size={16}
                className="absolute left-3 top-1/2 -translate-y-1/2"
                style={{ color: 'var(--text-muted)' }}
              />
              <input
                type="password"
                autoComplete="current-password"
                required
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                placeholder="请输入密码"
                className="w-full pl-9 pr-3 py-2.5 text-sm rounded-lg border outline-none focus:ring-2 focus:ring-blue-500/40"
                style={{
                  background: 'var(--bg-app)',
                  borderColor: 'var(--border-strong)',
                  color: 'var(--text-primary)',
                }}
              />
            </div>
          </div>

          {error && (
            <div className="text-xs px-3 py-2 rounded-lg bg-red-500/10 text-red-500 border border-red-500/20">
              {error}
            </div>
          )}

          <button
            type="submit"
            disabled={loading}
            className="w-full py-2.5 rounded-lg text-sm font-semibold text-white transition-opacity cursor-pointer disabled:opacity-60"
            style={{ background: 'var(--accent)' }}
          >
            {loading ? '正在登录…' : '登录邮箱工作台'}
          </button>
        </form>

        <div
          className="mt-6 pt-4 border-t text-xs flex items-center justify-center gap-4"
          style={{ borderColor: 'var(--border-subtle)', color: 'var(--text-muted)' }}
        >
          <span>Outlook</span>
          <span>·</span>
          <span>Gmail</span>
          <span>·</span>
          <span>QQ 邮箱</span>
          <span>·</span>
          <span>163 邮箱</span>
        </div>
      </div>
    </div>
  );
};
