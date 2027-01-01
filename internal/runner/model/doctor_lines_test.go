package model

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFoldDoctor(t *testing.T) {
	checks := []Check{{Name: "disk", Level: CheckOK}}
	for i := range 50 {
		level := CheckWarn
		if i < 3 {
			level = CheckOK
		}
		checks = append(checks, Check{Name: fmt.Sprintf("%s%d", KeeperLine, i), Level: level})
	}
	checks = append(checks, Check{Name: "awake", Level: CheckOK})

	got := FoldDoctor(checks, MaxDoctorLines)
	require.Len(t, got, MaxDoctorLines)
	require.Equal(t, "disk", got[0].Name)
	require.Equal(t, "awake", got[MaxDoctorLines-2].Name)
	require.Equal(t, Check{Name: "more lines", Level: CheckWarn, Detail: "and 13 more, mostly keepers: 10 warn, 3 ok"}, got[MaxDoctorLines-1])
	require.Equal(t, checks[:MaxDoctorLines], FoldDoctor(checks[:MaxDoctorLines], MaxDoctorLines), "what fits is not touched")
}
