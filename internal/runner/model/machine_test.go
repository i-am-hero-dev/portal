package model_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/runner/model"
)

func TestMachine_Clean(t *testing.T) {
	long := strings.Repeat("я", model.MaxMachineText+50)
	got := model.Machine{
		Computer: "  My\tMac \n Studio  ",
		User:     "al\u202eice", // a right-to-left override could disguise the name
		Model:    long,
		OS:       "bad\xffbyte",
	}.Clean()
	assert.Equal(t, "My Mac Studio", got.Computer)
	assert.Equal(t, "al ice", got.User)
	assert.Len(t, []rune(got.Model), model.MaxMachineText)
	assert.Equal(t, "badbyte", got.OS)
	assert.True(t, model.Machine{}.Clean().IsZero())
}
