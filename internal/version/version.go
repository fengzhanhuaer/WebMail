package version

// These variables are populated at build time via -ldflags "-X webmail/internal/version.Version=..."
var (
	Version   = "dev"
	Commit    = "none"
	BuildTime = "unknown"
	Repo      = "fengzhanhuaer/WebMail"
)
