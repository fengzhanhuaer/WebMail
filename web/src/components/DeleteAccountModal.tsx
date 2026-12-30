import React, { useEffect, useState } from 'react';
import { AlertTriangle, Loader2, Trash2 } from 'lucide-react';
import type { Account } from '../types/mail';
import { ModalDialog } from './ModalDialog';

interface DeleteAccountModalProps {
  account: Account | null;
  onClose: () => void;
  onConfirmDelete: (account: Account) => Promise<void>;
}

/**
 * Two-step confirmation modal for removing an email account and its local sharded databases.
 * Step 1: Review impact and confirm intent.
 * Step 2: Type the exact email address to unlock final deletion.
 */
export const DeleteAccountModal: React.FC<DeleteAccountModalProps> = ({
  account,
  onClose,
  onConfirmDelete,
}) => {
  const [step, setStep] = useState<1 | 2>(1);
  const [typedEmail, setTypedEmail] = useState('');
  const [deleting, setDeleting] = useState(false);

  useEffect(() => {
    if (account) {
      setStep(1);
      setTypedEmail('');
      setDeleting(false);
    }
  }, [account]);

  if (!account) return null;

  const emailMatches = typedEmail.trim().toLowerCase() === account.email.trim().toLowerCase();

  const handleFinalDelete = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!emailMatches || deleting) return;
    setDeleting(true);
    try {
      await onConfirmDelete(account);
      onClose();
    } finally {
      setDeleting(false);
    }
  };

  return (
    <ModalDialog
      open={Boolean(account)}
      onClose={onClose}
      title={step === 1 ? '移除邮箱账号（第 1/2 步确认）' : '最终确认移除（第 2/2 步）'}
      subtitle="此操作将删除该账号在本地的独立邮件分库与附件缓存，无法撤销"
      widthClass="w-[min(480px,94vw)]"
    >
      <div className="p-5 space-y-4">
        <div
          className="p-3.5 rounded-xl border flex items-start gap-3 text-xs"
          style={{
            background: 'rgba(239, 68, 68, 0.08)',
            borderColor: 'rgba(239, 68, 68, 0.3)',
          }}
        >
          <AlertTriangle size={18} className="text-red-500 shrink-0 mt-0.5" />
          <div className="space-y-1">
            <div className="font-semibold text-sm text-red-500">
              即将移除：{account.displayName}（{account.email}）
            </div>
            <p className="leading-relaxed" style={{ color: 'var(--text-secondary)' }}>
              本地缓存的邮件数据库（含所有分库与附件）将被彻底清除，但<strong>不会删除远程邮箱服务器上的邮件</strong>。
            </p>
          </div>
        </div>

        {step === 1 ? (
          <div className="flex items-center justify-end gap-2 pt-1">
            <button
              type="button"
              onClick={onClose}
              className="px-4 py-2 rounded-lg text-xs font-medium border cursor-pointer hover:bg-black/5 dark:hover:bg-white/5"
              style={{ borderColor: 'var(--border-strong)', color: 'var(--text-secondary)' }}
            >
              取消
            </button>
            <button
              type="button"
              onClick={() => setStep(2)}
              className="px-4 py-2 rounded-lg text-xs font-semibold text-white bg-red-600 hover:bg-red-700 cursor-pointer"
            >
              我已了解，进入二次确认
            </button>
          </div>
        ) : (
          <form onSubmit={handleFinalDelete} className="space-y-3.5">
            <div>
              <label className="block text-xs font-medium mb-1.5" style={{ color: 'var(--text-secondary)' }}>
                请输入完整邮箱地址 <code className="text-red-500 font-semibold select-all">{account.email}</code> 以确认移除：
              </label>
              <input
                type="text"
                autoFocus
                value={typedEmail}
                onChange={(e) => setTypedEmail(e.target.value)}
                placeholder={account.email}
                className="w-full px-3 py-2 text-sm rounded-lg border outline-none focus:ring-2 focus:ring-red-500/40"
                style={{
                  background: 'var(--bg-app)',
                  borderColor: emailMatches ? '#dc2626' : 'var(--border-strong)',
                  color: 'var(--text-primary)',
                }}
              />
            </div>

            <div className="flex items-center justify-between gap-2 pt-1">
              <button
                type="button"
                disabled={deleting}
                onClick={() => setStep(1)}
                className="px-3.5 py-2 rounded-lg text-xs font-medium cursor-pointer hover:bg-black/5 dark:hover:bg-white/5"
                style={{ color: 'var(--text-secondary)' }}
              >
                返回上一步
              </button>
              <div className="flex items-center gap-2">
                <button
                  type="button"
                  disabled={deleting}
                  onClick={onClose}
                  className="px-4 py-2 rounded-lg text-xs font-medium border cursor-pointer hover:bg-black/5 dark:hover:bg-white/5"
                  style={{ borderColor: 'var(--border-strong)', color: 'var(--text-secondary)' }}
                >
                  取消
                </button>
                <button
                  type="submit"
                  disabled={!emailMatches || deleting}
                  className="inline-flex items-center gap-1.5 px-4 py-2 rounded-lg text-xs font-semibold text-white bg-red-600 hover:bg-red-700 cursor-pointer disabled:opacity-45 disabled:cursor-not-allowed"
                >
                  {deleting ? <Loader2 size={14} className="animate-spin" /> : <Trash2 size={14} />}
                  <span>{deleting ? '正在移除…' : '确认永久移除'}</span>
                </button>
              </div>
            </div>
          </form>
        )}
      </div>
    </ModalDialog>
  );
};
