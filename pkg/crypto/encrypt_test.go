package crypto

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEncryptDecryptRoundTrip(t *testing.T) {
	key := []byte("01234567890123456789012345678901") // 32 bytes
	plaintext := "hello secret world"

	encrypted, err := Encrypt(plaintext, key)
	require.NoError(t, err)
	assert.NotEqual(t, plaintext, encrypted)

	decrypted, err := Decrypt(encrypted, key)
	require.NoError(t, err)
	assert.Equal(t, plaintext, decrypted)
}

func TestDecryptWrongKey(t *testing.T) {
	key1 := []byte("01234567890123456789012345678901")
	key2 := []byte("10234567890123456789012345678901")

	encrypted, err := Encrypt("secret", key1)
	require.NoError(t, err)

	_, err = Decrypt(encrypted, key2)
	assert.Error(t, err)
}

func TestEncryptEmptyInput(t *testing.T) {
	key := []byte("01234567890123456789012345678901")

	encrypted, err := Encrypt("", key)
	require.NoError(t, err)

	decrypted, err := Decrypt(encrypted, key)
	require.NoError(t, err)
	assert.Equal(t, "", decrypted)
}

func TestDecryptTamperedCiphertext(t *testing.T) {
	key := []byte("01234567890123456789012345678901")

	encrypted, err := Encrypt("secret", key)
	require.NoError(t, err)

	// Tamper with the ciphertext
	tampered := encrypted[:len(encrypted)-2] + "XX"
	_, err = Decrypt(tampered, key)
	assert.Error(t, err)
}

func TestEncryptInvalidKeyLength(t *testing.T) {
	key := []byte("short")
	_, err := Encrypt("test", key)
	assert.Error(t, err)
}

func TestDecryptInvalidBase64(t *testing.T) {
	key := []byte("01234567890123456789012345678901") // 32 bytes

	// "not-valid-base64!!!" contains characters outside the standard base64 alphabet.
	// Decrypt must propagate the base64 decode error without panicking.
	_, err := Decrypt("not-valid-base64!!!", key)
	assert.Error(t, err)
}

func TestDecryptInvalidKeyLength(t *testing.T) {
	// Provide valid base64 so the decode step passes, but a 5-byte key so
	// aes.NewCipher rejects it — AES requires 16, 24, or 32-byte keys.
	validBase64 := "aGVsbG8="
	shortKey := []byte("short")

	_, err := Decrypt(validBase64, shortKey)
	assert.Error(t, err)
}

func TestDecryptCiphertextTooShort(t *testing.T) {
	key := []byte("01234567890123456789012345678901") // 32 bytes

	// Encode only 3 bytes — far shorter than the AES-GCM nonce size (12 bytes).
	// Decrypt must return "ciphertext too short" before attempting GCM open.
	tooShortBase64 := "aGVs" // base64("hel") = 3 bytes
	_, err := Decrypt(tooShortBase64, key)
	assert.Error(t, err)
}
