package model

// AskedBy is who asked, as the history says it.
func (b *HandBuild) AskedBy() string {
	if b.Asker == "" {
		return "the owner"
	}
	return "the project manager (" + b.Asker + ")"
}
