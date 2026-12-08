package config

// TelegramConfig enables the "telegram" reminder channel. Both values are
// needed; reminders go only to ChatID (the owner's chat), so the bot can't
// be used to message arbitrary chats.
type TelegramConfig struct {
	BotToken string `env:"TELEGRAM_BOT_TOKEN"`
	ChatID   int64  `env:"TELEGRAM_CHAT_ID"`
}
