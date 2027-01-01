package codelimits

import (
	"go/ast"
	"regexp"
	"slices"
	"strings"
)

// localServer is a written address of this machine. Port 0 and 1 are of tests that want
// nobody to answer.
var localServer = regexp.MustCompile(`(localhost|127\.0\.0\.1):\d{2,5}\b`)

// operations are calls that need the server to answer: a client alone connects to nothing.
var operations = []string{
	"Ping", "InsertOne", "InsertMany", "FindOne", "Find", "UpdateOne", "DeleteMany", "DeleteOne",
	"CountDocuments", "Aggregate", "Set", "Get", "Del", "Exists", "Incr", "Expire", "Publish",
	"HSet", "HGet", "FlushDB",
}

// dials: redis.NewClient or mongo.Connect with an address of this machine, or with none, so
// the default one, when that client is also asked something.
func (f *source) dials(call *ast.CallExpr, node ast.Node) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	if !ok {
		return false
	}
	redis := strings.HasPrefix(f.imports[id.Name], "github.com/redis/")
	mongo := strings.HasPrefix(f.imports[id.Name], "go.mongodb.org/")
	if !redis && !mongo {
		return false
	}
	// Twice, and either counts: the wide reading sees more places, and what it takes for replaced
	// there still counts in the narrow one. So it can add a dial and never hide one.
	return slices.ContainsFunc([]bool{false, true}, func(wide bool) bool {
		return f.dialled(node, call, mongo, redis, sel.Sel.Name, wide)
	})
}

func (f *source) dialled(node ast.Node, call *ast.CallExpr, mongo, redis bool, name string, wide bool) bool {
	t := f.follow(node, call, wide)
	written := t.given.options && !t.given.address // options of this function, with no address
	byDefault := mongo && name == "Connect" && (len(call.Args) == 0 || written) ||
		redis && name == "NewClient" && written
	return t.given.local || byDefault && slices.Contains(t.asked, true)
}
