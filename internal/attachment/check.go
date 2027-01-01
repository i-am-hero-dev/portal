package attachment

import "iamhero.dev/pkg/errx"

// Accept is the file picker filter of every upload control (the task
// panel and the create-task form, HERO-98). The server decides for real
// (types.go); this only filters the dialog.
const Accept = "image/png,image/jpeg,image/webp,image/gif,.md,.markdown,.txt,.log,.csv,.json,.yaml,.yml,.pdf,.docx,.xlsx,.pptx,.odt,.ods,.zip"

// Check validates a file before it is stored: size and type, the same rules
// as Add. The create-task form checks all files first, so a bad file does
// not leave a half-made task behind. The error names the file.
func Check(name string, data []byte) error {
	if _, _, err := validate(name, data); err != nil {
		return Refused(name, err)
	}
	return nil
}

// Refused names the refused file in front of the reason, for a form that sends
// several: the reason alone does not say which one to take out.
func Refused(name string, reason error) error {
	return errx.Validation(name + " was not attached: " + reason.Error())
}

// validate is the one place for the upload limits; it returns the stored
// content type and extension.
func validate(name string, data []byte) (contentType, ext string, err error) {
	if len(data) == 0 {
		return "", "", ErrType
	}
	if len(data) > MaxSize {
		return "", "", ErrTooBig
	}
	return classify(name, data)
}
