package config

// EmbedConfig holds the embedding endpoints for semantic task search
// (HERO-104). Primary is gpu-box (HERO-105), Fallback the Ollama on the prod CPU
// (ansible 10-embeddings.yml). Both must serve Model. No URL at all turns
// semantic search off; keyword search still works.
type EmbedConfig struct {
	Model         string `env:"EMBED_MODEL" default:"bge-m3"`
	PrimaryURL    string `env:"EMBED_PRIMARY_URL"`
	PrimaryToken  string `env:"EMBED_PRIMARY_TOKEN"`
	FallbackURL   string `env:"EMBED_FALLBACK_URL"`
	FallbackToken string `env:"EMBED_FALLBACK_TOKEN"`
}

// Enabled reports whether any embedding endpoint is configured.
func (c *EmbedConfig) Enabled() bool { return c.PrimaryURL != "" || c.FallbackURL != "" }
