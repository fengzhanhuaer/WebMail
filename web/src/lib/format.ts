import type { Address } from '../types/mail';

export function formatListDate(iso: string): string {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  const now = new Date();
  const sameDay =
    d.getFullYear() === now.getFullYear() &&
    d.getMonth() === now.getMonth() &&
    d.getDate() === now.getDate();

  if (sameDay) {
    return d.toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit', hour12: false });
  }
  if (d.getFullYear() === now.getFullYear()) {
    return d.toLocaleDateString('zh-CN', { month: 'numeric', day: 'numeric' });
  }
  return d.toLocaleDateString('zh-CN', { year: 'numeric', month: 'numeric', day: 'numeric' });
}

export function formatFullDate(iso: string): string {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  return d.toLocaleString('zh-CN', {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hour12: false,
  });
}

export function formatBytes(bytes: number): string {
  if (!bytes || bytes < 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB'];
  let idx = 0;
  let val = bytes;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx++;
  }
  return `${val >= 10 || idx === 0 ? val.toFixed(0) : val.toFixed(1)} ${units[idx]}`;
}

export function formatAddress(addr: Address): string {
  if (!addr) return '';
  if (addr.name && addr.email) return `${addr.name} <${addr.email}>`;
  return addr.email || addr.name;
}

export function getInitials(name: string, email: string): string {
  const src = (name || email || '?').trim();
  const ch = Array.from(src)[0];
  return (ch || '?').toUpperCase();
}

export function providerLabel(provider: string): string {
  switch (provider) {
    case 'outlook':
      return 'Outlook';
    case 'gmail':
      return 'Gmail';
    case 'qq':
      return 'QQ 邮箱';
    case '163':
      return '163 邮箱';
    case 'qiye163':
      return '网易企业邮';
    default:
      return 'IMAP';
  }
}
