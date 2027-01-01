package vault_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	auditmocks "iamhero.dev/internal/audit/mocks"
	auditmodel "iamhero.dev/internal/audit/model"
	"iamhero.dev/internal/vault"
	"iamhero.dev/internal/vault/mocks"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

func TestReportUsage_ThrottledAndDeduped(t *testing.T) {
	st, aud := mocks.NewStorage(t), auditmocks.NewService(t)
	s := vault.New(st, testKeyring(t), aud)
	v := onlineVault("tA", "notes")
	st.EXPECT().ByToken(mock.Anything, vault.HashSecret("ihv_source")).Return(v, nil).Times(4)
	var tenants []string // the tenant of each entry's context
	aud.EXPECT().Insert(mock.Anything, mock.Anything).
		Run(func(ctx context.Context, _ *auditmodel.Audit) { tenants = append(tenants, tenant.Get(ctx)) }).
		Return().Twice()

	uses := []vault.Use{{JTI: "j1", Status: 302, Path: strings.Repeat("p", 5000)}, {JTI: "j2", Status: 410}}
	require.NoError(t, s.ReportUsage(context.Background(), "ihv_source", uses))
	require.Len(t, tenants, 2)
	assert.Equal(t, "tA", tenants[0], "the entry is written in the vault's tenant")
	err := s.ReportUsage(context.Background(), "ihv_source", uses)
	require.Equal(t, errx.KindConflict, kindOf(err), "second report within 10 s")
	vault.ForgetUsageReports(s)
	require.NoError(t, s.ReportUsage(context.Background(), "ihv_source", uses))
	assert.Len(t, tenants, 2, "a resent batch is not recorded twice")
	require.Error(t, s.ReportUsage(context.Background(), "ihr_x", nil))
	require.Error(t, s.ReportUsage(context.Background(), "ihv_source", make([]vault.Use, 501)))
}
