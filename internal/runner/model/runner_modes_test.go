package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRunner_CanDo(t *testing.T) {
	tests := []struct {
		name  string
		modes []string
		mode  string
		want  bool
	}{
		{"older runner reports nothing: any mode", nil, ModeAuto, true},
		{"mode listed", []string{ModeTest, ModeAuto}, ModeAuto, true},
		{"linux box without container: no auto", []string{ModeTest, ModeHandsOn}, ModeAuto, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := &Runner{Status: Status{Modes: tt.modes}}
			require.Equal(t, tt.want, r.CanDo(tt.mode))
		})
	}
}
