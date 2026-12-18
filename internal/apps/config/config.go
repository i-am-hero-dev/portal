// Package config provides application configuration loaded from environment variables.
package config

import (
	"fmt"
	"net"
	"strconv"
	"strings"

	"iamhero.dev/pkg/configuration"
	"iamhero.dev/pkg/owneremail"
)

// Config holds all application configuration loaded from environment variables.
type Config struct {
	App       AppConfig
	Mongo     MongoConfig
	Redis     RedisConfig
	Temporal  TemporalConfig
	Session   SessionConfig
	Encrypt   EncryptConfig
	GitHub    GitHubConfig
	GitHubApp GitHubAppConfig
	Google    GoogleConfig
	Apple     AppleConfig
	SMTP      SMTPConfig
	LLM       LLMConfig
	Embed     EmbedConfig
	Vault     VaultConfig
	Telegram  TelegramConfig
	Feedback  FeedbackConfig
	R2        R2Config
	Pages     PagesConfig
	Assistant AssistantConfig
	Push      PushConfig
	Log       LogConfig
}

// Enabled reports whether Telegram delivery is configured.
func (c TelegramConfig) Enabled() bool { return c.BotToken != "" && c.ChatID != 0 }

// AssistantConfig: the task assistant runner (cmd/assistant-runner in its
// own container, set up by the deployment). Off when URL or
// Secret is empty.
type AssistantConfig struct {
	URL     string `env:"ASSISTANT_URL"`
	Secret  string `env:"ASSISTANT_SECRET"`
	Model   string `env:"ASSISTANT_MODEL" default:"claude-sonnet-5-5"`
	TurnUSD string `env:"ASSISTANT_TURN_USD" default:"0.25"`
	DayUSD  string `env:"ASSISTANT_DAY_USD" default:"5"`
}

// Enabled reports whether the assistant is configured.
func (c AssistantConfig) Enabled() bool { return c.URL != "" && c.Secret != "" }

// R2Config: Cloudflare R2 bucket for task attachments. All four set =
// new attachments go to R2; otherwise they stay in MongoDB.
type R2Config struct {
	Endpoint    string `env:"R2_ENDPOINT"`
	Bucket      string `env:"R2_BUCKET"`
	AccessKeyID string `env:"R2_ACCESS_KEY_ID"`
	SecretKey   string `env:"R2_SECRET_ACCESS_KEY"`
}

// Enabled reports whether R2 is fully configured.
func (c R2Config) Enabled() bool {
	return c.Endpoint != "" && c.Bucket != "" && c.AccessKeyID != "" && c.SecretKey != ""
}

// FeedbackConfig: developers who see every account's agent feedback and
// reply to it (Settings → Feedback). Comma-separated emails.
type FeedbackConfig struct {
	AdminEmailsCSV string `env:"FEEDBACK_ADMIN_EMAILS"`
}

// AdminEmails splits the comma-separated list (the config loader has no
// list type) and normalises it with owneremail.Normalize: trimmed, lower-case,
// blanks dropped. Everything that matches an owner uses owneremail.Is.
func (c FeedbackConfig) AdminEmails() []string {
	return owneremail.Normalize(strings.Split(c.AdminEmailsCSV, ","))
}

// AppConfig holds HTTP server settings.
type AppConfig struct {
	Env string `env:"APP_ENV" default:"development"`
	// Host is the interface the hub binds. Loopback by default: in production
	// only Caddy reaches the hub (HERO-334); containers (Dockerfiles) and the
	// owner's LAN setups set APP_HOST=0.0.0.0 explicitly.
	Host    string `env:"APP_HOST" default:"127.0.0.1"`
	Port    int    `env:"APP_PORT" default:"3000"`
	BaseURL string `env:"APP_BASE_URL" default:"http://localhost:3000"`
}

// ListenAddr is the host:port the hub listens on (IPv6-safe).
func (a AppConfig) ListenAddr() string {
	return net.JoinHostPort(a.Host, strconv.Itoa(a.Port))
}

// IsDevOrTest reports APP_ENV development/test: plain http, local tools, and
// the only environments where sign-in links may be written to the log.
func (a AppConfig) IsDevOrTest() bool { return a.Env == "development" || a.Env == "test" }

// SecureCookies reports whether cookies must carry the Secure attribute: always,
// except in APP_ENV development/test where the app is served over plain http.
// Staging and any unknown value count as "real" so a typo fails closed.
func (a AppConfig) SecureCookies() bool {
	return !a.IsDevOrTest()
}

// MongoConfig holds MongoDB connection settings.
type MongoConfig struct {
	URI      string `env:"MONGO_URI" default:"mongodb://localhost:27117" required:"true"`
	Database string `env:"MONGO_DATABASE" default:"iamhero"`
}

// RedisConfig holds Redis connection settings.
type RedisConfig struct {
	URI string `env:"REDIS_URI" default:"redis://localhost:6389" required:"true"`
}

// TemporalConfig holds Temporal workflow settings.
type TemporalConfig struct {
	Host      string `env:"TEMPORAL_HOST" default:"localhost:7243"`
	Namespace string `env:"TEMPORAL_NAMESPACE" default:"default"`
	TaskQueue string `env:"TEMPORAL_TASK_QUEUE" default:"iamhero"`
	// RunsNamespace holds the agent run workflows (HERO-156), apart from the
	// app's other workflows so their history, retention and visibility do
	// not mix. Empty = Namespace (local dev, where only "default" exists).
	RunsNamespace string `env:"TEMPORAL_RUNS_NAMESPACE" default:""`
}

// RunsNS is the namespace of the run workflows.
func (t TemporalConfig) RunsNS() string {
	if t.RunsNamespace == "" {
		return t.Namespace
	}
	return t.RunsNamespace
}

// SessionConfig holds session management settings.
type SessionConfig struct {
	MaxAge int `env:"SESSION_MAX_AGE" default:"86400"`
}

// EncryptConfig holds encryption settings. Stored secrets are sealed with
// Key under KeyID; OldKeys keep values sealed before a rotation readable
// until the rewrite migration has run (HERO-268, see Keyring).
type EncryptConfig struct {
	Key   string `env:"ENCRYPTION_KEY"`
	KeyID string `env:"ENCRYPTION_KEY_ID" default:"k1"`
	// OldKeys: "id:base64key,id:base64key" — base64 so any key bytes fit.
	OldKeys string `env:"ENCRYPTION_KEYS_OLD"`
}

// GitHubConfig holds GitHub OAuth (login) settings.
type GitHubConfig struct {
	ClientID     string `env:"GITHUB_CLIENT_ID"`
	ClientSecret string `env:"GITHUB_CLIENT_SECRET"`
}

// IsConfigured returns true if GitHub OAuth credentials are set.
func (c *GitHubConfig) IsConfigured() bool {
	return c.ClientID != "" && c.ClientSecret != ""
}

// GoogleConfig holds Google OAuth settings.
type GoogleConfig struct {
	ClientID     string `env:"GOOGLE_CLIENT_ID"`
	ClientSecret string `env:"GOOGLE_CLIENT_SECRET"`
}

// IsConfigured returns true if Google OAuth credentials are set.
func (c *GoogleConfig) IsConfigured() bool {
	return c.ClientID != "" && c.ClientSecret != ""
}

// AppleConfig holds Apple Sign-In settings.
type AppleConfig struct {
	ClientID       string `env:"APPLE_CLIENT_ID"`
	TeamID         string `env:"APPLE_TEAM_ID"`
	KeyID          string `env:"APPLE_KEY_ID"`
	PrivateKeyPath string `env:"APPLE_PRIVATE_KEY_PATH"`
}

// IsConfigured returns true if all required Apple Sign-In credentials are set.
func (c *AppleConfig) IsConfigured() bool {
	return c.ClientID != "" && c.TeamID != "" && c.KeyID != "" && c.PrivateKeyPath != ""
}

// SMTPConfig holds SMTP settings for sending emails (e.g. magic link authentication).
type SMTPConfig struct {
	Host        string `env:"SMTP_HOST"`
	Port        int    `env:"SMTP_PORT" default:"587"`
	Username    string `env:"SMTP_USERNAME"`
	Password    string `env:"SMTP_PASSWORD"`
	FromAddress string `env:"SMTP_FROM_ADDRESS"`
	FromName    string `env:"SMTP_FROM_NAME" default:"iamhero.dev"`

	// MagicLinkEnabled is a kill-switch for passwordless magic-link sign-in.
	// When false, the login form hides the magic-link option and the POST
	// endpoint refuses to send any email. This exists because the public
	// /auth/magic-link endpoint was abused as an open mail relay (distributed
	// bots submitting third-party addresses to bomb victims with sign-in
	// emails, threatening our sender reputation). Set AUTH_MAGIC_LINK_ENABLED
	// =false to disable until bot protection (captcha/rate-limit) is in place.
	MagicLinkEnabled bool `env:"AUTH_MAGIC_LINK_ENABLED" default:"true"`
}

// IsConfigured returns true if all required SMTP fields are set.
func (c *SMTPConfig) IsConfigured() bool {
	return c.Host != "" && c.Username != "" && c.Password != "" && c.FromAddress != ""
}

// LLMConfig holds LLM provider settings.
type LLMConfig struct {
	Provider      string `env:"LLM_PROVIDER" default:"anthropic"`
	AnthropicKey  string `env:"ANTHROPIC_API_KEY"`
	OpenAIKey     string `env:"OPENAI_API_KEY"`
	StreamTimeout string `env:"LLM_STREAM_TIMEOUT" default:"60s"` // parsed as time.Duration
	// TierPredict starts a tier prediction for every new task of a project
	// with a confirmed repo (hub) and runs it (waiter, needs a key above).
	// Off by default: the owner turns it on once the predictions have been
	// compared with the labelled sample.
	TierPredict bool `env:"TIER_PREDICT_ENABLED" default:"false"`
	// TaskReview checks every task an agent creates in a project with a PRD
	// against that PRD before it can be claimed: the hub marks and locks the
	// task, the waiter runs the review (needs a key above). Off by default:
	// the owner turns it on after trying it.
	TaskReview bool `env:"TASK_REVIEW_ENABLED" default:"false"`
	// TierLabelsTenant is the tenant the committed tier labels (evals/) belong
	// to. Empty = the calibration page shows no label agreement for anyone: the
	// file names tasks by key, and keys repeat across tenants.
	TierLabelsTenant string `env:"TIER_LABELS_TENANT_ID"`
}

// LogConfig holds logging settings.
type LogConfig struct {
	Level string `env:"LOG_LEVEL" default:"info"`
}

// Load reads configuration from environment variables and validates required fields.
func Load() (*Config, error) {
	cfg := &Config{}

	c := configuration.New(nil)
	if err := c.Load(cfg); err != nil {
		return nil, fmt.Errorf("load config: %w", err)
	}

	if err := cfg.validate(); err != nil {
		return nil, err
	}

	return cfg, nil
}
