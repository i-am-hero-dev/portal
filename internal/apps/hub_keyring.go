package apps

import (
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/pkg/crypto"
)

// keyring is the ENCRYPTION_KEY keyring for stored secrets (HERO-268), or nil
// when the key is missing or invalid. Production refuses to start without a
// valid one (config.Validate); a dev setup without it runs with webhooks,
// model endpoints and OAuth sign-in unable to store secrets, as before.
func keyring(cfg *config.Config, log *zap.Logger) *crypto.Keyring {
	k, err := cfg.Encrypt.Keyring()
	if err != nil {
		log.Warn("no keyring for stored secrets", zap.Error(err))
		return nil
	}
	return k
}
