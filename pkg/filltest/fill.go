// Package filltest is for round trip tests of storages that write or read a list
// of fields by hand: it fills every field of a document, and reads one field of
// two documents to compare them.
package filltest

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// deepest stops a type that holds itself.
const deepest = 6

var at = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

// Fill gives every exported field under doc, a pointer, a value that is not zero.
// A field that is never stored (bson:"-") stays as it is.
func Fill(doc any) { fill(reflect.ValueOf(doc).Elem(), 0) }

func fill(v reflect.Value, depth int) {
	switch v.Interface().(type) {
	case time.Time:
		v.Set(reflect.ValueOf(at))
		return
	case bson.ObjectID:
		v.Set(reflect.ValueOf(bson.NewObjectID()))
		return
	}
	if depth > deepest {
		return
	}
	switch v.Kind() {
	case reflect.String:
		v.SetString("x")
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(7)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(7)
	case reflect.Float32, reflect.Float64:
		v.SetFloat(7)
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		fill(v.Elem(), depth+1)
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		fill(v.Index(0), depth+1)
	case reflect.Map:
		key, value := reflect.New(v.Type().Key()).Elem(), reflect.New(v.Type().Elem()).Elem()
		fill(key, depth+1)
		fill(value, depth+1)
		v.Set(reflect.MakeMap(v.Type()))
		v.SetMapIndex(key, value)
	case reflect.Struct:
		for i := range v.NumField() {
			if f := v.Type().Field(i); f.IsExported() && f.Tag.Get("bson") != "-" {
				fill(v.Field(i), depth+1)
			}
		}
	}
}

// Field is what doc stores under the dotted path; of an array, what each of its
// elements stores there. A path that doc does not have fails the test.
func Field(t *testing.T, doc any, path string) any {
	t.Helper()
	raw, err := bson.MarshalExtJSON(doc, true, false)
	require.NoError(t, err)
	var tree bson.M
	require.NoError(t, bson.UnmarshalExtJSON(raw, true, &tree))
	return walk(t, tree, strings.Split(path, "."), path)
}

func walk(t *testing.T, v any, keys []string, path string) any {
	t.Helper()
	if len(keys) == 0 {
		return v
	}
	switch node := v.(type) {
	case bson.A:
		out := make(bson.A, len(node))
		for i := range node {
			out[i] = walk(t, node[i], keys, path)
		}
		return out
	case bson.D:
		for _, e := range node {
			if e.Key == keys[0] {
				return walk(t, e.Value, keys[1:], path)
			}
		}
	case bson.M:
		if next, ok := node[keys[0]]; ok {
			return walk(t, next, keys[1:], path)
		}
	}
	require.Failf(t, "not stored", "%s is missing", path)
	return nil
}
