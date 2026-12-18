package view

import (
	"bytes"
	"encoding/base64"
	"mime/multipart"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// a 1x1 PNG
var tinyPNG, _ = base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==")

func postFiles(t *testing.T, files map[string][]byte) (code, count int) {
	t.Helper()
	var n int
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, _ error) error { return c.SendStatus(422) }})
	app.Post("/", func(c fiber.Ctx) error {
		got, err := readCreateFiles(c)
		if err != nil {
			return err
		}
		n = len(got)
		return c.SendStatus(200)
	})
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	require.NoError(t, w.WriteField("title", "x"))
	for name, data := range files {
		fw, err := w.CreateFormFile("file", name)
		require.NoError(t, err)
		_, err = fw.Write(data)
		require.NoError(t, err)
	}
	require.NoError(t, w.Close())
	req := httptest.NewRequest("POST", "/", &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	resp, err := app.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	return resp.StatusCode, n
}

func TestReadCreateFiles(t *testing.T) {
	code, n := postFiles(t, map[string][]byte{"screenshot.png": tinyPNG})
	assert.Equal(t, 200, code)
	assert.Equal(t, 1, n)

	code, _ = postFiles(t, map[string][]byte{"evil.exe": []byte("MZ\x90\x00")})
	assert.Equal(t, 422, code, "a bad type fails the form before the task exists")

	code, n = postFiles(t, map[string][]byte{"": nil})
	assert.Equal(t, 200, code, "an empty picker part is skipped")
	assert.Zero(t, n)
}
