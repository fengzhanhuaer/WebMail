export type AuthMethod = 'password' | 'oauth2';
export type SecurityMode = 'tls' | 'starttls';

export interface ProviderPreset {
  id: string;
  name: string;
  color: string;
  domains: string[];
  imapHost: string;
  imapPort: number;
  imapSecurity: SecurityMode;
  smtpHost: string;
  smtpPort: number;
  smtpSecurity: SecurityMode;
  carddavUrl?: string;
  authMethods: AuthMethod[];
  defaultAuth: AuthMethod;
  requiresImapId: boolean;
  guideTitle: string;
  guideSteps: string[];
  helpUrl: string;
}

export interface Folder {
  id: string;
  accountId: string;
  remoteName: string;
  displayName: string;
  role: 'inbox' | 'sent' | 'drafts' | 'trash' | 'junk' | 'archive' | 'all' | 'custom';
  delimiter: string;
  totalCount: number;
  unreadCount: number;
  sortOrder: number;
}

export interface ShardInfo {
  shardIndex: number;
  fileName: string;
  isActive: boolean;
  sizeBytes: number;
  messageCount: number;
  createdAt: string;
}

export interface Account {
  id: string;
  provider: string;
  displayName: string;
  email: string;
  color: string;
  authMethod: AuthMethod;
  imapHost: string;
  imapPort: number;
  imapSecurity: SecurityMode;
  smtpHost: string;
  smtpPort: number;
  smtpSecurity: SecurityMode;
  username: string;
  tokenExpiry?: string;
  requiresImapId: boolean;
  syncEnabled: boolean;
  dbDir?: string;
  carddavUrl?: string;
  defaultCarddavUrl?: string;
  lastSyncAt?: string;
  lastError: string;
  createdAt: string;
  syncing: boolean;
  folders: Folder[];
  shards?: ShardInfo[];
}

export interface AccountStatsResponse {
  account: Account;
  syncing: boolean;
  oauthSupported: boolean;
  oauthConfigured: boolean;
  hasRefreshToken: boolean;
  hasPassword?: boolean;
  defaultCarddavUrl?: string;
  storage: {
    dbDir: string;
    metaDbBytes: number;
    mailDbBytes: number;
    maxShardBytes: number;
    attachmentsCount: number;
    attachmentsBytes: number;
    remoteImagesCount: number;
    remoteImagesBytes: number;
    totalBytes: number;
    shards: ShardInfo[];
  };
  summary: {
    folderCount: number;
    totalMessages: number;
    unreadMessages: number;
    historySynced: boolean;
  };
}

export interface UnifiedCounts {
  inboxUnread: number;
  inboxTotal: number;
  starredTotal: number;
  sentTotal: number;
  draftsTotal: number;
  trashTotal: number;
  junkTotal: number;
  junkUnread: number;
}

export interface Address {
  name: string;
  email: string;
}

export interface Attachment {
  id: string;
  messageId: string;
  filename: string;
  contentType: string;
  contentId?: string;
  isInline: boolean;
  sizeBytes: number;
}

export interface MessageSummary {
  id: string;
  accountId: string;
  accountName: string;
  accountEmail: string;
  accountColor: string;
  provider: string;
  folderId: string;
  folderName: string;
  folderRole: string;
  uid: number;
  subject: string;
  fromName: string;
  fromEmail: string;
  to: Address[];
  snippet: string;
  date: string;
  sizeBytes: number;
  isSeen: boolean;
  isFlagged: boolean;
  isAnswered: boolean;
  isDraft: boolean;
  hasAttachments: boolean;
}

export interface MessageDetail extends MessageSummary {
  messageIdHeader: string;
  inReplyTo: string;
  referencesHeader: string;
  cc: Address[];
  bcc: Address[];
  replyTo: string;
  bodyText: string;
  bodyHtml: string;
  attachments: Attachment[];
}

export interface Draft {
  id: string;
  accountId: string;
  to: Address[];
  cc: Address[];
  bcc: Address[];
  subject: string;
  bodyHtml: string;
  bodyText: string;
  inReplyTo: string;
  referencesHeader: string;
  updatedAt: string;
}

export interface SettingsData {
  username: string;
  publicUrl: string;
  syncIntervalSeconds: number;
  oauth: {
    gmail: {
      clientId: string;
      hasSecret: boolean;
      redirectUri: string;
      configured: boolean;
    };
    outlook: {
      clientId: string;
      hasSecret: boolean;
      tenantId: string;
      redirectUri: string;
      configured: boolean;
    };
  };
}

export type ActiveSelection =
  | { kind: 'unified'; view: string; title: string }
  | { kind: 'folder'; accountId: string; folderId: string; title: string; accountEmail: string };

export interface ComposePrefill {
  draftId?: string;
  accountId?: string;
  to?: string;
  cc?: string;
  bcc?: string;
  subject?: string;
  bodyHtml?: string;
  inReplyTo?: string;
  referencesHeader?: string;
}

export interface LogEntry {
  id: number;
  timestamp: string;
  level: 'info' | 'warn' | 'error';
  category: string;
  message: string;
  detail?: string;
}

export type RemoteImageRuleKind = 'domain' | 'sender';

export interface RemoteImageRule {
  domain: string;
  kind: RemoteImageRuleKind;
  createdAt: string;
}

export interface RemoteImageCacheStats {
  count: number;
  totalBytes: number;
}

export interface RemoteImageWhitelistResponse {
  rules: RemoteImageRule[];
  cache: RemoteImageCacheStats;
}

export interface AccountStatsOverview {
  id: string;
  displayName: string;
  email: string;
  provider: string;
  color: string;
  syncEnabled: boolean;
  syncing: boolean;
  lastSyncAt?: string;
  lastError: string;
  folderCount: number;
  totalMessages: number;
  unreadMessages: number;
  historySynced: boolean;
  shardsCount: number;
  metaDbBytes: number;
  mailDbBytes: number;
  attachmentsCount: number;
  attachmentsBytes: number;
  remoteImagesCount: number;
  remoteImagesBytes: number;
  totalBytes: number;
}

export interface SystemStats {
  accountCount: number;
  syncingCount: number;
  totalFolders: number;
  totalMessages: number;
  unreadMessages: number;
  totalDrafts: number;
  contactsCount: number;
  whitelistRulesCount: number;
  totalShards: number;
  masterDbBytes: number;
  metaDbBytes: number;
  mailDbBytes: number;
  attachmentsCount: number;
  attachmentsBytes: number;
  remoteImagesCount: number;
  remoteImagesBytes: number;
  totalBytes: number;
  dataDir: string;
  accounts: AccountStatsOverview[];
}

export interface Contact {
  id: string;
  name: string;
  email: string;
  notes: string;
  groupName: string;
  source: 'manual' | 'collected' | 'remote';
  accountId?: string;
  sendCount: number;
  lastContactedAt?: string;
  createdAt: string;
  updatedAt: string;
}

export interface RemoteContactSyncResult {
  accountId: string;
  accountEmail: string;
  provider: string;
  protocol: 'google-people' | 'microsoft-graph' | 'carddav' | string;
  endpoint?: string;
  totalFetched: number;
  added: number;
  updated: number;
  ok: boolean;
  needsReauth?: boolean;
  message: string;
}
