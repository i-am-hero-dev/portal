package service_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runsecret/service"
	"iamhero.dev/internal/runsecret/testutil"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/sealbox"
	"iamhero.dev/pkg/tenant"
)

const value = "sk_test_PLAINTEXT_VALUE"

func setup(rs ...*runnermodel.Runner) (*service.Service, *testutil.Store) {
	st := testutil.NewStore()
	return service.New(st, testutil.Runners{List: rs}, testutil.Projects{}, testutil.Tasks{}, zap.NewNop()), st
}

func owner() context.Context { return tenant.Set(context.Background(), "owner") }

func TestSet_SealsPerRunnerAndStoresNoPlaintext(t *testing.T) {
	a, _, privA := testutil.NewRunner("a")
	b, _, _ := testutil.NewRunner("b")
	svc, st := setup(a, b)
	pid := testutil.Project.ID.Hex()

	res, err := svc.Set(owner(), pid, "STRIPE_TEST_KEY", value+"\n")
	require.NoError(t, err)
	require.Equal(t, 2, res.Sealed)

	// Nothing stored contains the value, in any encoding we hold.
	for _, d := range st.Docs {
		for _, s := range d.Sealed {
			require.False(t, bytes.Contains(s.Blob, []byte(value)))
		}
	}
	// The sealed blob of a opens with a's key to the value (newline trimmed).
	blob, ok := st.Docs[testutil.Project.ID.Hex()+"/STRIPE_TEST_KEY"].For(a.ID, sealbox.Fingerprint(mustPub(t, a)))
	require.True(t, ok)
	pubA := mustPub(t, a)
	plain, err := sealbox.Open(pubA, privA, blob)
	require.NoError(t, err)
	require.Equal(t, value, string(plain))
}

func mustPub(t *testing.T, r *runnermodel.Runner) *[sealbox.KeySize]byte {
	t.Helper()
	pub, err := sealbox.DecodeKey(r.Status.PublicKey)
	require.NoError(t, err)
	return pub
}

func TestSealedFor_AnotherRunnerGetsNothingOfIt(t *testing.T) {
	a, _, privA := testutil.NewRunner("a")
	b, _, privB := testutil.NewRunner("b")
	svc, _ := setup(a)
	_, err := svc.Set(owner(), testutil.Project.ID.Hex(), "KEY_A", value)
	require.NoError(t, err)

	got, err := svc.SealedFor(owner(), a, testutil.Project.ID)
	require.NoError(t, err)
	require.Contains(t, got, "KEY_A")
	blob, err := base64.StdEncoding.DecodeString(got["KEY_A"])
	require.NoError(t, err)
	_, err = sealbox.Open(mustPub(t, a), privA, blob)
	require.NoError(t, err)
	_, err = sealbox.Open(mustPub(t, b), privB, blob)
	require.ErrorIs(t, err, sealbox.ErrCannotOpen, "another runner's key cannot open it")

	// b was paired after the value was entered: it gets nothing.
	got, err = svc.SealedFor(owner(), b, testutil.Project.ID)
	require.NoError(t, err)
	require.Empty(t, got)
}

func TestSealedFor_RunnerWithAChangedKeyGetsNothingUntilReentered(t *testing.T) {
	a, _, _ := testutil.NewRunner("a")
	svc, _ := setup(a)
	_, err := svc.Set(owner(), testutil.Project.ID.Hex(), "KEY_A", value)
	require.NoError(t, err)

	newPub, _, err := sealbox.GenerateKey()
	require.NoError(t, err)
	a.Status.PublicKey = sealbox.EncodeKey(newPub) // the key file was replaced
	got, err := svc.SealedFor(owner(), a, testutil.Project.ID)
	require.NoError(t, err)
	require.Empty(t, got)

	o, err := svc.Overview(owner(), testutil.Project.ID.Hex())
	require.NoError(t, err)
	require.Equal(t, []bool{false}, o.Rows[0].Set)

	_, err = svc.Set(owner(), testutil.Project.ID.Hex(), "KEY_A", value)
	require.NoError(t, err)
	got, err = svc.SealedFor(owner(), a, testutil.Project.ID)
	require.NoError(t, err)
	require.Contains(t, got, "KEY_A")
}

func TestSet_Validation(t *testing.T) {
	a, _, _ := testutil.NewRunner("a")
	noKey := &runnermodel.Runner{Name: "old"}
	pid := testutil.Project.ID.Hex()
	tests := []struct {
		name, project, secret, value string
		runners                      []*runnermodel.Runner
		want                         string
	}{
		{"lower case name", pid, "stripe", value, []*runnermodel.Runner{a}, "capital"},
		{"digit first", pid, "1KEY", value, []*runnermodel.Runner{a}, "capital"},
		{"reserved", pid, "PATH", value, []*runnermodel.Runner{a}, "system uses"},
		{"reserved prefix", pid, "IAMHERO_X", value, []*runnermodel.Runner{a}, "reserved"},
		{"empty value", pid, "KEY", "\n", []*runnermodel.Runner{a}, "empty"},
		{"two lines", pid, "KEY", "a\nb", []*runnermodel.Runner{a}, "single line"},
		{"nul in value", pid, "KEY", "a\x00b", []*runnermodel.Runner{a}, "NUL"},
		{"huge value", pid, "KEY", string(make([]byte, 5000)) + "x", []*runnermodel.Runner{a}, "over 4096"},
		{"no runner has a key", pid, "KEY", value, []*runnermodel.Runner{noKey}, "no runner has reported a public key"},
		{"no runners", pid, "KEY", value, nil, "no runner has reported a public key"},
		{"unknown project", "000000000000000000000000", "KEY", value, []*runnermodel.Runner{a}, "project"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc, st := setup(tc.runners...)
			_, err := svc.Set(owner(), tc.project, tc.secret, tc.value)
			require.Error(t, err)
			require.Contains(t, err.Error(), tc.want)
			require.NotContains(t, err.Error(), value, "an error never carries the value")
			require.Empty(t, st.Docs)
		})
	}
}

func TestSet_RunnerWithoutKeyIsSkippedAndNamed(t *testing.T) {
	a, _, _ := testutil.NewRunner("a")
	old := &runnermodel.Runner{Name: "old-mac"}
	svc, _ := setup(a, old)
	res, err := svc.Set(owner(), testutil.Project.ID.Hex(), "KEY", value)
	require.NoError(t, err)
	require.Equal(t, 1, res.Sealed)
	require.Equal(t, []string{"old-mac"}, res.Skipped)
}

func TestSet_EnteringAgainReplacesAndClearRemoves(t *testing.T) {
	a, _, _ := testutil.NewRunner("a")
	svc, st := setup(a)
	pid := testutil.Project.ID.Hex()
	_, err := svc.Set(owner(), pid, "KEY", "one")
	require.NoError(t, err)
	_, err = svc.Set(owner(), pid, "KEY", "two")
	require.NoError(t, err)
	require.Len(t, st.Docs, 1)
	require.Len(t, st.Docs[pid+"/KEY"].Sealed, 1)

	require.NoError(t, svc.Clear(owner(), pid, "KEY"))
	require.Empty(t, st.Docs)
	err = svc.Clear(owner(), pid, "KEY")
	var e *errx.Error
	require.ErrorAs(t, err, &e)
	require.Equal(t, errx.KindNotFound, e.Kind())
}

func TestOverview_ShowsSetAndUnsetPerRunnerWithoutValues(t *testing.T) {
	a, _, _ := testutil.NewRunner("a")
	svc, st := setup(a)
	pid := testutil.Project.ID.Hex()
	_, err := svc.Set(owner(), pid, "KEY", value)
	require.NoError(t, err)
	late, _, _ := testutil.NewRunner("late")
	svc2 := service.New(st, testutil.Runners{List: []*runnermodel.Runner{a, late}}, testutil.Projects{}, testutil.Tasks{}, zap.NewNop())
	o, err := svc2.Overview(owner(), pid)
	require.NoError(t, err)
	require.Len(t, o.Rows, 1)
	require.Equal(t, []bool{true, false}, o.Rows[0].Set, "a runner paired later is unset")
}
