package service

import (
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/sealbox"
)

func TestValidStatus_PublicKeyMustBeA32ByteKeyOrEmpty(t *testing.T) {
	pub, _, err := sealbox.GenerateKey()
	require.NoError(t, err)
	require.NoError(t, validStatus(&model.Status{PublicKey: sealbox.EncodeKey(pub)}))
	require.NoError(t, validStatus(&model.Status{}), "an older runner reports none")
	for _, bad := range []string{"AAAA", "not base64!", sealbox.EncodeKey(pub) + "AA"} {
		require.Error(t, validStatus(&model.Status{PublicKey: bad}), bad)
	}
}
