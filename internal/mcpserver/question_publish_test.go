package mcpserver

import (
	"testing"

	"github.com/stretchr/testify/assert"

	taskmodel "iamhero.dev/internal/task/model"
)

func TestPublishIn_IsCleaned(t *testing.T) {
	assert.Nil(t, (*PublishIn)(nil).model())
	assert.Equal(t, &taskmodel.Publish{Repo: "acme/lib", Version: "v1.2.0", SHA: "a1b2"}, (&PublishIn{Repo: " Acme/Lib ", Version: "v1.2.0 ", SHA: "A1B2"}).model())
}
