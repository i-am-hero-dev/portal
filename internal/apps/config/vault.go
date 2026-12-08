package config

// VaultConfig turns on vault file links (HERO-117/119). SigningKeys is
// "kid:base64(32-byte Ed25519 seed)[,kid:seed…]"; the first signs, the rest
// still verify during a rotation. Empty: no links are minted, the rest of
// the hub works as before. The value lives only in the ansible vault.
type VaultConfig struct {
	SigningKeys string `env:"VAULT_SIGNING_KEYS"`
}
