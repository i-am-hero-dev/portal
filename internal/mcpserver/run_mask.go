package mcpserver

import (
	"context"
	"reflect"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/pkg/logmask"
)

// maskRunInput masks credentials in every text the agent of a run writes
// through its run token (comments, reports, review points, scenario
// evidence) before any tool stores it (HERO-263). An agent that printed
// $STRIPE_KEY or a token it found in a file would otherwise put it in task
// history, which other agents, webhooks and the page read. The hub does not
// know the run's secret values (they are sealed for the runner), so this is
// the pattern half of the runner's log masker: well-known credential shapes,
// bearer headers, `password=...` pairs, URL passwords and private keys.
// Tokens other than run tokens are not touched: their writers are trusted
// with what they type.
func maskRunInput[In any](ctx context.Context, in In) In {
	if tok := tokenhandlers.TokenFromContext(ctx); tok == nil || !tok.IsRun() {
		return in
	}
	maskStrings(reflect.ValueOf(&in).Elem(), logmask.New())
	return in
}

// maxMaskDepth stops a self-referencing input from looping the walker.
const maxMaskDepth = 8

// maskStrings walks v and replaces every string by its masked form. Only
// exported, settable fields are visited; unknown kinds are left alone.
func maskStrings(v reflect.Value, m *logmask.Masker) { walkMask(v, m, 0) }

func walkMask(v reflect.Value, m *logmask.Masker, depth int) {
	if depth > maxMaskDepth {
		return
	}
	switch v.Kind() {
	case reflect.String:
		if v.CanSet() {
			v.SetString(m.Fresh().Text(v.String()))
		}
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			walkMask(v.Elem(), m, depth+1)
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				walkMask(v.Field(i), m, depth+1)
			}
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			walkMask(v.Index(i), m, depth+1)
		}
	case reflect.Map:
		for _, k := range v.MapKeys() {
			// Map values are not addressable: copy, mask, store back.
			cp := reflect.New(v.Type().Elem()).Elem()
			cp.Set(v.MapIndex(k))
			walkMask(cp, m, depth+1)
			v.SetMapIndex(k, cp)
		}
	default:
	}
}
