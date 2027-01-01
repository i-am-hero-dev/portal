//go:build orchestratoreval || realmodel

package orchestrator_test

import (
	"reflect"

	"github.com/stretchr/testify/mock"

	"iamhero.dev/pkg/errx"
)

// otherwise answers every method of the port P that m has no answer for with an error. A
// run may call any tool: the tool then fails, and the test process goes on. Call it last.
func otherwise[P any](m *mock.Mock) {
	port, failed := reflect.TypeFor[P](), reflect.TypeFor[error]()
	for i := range port.NumMethod() {
		method := port.Method(i)
		args := make([]any, method.Type.NumIn())
		for j := range args {
			args[j] = mock.Anything
		}
		out := make([]any, method.Type.NumOut())
		for j := range out {
			out[j] = reflect.Zero(method.Type.Out(j)).Interface()
			if method.Type.Out(j) == failed {
				out[j] = errx.Conflict("this project of a test cannot do " + method.Name)
			}
		}
		m.On(method.Name, args...).Return(out...).Maybe()
	}
}
