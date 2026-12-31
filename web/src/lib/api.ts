import type {
  Account,
  AccountStatsResponse,
  Contact,
  Draft,
  LogEntry,
  MessageDetail,
  MessageSummary,
  ProviderPreset,
  RemoteContactSyncResult,
  RemoteImageRuleKind,
  RemoteImageWhitelistResponse,
  SettingsData,
  SystemStats,
  UnifiedCounts,
} from '../types/mail';

class ApiError extends Error {
  status: number;
  constructor(status: number, message: string) {
    super(message);
    this.status = status;
  }
}

async function request<T>(url: string, init?: RequestInit & { timeoutMs?: number }): Promise<T> {
  const { timeoutMs, ...fetchInit } = init || {};
  const controller = timeoutMs ? new AbortController() : null;
  const timer = controller && timeoutMs ? window.setTimeout(() => controller.abort(), timeoutMs) : null;

  let res: Response;
  try {
    res = await fetch(url, {
      credentials: 'same-origin',
      ...fetchInit,
      signal: controller ? controller.signal : fetchInit.signal,
      headers: {
        ...(fetchInit?.body instanceof FormData ? {} : { 'Content-Type': 'application/json' }),
        ...(fetchInit?.headers ?? {}),
      },
    });
  } catch (err: any) {
    if (err?.name === 'AbortError') {
      throw new ApiError(408, '请求超时（服务器连接邮箱响应过慢，请查看运行日志或检查网络/授权码）');
    }
    throw err;
  } finally {
    if (timer !== null) window.clearTimeout(timer);
  }

  const text = await res.text();
  let data: any = {};
  try {
    data = text ? JSON.parse(text) : {};
  } catch {
    data = { error: text };
  }

  if (!res.ok) {
    throw new ApiError(res.status, data?.error || `请求失败 (${res.status})`);
  }
  return data as T;
}

export const api = {
  // Auth
  authStatus: () => request<{ authenticated: boolean; username?: string }>('/api/auth/status'),
  authLogin: (username: string, password: string) =>
    request<{ ok: boolean; username: string }>('/api/auth/login', {
      method: 'POST',
      body: JSON.stringify({ username, password }),
    }),
  authLogout: () => request<{ ok: boolean }>('/api/auth/logout', { method: 'POST' }),
  changePassword: (currentPassword: string, newPassword: string, newUsername?: string) =>
    request<{ ok: boolean }>('/api/auth/password', {
      method: 'POST',
      body: JSON.stringify({ currentPassword, newPassword, newUsername }),
    }),

  // Providers & Settings
  getProviders: () =>
    request<{
      presets: ProviderPreset[];
      oauthStatus: Record<string, { configured: boolean; redirectUri: string }>;
    }>('/api/providers'),
  getSettings: () => request<SettingsData>('/api/settings'),
  updateSettings: (payload: any) =>
    request<SettingsData>('/api/settings', { method: 'PUT', body: JSON.stringify(payload) }),

  // Accounts & OAuth
  listAccounts: () => request<{ accounts: Account[] }>('/api/accounts'),
  testAccount: (payload: any) =>
    request<{ ok: boolean; message: string }>('/api/accounts/test', {
      method: 'POST',
      body: JSON.stringify(payload),
      timeoutMs: 40000,
    }),
  createAccount: (payload: any) =>
    request<{ account: Account }>('/api/accounts', {
      method: 'POST',
      body: JSON.stringify(payload),
      timeoutMs: 40000,
    }),
  getAccountStats: (id: string) => request<AccountStatsResponse>(`/api/accounts/${id}/stats`),
  getAccountPassword: (id: string) =>
    request<{ password: string }>(`/api/accounts/${id}/password`, { method: 'POST' }),
  testExistingAccount: (id: string, payload?: any) =>
    request<{ ok: boolean; message: string }>(`/api/accounts/${id}/test`, {
      method: 'POST',
      body: JSON.stringify(payload || {}),
      timeoutMs: 40000,
    }),
  updateAccount: (id: string, payload: any) =>
    request<{ account: Account }>(`/api/accounts/${id}`, { method: 'PUT', body: JSON.stringify(payload) }),
  reorderAccounts: (accountIds: string[]) =>
    request<{ ok: boolean }>('/api/accounts/reorder', {
      method: 'PUT',
      body: JSON.stringify({ accountIds }),
    }),
  deleteAccount: (id: string) => request<{ ok: boolean }>(`/api/accounts/${id}`, { method: 'DELETE' }),
  syncAccount: (id: string) => request<{ ok: boolean; started: boolean }>(`/api/accounts/${id}/sync`, { method: 'POST' }),
  syncAll: () => request<{ ok: boolean }>('/api/sync', { method: 'POST' }),
  startOAuth: (provider: string, accountId?: string) =>
    request<{ authUrl: string }>(
      `/api/oauth/${provider}/start${accountId ? `?accountId=${encodeURIComponent(accountId)}` : ''}`
    ),
  testOAuth: (provider: string, payload?: { tenantId?: string }) =>
    request<{
      provider: string;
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
    }>(`/api/oauth/${provider}/test`, {
      method: 'POST',
      body: JSON.stringify(payload || {}),
    }),

  // Folders & Messages
  getFolderSummary: () => request<{ unified: UnifiedCounts }>('/api/folders/summary'),
  listMessages: (params: {
    view?: string;
    folderId?: string;
    accountId?: string;
    q?: string;
    filter?: string;
    limit?: number;
    offset?: number;
  }) => {
    const usp = new URLSearchParams();
    if (params.view) usp.set('view', params.view);
    if (params.folderId) usp.set('folderId', params.folderId);
    if (params.accountId) usp.set('accountId', params.accountId);
    if (params.q) usp.set('q', params.q);
    if (params.filter && params.filter !== 'all') usp.set('filter', params.filter);
    if (params.limit) usp.set('limit', String(params.limit));
    if (params.offset) usp.set('offset', String(params.offset));
    return request<{ messages: MessageSummary[]; total: number }>(`/api/messages?${usp.toString()}`);
  },
  getMessage: (id: string, markRead = true) =>
    request<{ message: MessageDetail; cachedRemoteImages?: Record<string, string> }>(
      `/api/messages/${id}?markRead=${markRead ? '1' : '0'}`
    ),
  updateFlags: (id: string, flags: { isSeen?: boolean; isFlagged?: boolean }) =>
    request<{ ok: boolean }>(`/api/messages/${id}/flags`, {
      method: 'PATCH',
      body: JSON.stringify(flags),
    }),
  markAllRead: (scope: { view?: string; accountId?: string; folderId?: string }) =>
    request<{ ok: boolean; updated: number }>('/api/messages/mark-all-read', {
      method: 'POST',
      body: JSON.stringify(scope),
    }),
  moveMessage: (id: string, targetFolderId: string) =>
    request<{ ok: boolean }>(`/api/messages/${id}/move`, {
      method: 'POST',
      body: JSON.stringify({ targetFolderId }),
    }),
  markJunk: (id: string, isJunk: boolean) =>
    request<{ ok: boolean; isJunk: boolean; folderId: string }>(`/api/messages/${id}/junk`, {
      method: 'POST',
      body: JSON.stringify({ isJunk }),
    }),
  deleteMessage: (id: string, permanent = false) =>
    request<{ ok: boolean }>(`/api/messages/${id}${permanent ? '?permanent=1' : ''}`, {
      method: 'DELETE',
    }),
  sendMessage: (formData: FormData) =>
    request<{ ok: boolean; message: string }>('/api/messages/send', {
      method: 'POST',
      body: formData,
    }),

  // Drafts
  listDrafts: (accountId?: string) =>
    request<{ drafts: Draft[] }>(`/api/drafts${accountId ? `?accountId=${encodeURIComponent(accountId)}` : ''}`),
  saveDraft: (payload: any) =>
    request<{ draft: Draft }>('/api/drafts', { method: 'POST', body: JSON.stringify(payload) }),
  deleteDraft: (id: string) => request<{ ok: boolean }>(`/api/drafts/${id}`, { method: 'DELETE' }),

  // Remote Image Whitelist & Local Cache
  getRemoteImageWhitelist: () => request<RemoteImageWhitelistResponse>('/api/remote-images/whitelist'),
  addRemoteImageWhitelist: (domains: string[], kind: RemoteImageRuleKind = 'domain') =>
    request<RemoteImageWhitelistResponse>('/api/remote-images/whitelist', {
      method: 'POST',
      body: JSON.stringify({ domains, kind }),
    }),
  removeRemoteImageWhitelist: (domain: string, kind: RemoteImageRuleKind = 'domain') =>
    request<RemoteImageWhitelistResponse>(
      `/api/remote-images/whitelist?domain=${encodeURIComponent(domain)}&kind=${encodeURIComponent(kind)}`,
      { method: 'DELETE' }
    ),
  cacheRemoteImages: (payload: { accountId: string; urls: string[]; senderEmail?: string; allowOnce?: boolean }) =>
    request<{ resolved: Record<string, string>; blocked: string[]; failed: string[] }>('/api/remote-images/cache', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  clearRemoteImageCache: (accountId?: string) =>
    request<{ ok: boolean; deletedCount: number; freedBytes: number; cache: { count: number; totalBytes: number } }>(
      `/api/remote-images/cache${accountId ? `?accountId=${encodeURIComponent(accountId)}` : ''}`,
      { method: 'DELETE' }
    ),

  // Contacts / Address Book
  listContacts: (params?: { q?: string; group?: string }) => {
    const usp = new URLSearchParams();
    if (params?.q) usp.set('q', params.q);
    if (params?.group) usp.set('group', params.group);
    const qs = usp.toString();
    return request<{ contacts: Contact[]; groups: string[] }>(`/api/contacts${qs ? `?${qs}` : ''}`);
  },
  createContact: (payload: { name: string; email: string; groupName?: string; notes?: string }) =>
    request<{ contact: Contact }>('/api/contacts', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  updateContact: (id: string, payload: { name: string; email: string; groupName?: string; notes?: string }) =>
    request<{ contact: Contact }>(`/api/contacts/${id}`, {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),
  deleteContact: (id: string) => request<{ ok: boolean }>(`/api/contacts/${id}`, { method: 'DELETE' }),
  importContactsFromMail: () =>
    request<{ ok: boolean; imported: number; scanned: number; contacts: Contact[]; groups: string[] }>(
      '/api/contacts/import-from-mail',
      { method: 'POST' }
    ),
  syncRemoteContacts: (accountId?: string) =>
    request<{
      ok: boolean;
      results: RemoteContactSyncResult[];
      totalFetched: number;
      totalAdded: number;
      totalUpdated: number;
      contacts: Contact[];
      groups: string[];
    }>('/api/contacts/sync-remote', {
      method: 'POST',
      body: JSON.stringify(accountId ? { accountId } : {}),
    }),

  // Logs
  listLogs: (params?: { level?: string; category?: string; limit?: number }) => {
    const usp = new URLSearchParams();
    if (params?.level && params.level !== 'all') usp.set('level', params.level);
    if (params?.category && params.category !== 'all') usp.set('category', params.category);
    if (params?.limit) usp.set('limit', String(params.limit));
    const qs = usp.toString();
    return request<{ logs: LogEntry[] }>(`/api/logs${qs ? `?${qs}` : ''}`);
  },
  clearLogs: () => request<{ ok: boolean }>('/api/logs', { method: 'DELETE' }),

  // System Stats, Version & Self-Update
  getSystemStats: () => request<SystemStats>('/api/system/stats'),
  getVersion: () =>
    request<{
      version: string;
      commit: string;
      buildTime: string;
      goos: string;
      goarch: string;
      inDocker: boolean;
      targetPath: string;
      repo: string;
      supported: boolean;
    }>('/api/system/version'),
  checkUpdate: () =>
    request<{
      current: {
        version: string;
        commit: string;
        buildTime: string;
        goos: string;
        goarch: string;
        inDocker: boolean;
        targetPath: string;
        repo: string;
        supported: boolean;
      };
      latest: {
        version: string;
        commit: string;
        buildTime: string;
        notes: string;
      };
      updateAvailable: boolean;
      assetName: string;
    }>('/api/system/update/check', { method: 'POST' }),
  applyUpdate: () =>
    request<{
      ok: boolean;
      restarting: boolean;
      version: string;
      commit: string;
      message: string;
    }>('/api/system/update/apply', { method: 'POST' }),
};
