package taskread

import "iamhero.dev/pkg/errx"

// TextWait is the refusal of a task whose text is not read yet. It reads and maps as the
// conflict it holds; a dispatcher asks it what there is to do.
type TextWait struct {
	// Being: a reading is under way, or waits for a reader. Else somebody has to start one.
	Being bool
	err   *errx.Error
}

func (w *TextWait) Error() string { return w.err.Error() }

// Unwrap returns the conflict.
func (w *TextWait) Unwrap() error { return w.err }

// NewTextWait is such a refusal, with msg as the conflict.
func NewTextWait(being bool, msg string) error {
	return &TextWait{Being: being, err: errx.Conflict(msg)}
}
