package provider

import "strings"

// AuthMethod defines how an email account authenticates with IMAP/SMTP.
type AuthMethod string

const (
	AuthPassword AuthMethod = "password" // Password or Provider App Password (授权码)
	AuthOAuth2   AuthMethod = "oauth2"   // OAuth 2.0 XOAUTH2
)

// SecurityMode defines transport encryption for IMAP/SMTP.
type SecurityMode string

const (
	SecurityTLS      SecurityMode = "tls"      // Implicit TLS (993 / 465)
	SecurityStartTLS SecurityMode = "starttls" // Explicit STARTTLS (143 / 587)
)

// Preset describes a built-in email provider configuration.
type Preset struct {
	ID            string       `json:"id"`
	Name          string       `json:"name"`
	Color         string       `json:"color"`
	Domains       []string     `json:"domains"`
	IMAPHost      string       `json:"imapHost"`
	IMAPPort      int          `json:"imapPort"`
	IMAPSecurity  SecurityMode `json:"imapSecurity"`
	SMTPHost       string       `json:"smtpHost"`
	SMTPPort       int          `json:"smtpPort"`
	SMTPSecurity   SecurityMode `json:"smtpSecurity"`
	CardDAVURL     string       `json:"carddavUrl,omitempty"`
	AuthMethods    []AuthMethod `json:"authMethods"`
	DefaultAuth   AuthMethod   `json:"defaultAuth"`
	RequiresIMAPID bool        `json:"requiresImapId"` // Mandatory for 163/126 (RFC 2971 ID)
	GuideTitle    string       `json:"guideTitle"`
	GuideSteps    []string     `json:"guideSteps"`
	HelpURL       string       `json:"helpUrl"`
}

// Presets returns all supported built-in providers.
func Presets() []Preset {
	return []Preset{
		{
			ID:           "outlook",
			Name:         "Outlook / Microsoft 365",
			Color:        "#0078D4",
			Domains:      []string{"outlook.com", "hotmail.com", "live.com", "msn.com"},
			IMAPHost:     "outlook.office365.com",
			IMAPPort:     993,
			IMAPSecurity: SecurityTLS,
			SMTPHost:     "smtp.office365.com",
			SMTPPort:     587,
			SMTPSecurity: SecurityStartTLS,
			AuthMethods:  []AuthMethod{AuthOAuth2, AuthPassword},
			DefaultAuth:  AuthOAuth2,
			GuideTitle:   "Outlook 接入说明（推荐使用 OAuth 2.0）",
			GuideSteps: []string{
				"微软已全面停用 Outlook 个人版/企业版的基础密码登录，强烈建议使用 OAuth 2.0 一键授权。",
				"首次使用前，请在右上角「设置 → OAuth 2.0 配置」填写 Azure 应用的 Client ID（支持个人与组织账户，无需密钥或按需填写 Client Secret）。",
				"在 Azure Portal → 应用注册中，将本系统提供的回调地址添加到「Web 重定向 URI」，并授予 IMAP.AccessAsUser.All 与 SMTP.Send 权限。",
			},
			HelpURL: "https://portal.azure.com/#view/Microsoft_AAD_RegisteredApps/ApplicationsListBlade",
		},
		{
			ID:           "gmail",
			Name:         "Gmail",
			Color:        "#EA4335",
			Domains:      []string{"gmail.com", "googlemail.com"},
			IMAPHost:     "imap.gmail.com",
			IMAPPort:     993,
			IMAPSecurity: SecurityTLS,
			SMTPHost:     "smtp.gmail.com",
			SMTPPort:     465,
			SMTPSecurity: SecurityTLS,
			AuthMethods:  []AuthMethod{AuthOAuth2, AuthPassword},
			DefaultAuth:  AuthOAuth2,
			GuideTitle:   "Gmail 接入说明（支持 OAuth 2.0 或应用专用密码）",
			GuideSteps: []string{
				"方式一（推荐）：在「设置 → OAuth 2.0 配置」填写 Google Cloud OAuth Client ID 与 Secret 后，点击一键授权。",
				"方式二（极简）：开启 Google 账号「两步验证」后，前往 Google 账号安全页生成一个 16 位「应用专用密码 (App Password)」，直接作为密码填入即可。",
				"请确认 Gmail 网页端「设置 → 转发和 POP/IMAP」中已启用 IMAP 访问。",
			},
			HelpURL: "https://myaccount.google.com/apppasswords",
		},
		{
			ID:           "qq",
			Name:         "QQ 邮箱",
			Color:        "#12B7F5",
			Domains:      []string{"qq.com", "foxmail.com"},
			IMAPHost:     "imap.qq.com",
			IMAPPort:     993,
			IMAPSecurity: SecurityTLS,
			SMTPHost:     "smtp.qq.com",
			SMTPPort:     465,
			SMTPSecurity: SecurityTLS,
			CardDAVURL:   "https://dav.qq.com/",
			AuthMethods:  []AuthMethod{AuthPassword},
			DefaultAuth:  AuthPassword,
			GuideTitle:   "QQ 邮箱授权码获取步骤",
			GuideSteps: []string{
				"登录网页版 QQ 邮箱（mail.qq.com），进入「设置 → 账号与安全 → 安全设置」。",
				"找到「POP3/IMAP/SMTP/Exchange/CardDAV 服务」，开启「IMAP/SMTP 服务」。",
				"按提示发送短信验证后，复制生成的 16 位「授权码」填入下方密码框（注意：不是 QQ 登录密码）。",
				"若同时使用 Foxmail 别名邮箱，也可直接使用该邮箱地址与同一授权码登录。",
			},
			HelpURL: "https://wx.mail.qq.com/",
		},
		{
			ID:             "163",
			Name:           "网易 163 / 126 邮箱",
			Color:          "#D92B2B",
			Domains:        []string{"163.com", "126.com", "yeah.net"},
			IMAPHost:       "imap.163.com",
			IMAPPort:       993,
			IMAPSecurity:   SecurityTLS,
			SMTPHost:       "smtp.163.com",
			SMTPPort:       465,
			SMTPSecurity:   SecurityTLS,
			CardDAVURL:     "https://carddav.163.com/",
			AuthMethods:    []AuthMethod{AuthPassword},
			DefaultAuth:    AuthPassword,
			RequiresIMAPID: true,
			GuideTitle:     "网易 163 邮箱授权码获取步骤",
			GuideSteps: []string{
				"登录网页版 163 邮箱（mail.163.com），点击顶部「设置 → POP3/SMTP/IMAP」。",
				"开启「IMAP/SMTP 服务」，按提示完成手机短信验证并复制 16 位客户端授权密码。",
				"WebMail 已内置 RFC 2971 IMAP ID 握手与 GB18030/GBK 编码解码，自动解决网易邮箱 Unsafe Login 报错与中文乱码。",
				"若是 126.com 或 yeah.net 邮箱，只需将 IMAP/SMTP 主机中的 163 替换为 126 或 yeah 即可。",
			},
			HelpURL: "https://mail.163.com/",
		},
		{
			ID:             "qiye163",
			Name:           "网易企业邮箱",
			Color:          "#C8161D",
			Domains:        []string{},
			IMAPHost:       "imap.qiye.163.com",
			IMAPPort:       993,
			IMAPSecurity:   SecurityTLS,
			SMTPHost:       "smtp.qiye.163.com",
			SMTPPort:       465,
			SMTPSecurity:   SecurityTLS,
			CardDAVURL:     "https://contacts.qiye.163.com/",
			AuthMethods:    []AuthMethod{AuthPassword},
			DefaultAuth:    AuthPassword,
			RequiresIMAPID: true,
			GuideTitle:     "网易企业邮箱接入说明（支持华北/华东节点与 CardDAV 通讯录）",
			GuideSteps: []string{
				"登录网页版网易企业邮箱（qiye.163.com），进入「设置 → 客户端授权码（或邮箱设置 → POP3/SMTP/IMAP）」开启客户端服务并生成专属客户端授权码。",
				"华北/通用区使用 imap.qiye.163.com / smtp.qiye.163.com（CardDAV：contacts.qiye.163.com）；华东（杭州）区请一键切换为 imaphz.qiye.163.com / smtphz.qiye.163.com（CardDAV：contactshz.qiye.163.com）。",
				"已内置 RFC 2971 IMAP ID 握手、GB18030/GBK 中文解码及 CardDAV 远程通讯录自动同步。",
			},
			HelpURL: "https://qiye.163.com/",
		},
		{
			ID:           "custom",
			Name:         "自定义 IMAP / SMTP",
			Color:        "#6366F1",
			Domains:      []string{},
			IMAPHost:     "",
			IMAPPort:     993,
			IMAPSecurity: SecurityTLS,
			SMTPHost:     "",
			SMTPPort:     465,
			SMTPSecurity: SecurityTLS,
			AuthMethods:  []AuthMethod{AuthPassword},
			DefaultAuth:  AuthPassword,
			GuideTitle:   "自定义邮件服务器",
			GuideSteps: []string{
				"支持任意标准 IMAP/SMTP 邮箱（如腾讯企业邮、阿里企业邮、Fastmail、iCloud、自建 Mailu/Stalwart 等）。",
				"请向邮箱服务商查询 IMAP/SMTP 服务器地址、端口及加密方式（SSL/TLS 或 STARTTLS）。",
			},
			HelpURL: "",
		},
	}
}

// FindPreset returns the matching preset by ID, or nil if not found.
func FindPreset(id string) *Preset {
	for _, p := range Presets() {
		if p.ID == id {
			cp := p
			return &cp
		}
	}
	return nil
}

// DefaultCardDAVURL returns the well-known default CardDAV URL for major consumer and
// enterprise email providers based on provider ID, IMAP host, or email domain.
// Returns "" for OAuth-native API providers (Gmail / Outlook) or unknown custom servers.
func DefaultCardDAVURL(providerID, imapHost, email string) string {
	host := strings.ToLower(strings.TrimSpace(imapHost))
	mailAddr := strings.ToLower(strings.TrimSpace(email))
	dom := ""
	if parts := strings.Split(mailAddr, "@"); len(parts) == 2 {
		dom = parts[1]
	}

	// NetEase Enterprise Mail (East China vs North China)
	if strings.Contains(host, "hz.qiye.163.com") {
		return "https://contactshz.qiye.163.com/"
	}
	if providerID == "qiye163" || strings.Contains(host, "qiye.163.com") {
		return "https://contacts.qiye.163.com/"
	}

	// Tencent Enterprise Mail (Exmail / WeCom Mail)
	if strings.Contains(host, "exmail.qq.com") {
		return "https://dav.exmail.qq.com/carddav/"
	}

	// QQ Mail / Foxmail
	if providerID == "qq" || strings.Contains(host, "qq.com") || dom == "qq.com" || dom == "foxmail.com" {
		return "https://dav.qq.com/"
	}

	// Alibaba / Aliyun Enterprise Mail
	if strings.Contains(host, "mxhichina.com") || strings.Contains(host, "qiye.aliyun.com") || strings.Contains(host, "aliyun.com") {
		return "https://carddav.mxhichina.com/"
	}

	// Feishu / Lark Mail
	if strings.Contains(host, "feishu.cn") || strings.Contains(host, "larksuite.com") {
		return "https://dav.feishu.cn/carddav/"
	}

	// Apple iCloud
	if strings.Contains(host, "mail.me.com") || dom == "icloud.com" || dom == "me.com" || dom == "mac.com" {
		return "https://contacts.icloud.com/"
	}

	// Fastmail
	if strings.Contains(host, "fastmail.com") || dom == "fastmail.com" {
		return "https://carddav.fastmail.com/"
	}

	// Zoho Mail
	if strings.Contains(host, "zoho.com.cn") {
		return "https://contacts.zoho.com.cn/carddav/"
	}
	if strings.Contains(host, "zoho.com") || strings.Contains(host, "zoho.eu") {
		return "https://contacts.zoho.com/carddav/"
	}

	// NetEase personal 163 / 126 / yeah.net
	if providerID == "163" || strings.Contains(host, "163.com") || strings.Contains(host, "126.com") || strings.Contains(host, "yeah.net") {
		return "https://carddav.163.com/"
	}

	return ""
}
