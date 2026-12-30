import React, { useCallback, useEffect, useState } from 'react';
import { Check, Copy, RefreshCw, Trash2 } from 'lucide-react';
import type { LogEntry } from '../types/mail';
import { api } from '../lib/api';
import { ModalDialog } from './ModalDialog';

interface LogsModalProps {
  open: boolean;
  onClose: () => void;
}

const LEVELS = [
  { id: 'all', label: '全部级别' },
  { id: 'error', label: '仅错误' },
  { id: 'warn', label: '警告' },
  { id: 'info', label: '信息' },
];

const CATEGORIES = [
  { id: 'all', label: '全部分类' },
  { id: 'oauth', label: 'OAuth 授权' },
  { id: 'sync', label: '后台同步' },
  { id: 'imap', label: 'IMAP 连接' },
  { id: 'smtp', label: 'SMTP 发信' },
  { id: 'system', label: '系统' },
];

export const LogsModal: React.FC<LogsModalProps> = ({ open, onClose }) => {
  const [logs, setLogs] = useState<LogEntry[]>([]);
  const [level, setLevel] = useState('all');
  const [category, setCategory] = useState('all');
  const [loading, setLoading] = useState(false);
  const [autoRefresh, setAutoRefresh] = useState(true);
  const [copied, setCopied] = useState(false);

  const loadLogs = useCallback(async () => {
    setLoading(true);
    try {
      const res = await api.listLogs({ level, category, limit: 300 });
      setLogs(res.logs || []);
    } catch {
      // ignore
    } finally {
      setLoading(false);
    }
  }, [level, category]);

  useEffect(() => {
    if (!open) return;
    loadLogs();
  }, [open, loadLogs]);

  useEffect(() => {
    if (!open || !autoRefresh) return;
    const timer = setInterval(loadLogs, 3000);
    return () => clearInterval(timer);
  }, [open, autoRefresh, loadLogs]);

  const handleCopyAll = async () => {
    const text = logs
      .map((l) => `${l.timestamp} [${l.level.toUpperCase()}] [${l.category}] ${l.message}${l.detail ? ' | ' + l.detail : ''}`)
      .join('\n');
    try {
      await navigator.clipboard.writeText(text || '(暂无日志)');
      setCopied(true);
      setTimeout(() => setCopied(false), 1800);
    } catch {
      // ignore
    }
  };

  const handleClear = async () => {
    await api.clearLogs();
    loadLogs();
  };

  return (
    <ModalDialog
      open={open}
      onClose={onClose}
      title="运行日志"
      subtitle="实时查看 OAuth 授权、IMAP/SMTP 连接与同步错误详情（同时持久化在 /data/webmail.log）"
      widthClass="w-[min(860px,96vw)]"
    >
      <div className="flex flex-col h-[70vh]">
        {/* Filter & Action Toolbar */}
        <div
          className="px-4 py-2.5 border-b flex items-center justify-between gap-2 flex-wrap shrink-0"
          style={{ borderColor: 'var(--border-subtle)', background: 'var(--bg-app)' }}
        >
          <div className="flex items-center gap-2 flex-wrap">
            <select
              value={level}
              onChange={(e) => setLevel(e.target.value)}
              className="text-xs px-2.5 py-1.5 rounded-lg border outline-none"
              style={{
                background: 'var(--bg-surface)',
                borderColor: 'var(--border-strong)',
                color: 'var(--text-primary)',
              }}
            >
              {LEVELS.map((l) => (
                <option key={l.id} value={l.id}>
                  {l.label}
                </option>
              ))}
            </select>

            <select
              value={category}
              onChange={(e) => setCategory(e.target.value)}
              className="text-xs px-2.5 py-1.5 rounded-lg border outline-none"
              style={{
                background: 'var(--bg-surface)',
                borderColor: 'var(--border-strong)',
                color: 'var(--text-primary)',
              }}
            >
              {CATEGORIES.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.label}
                </option>
              ))}
            </select>

            <label className="inline-flex items-center gap-1.5 text-xs cursor-pointer select-none" style={{ color: 'var(--text-secondary)' }}>
              <input
                type="checkbox"
                checked={autoRefresh}
                onChange={(e) => setAutoRefresh(e.target.checked)}
              />
              <span>自动刷新</span>
            </label>
          </div>

          <div className="flex items-center gap-1.5">
            <button
              type="button"
              onClick={loadLogs}
              className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg text-xs border cursor-pointer hover:bg-black/5 dark:hover:bg-white/5"
              style={{ borderColor: 'var(--border-strong)', color: 'var(--text-primary)' }}
            >
              <RefreshCw size={13} className={loading ? 'animate-spin' : ''} />
              <span>刷新</span>
            </button>
            <button
              type="button"
              onClick={handleCopyAll}
              className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg text-xs border cursor-pointer hover:bg-black/5 dark:hover:bg-white/5"
              style={{ borderColor: 'var(--border-strong)', color: 'var(--text-primary)' }}
            >
              {copied ? <Check size={13} className="text-emerald-500" /> : <Copy size={13} />}
              <span>{copied ? '已复制' : '复制日志'}</span>
            </button>
            <button
              type="button"
              onClick={handleClear}
              className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg text-xs border border-red-500/30 text-red-500 cursor-pointer hover:bg-red-500/10"
            >
              <Trash2 size={13} />
              <span>清空</span>
            </button>
          </div>
        </div>

        {/* Log Entries List */}
        <div className="flex-1 overflow-y-auto p-3 space-y-2 font-mono text-xs select-text">
          {logs.length === 0 ? (
            <div className="py-12 text-center font-sans text-sm" style={{ color: 'var(--text-muted)' }}>
              暂无符合条件的运行日志
            </div>
          ) : (
            logs.map((entry) => {
              const isErr = entry.level === 'error';
              const isWarn = entry.level === 'warn';
              return (
                <div
                  key={entry.id}
                  className="p-2.5 rounded-lg border space-y-1"
                  style={{
                    background: isErr
                      ? 'rgba(239, 68, 68, 0.08)'
                      : isWarn
                        ? 'rgba(245, 158, 11, 0.08)'
                        : 'var(--bg-app)',
                    borderColor: isErr
                      ? 'rgba(239, 68, 68, 0.3)'
                      : isWarn
                        ? 'rgba(245, 158, 11, 0.3)'
                        : 'var(--border-subtle)',
                  }}
                >
                  <div className="flex items-center gap-2 flex-wrap">
                    <span style={{ color: 'var(--text-muted)' }}>{entry.timestamp}</span>
                    <span
                      className="px-1.5 py-0.5 rounded text-[10px] font-bold uppercase"
                      style={{
                        background: isErr
                          ? 'rgba(239,68,68,0.18)'
                          : isWarn
                            ? 'rgba(245,158,11,0.18)'
                            : 'var(--accent-soft)',
                        color: isErr ? '#ef4444' : isWarn ? '#f59e0b' : 'var(--accent)',
                      }}
                    >
                      {entry.level}
                    </span>
                    <span
                      className="px-1.5 py-0.5 rounded text-[10px] font-semibold uppercase"
                      style={{ background: 'var(--border-subtle)', color: 'var(--text-secondary)' }}
                    >
                      {entry.category}
                    </span>
                    <span className="font-sans font-medium break-all" style={{ color: 'var(--text-primary)' }}>
                      {entry.message}
                    </span>
                  </div>
                  {entry.detail && (
                    <pre
                      className="whitespace-pre-wrap break-all text-[11px] pl-2 border-l-2 m-0 pt-0.5"
                      style={{
                        borderColor: isErr ? '#ef4444' : 'var(--border-strong)',
                        color: isErr ? '#ef4444' : 'var(--text-secondary)',
                      }}
                    >
                      {entry.detail}
                    </pre>
                  )}
                </div>
              );
            })
          )}
        </div>
      </div>
    </ModalDialog>
  );
};
