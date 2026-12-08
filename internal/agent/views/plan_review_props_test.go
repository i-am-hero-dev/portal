package views

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestComplexityColor_Low_ReturnsGreen(t *testing.T) {
	got := complexityColor("low")
	assert.Equal(t, "t-c-green", got)
}

func TestComplexityColor_Medium_ReturnsYellow(t *testing.T) {
	got := complexityColor("medium")
	assert.Equal(t, "t-c-yellow", got)
}

func TestComplexityColor_High_ReturnsRed(t *testing.T) {
	got := complexityColor("high")
	assert.Equal(t, "t-s-red", got)
}

func TestComplexityColor_Unknown_ReturnsDefault(t *testing.T) {
	tests := []struct {
		name  string
		input string
	}{
		{name: "empty string", input: ""},
		{name: "unknown value", input: "extreme"},
		{name: "uppercase Low", input: "Low"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := complexityColor(tt.input)
			assert.Equal(t, "t-c-gray", got)
		})
	}
}
