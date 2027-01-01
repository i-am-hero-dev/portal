package view

import (
	"bytes"
	"context"
	"encoding/base64"
	"mime/multipart"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/attachment"
	viewmocks "iamhero.dev/internal/task/handlers/view/mocks"
	"iamhero.dev/pkg/dockertool"
)

// a 1x1 PNG
var tinyPNG, _ = base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==")

func postFiles(t *testing.T, files map[string][]byte) (code, count int) {
	t.Helper()
	var n int
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, _ error) error { return c.SendStatus(422) }})
	app.Post("/", func(c fiber.Ctx) error {
		got, err := (&Handler{}).readCreateFiles(c)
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
	resp, err := app.Test(req, dockertool.RequestLimit)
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

// heldStore is the files mock that holds one file, "good"; nothing is ever added by its bytes.
func heldStore(t *testing.T, task bson.ObjectID, taken *[]string) *viewmocks.FileAdder {
	t.Helper()
	m := viewmocks.NewFileAdder(t)
	m.EXPECT().SupportsDirectUploads().Return(true).Maybe()
	m.EXPECT().Held(mock.Anything, "good").Return(&attachment.Attachment{Name: "shot.png"}, nil).Maybe()
	m.EXPECT().Held(mock.Anything, "gone").Return(nil, attachment.ErrHeldGone).Maybe()
	m.EXPECT().Take(mock.Anything, "good", task).RunAndReturn(func(_ context.Context, token string, _ bson.ObjectID) (*attachment.Attachment, error) {
		*taken = append(*taken, token)
		return &attachment.Attachment{}, nil
	}).Maybe()
	return m
}

func TestCreateFiles_HeldUploads(t *testing.T) {
	for token, want := range map[string]int{"good": 200, "gone": 422} {
		task := bson.NewObjectID()
		var taken []string
		h := &Handler{files: heldStore(t, task, &taken), log: zap.NewNop()}
		app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, _ error) error { return c.SendStatus(422) }})
		app.Post("/", func(c fiber.Ctx) error {
			files, err := h.readCreateFiles(c)
			if err != nil {
				return err // before the task is created
			}
			h.attachCreated(c.Context(), task, files)
			return c.SendStatus(200)
		})
		var buf bytes.Buffer
		w := multipart.NewWriter(&buf)
		require.NoError(t, w.WriteField("upload", token))
		require.NoError(t, w.Close())
		req := httptest.NewRequest("POST", "/", &buf)
		req.Header.Set("Content-Type", w.FormDataContentType())
		resp, err := app.Test(req, dockertool.RequestLimit)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		require.Equal(t, want, resp.StatusCode)
		require.Equal(t, want == 200, len(taken) == 1)
	}
}
