package webhook

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestExtractContent(t *testing.T) {
	cases := []struct{ name, body, ct, want string }{
		{"plain text", "  call mom  ", "text/plain", "call mom"},
		{"json content", `{"content":"buy milk","other":1}`, "application/json", "buy milk"},
		{"json text", `{"text":"from slack"}`, "application/json", "from slack"},
		{"json title body", `{"title":"Bug","body":"crash on save"}`, "application/json", "Bug\ncrash on save"},
		{"json title description", `{"title":"Idea","description":"dark mode"}`, "", "Idea\ndark mode"},
		{"unknown json kept raw", `{"x":1}`, "application/json", `{"x":1}`},
		{"form body raw", "content=hi", "application/x-www-form-urlencoded", "content=hi"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, ExtractContent([]byte(c.body), c.ct))
		})
	}
}

func TestSign(t *testing.T) {
	// Known HMAC-SHA256("secret", "body").
	assert.Equal(t, "sha256=dc46983557fea127b43af721467eb9b3fde2338fe3e14f51952aa8478c13d355", Sign("secret", []byte("body")))
}
