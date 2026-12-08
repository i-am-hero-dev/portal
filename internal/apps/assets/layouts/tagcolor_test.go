package layouts

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestTagClass_StableAndSharedByNestedTags(t *testing.T) {
	assert.Equal(t, TagClass("errands"), TagClass("errands"), "same tag, same colour")
	assert.Equal(t, TagClass("errands"), TagClass("errands/hardware"), "children use the parent's colour")
	assert.Contains(t, tagPalette, TagClass("anything"))
}
